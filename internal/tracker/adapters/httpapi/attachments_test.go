package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflowfiles"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 200)...)

// attachEnv is the tracker API with card attachments received through the workflow (as wired in the Control Plane)
// and a clock the test moves.
type attachEnv struct {
	*env
	root string
	wf   *workflowapp.Service
	mu   sync.Mutex
	now  time.Time
}

func newAttachEnv(t *testing.T, lim workflow.AttachmentLimits) *attachEnv {
	t.Helper()
	e := &attachEnv{env: newEnv(t), root: filepath.Join(t.TempDir(), "card-attachments"), now: time.Now().UTC()}
	clock := func() time.Time { e.mu.Lock(); defer e.mu.Unlock(); return e.now }
	store := workflowfiles.Store{Files: attachfs.Store{Root: e.root}}
	e.wf = &workflowapp.Service{Attachments: workflowdb.New(e.db), Uploads: workflowapp.NewUploadGate(), AttachmentLimits: lim,
		Now: clock}
	e.wf.CardFiles = workflowfiles.CardFiles{Tracker: e.svc}
	e.svc.AttachmentRows, e.svc.Files, e.svc.Intake = sqlite.New(e.db), store, workflowfiles.Intake{Workflow: e.wf, Store: store}
	e.svc.Now = clock
	return e
}

func (e *attachEnv) later(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

func (e *attachEnv) upload(user, key, name string, data []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	r := httptest.NewRequest("POST", "/api/issues/"+key+"/attachments", &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("X-Test-User", user)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func (e *attachEnv) list(user, key string) CardAttachmentsView {
	e.t.Helper()
	var v CardAttachmentsView
	e.ok(e.do(user, "GET", "/api/issues/"+key+"/attachments", nil), http.StatusOK, &v)
	return v
}

func (e *attachEnv) files() []string {
	e.t.Helper()
	var out []string
	_ = filepath.WalkDir(e.root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, filepath.Base(p))
		}
		return nil
	})
	return out
}

func (e *attachEnv) issueID(key string) string {
	e.t.Helper()
	var v IssueView
	e.ok(e.do("owner", "GET", "/api/issues/"+key, nil), http.StatusOK, &v)
	return v.ID
}

func attachmentErr(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var b AttachmentErrorBody
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return b.Error
}

// AC (KIN-250): members upload files to a card (typed by their bytes); anyone who sees the project lists and
// downloads them with safe headers; another project's user gets 404; the uploader or a manager deletes one (others
// get 403): the file goes, the row stays marked deleted and its download is 410.
func TestCardAttachmentsUploadDownloadDelete(t *testing.T) {
	t.Parallel()
	e := newAttachEnv(t, workflow.DefaultAttachmentLimits())
	key := e.create("alice", "p1", CreateIssueRequest{Title: "Login"}).Key
	var img, txt CardAttachmentView
	e.ok(e.upload("alice", key, "../../shot.txt", pngBytes), http.StatusCreated, &img)
	if img.Kind != "image" || img.ContentType != "image/png" || img.Name != "shot.txt" || img.Size != int64(len(pngBytes)) {
		t.Fatalf("upload png %+v", img)
	}
	e.ok(e.upload("bob", strings.ToLower(key), "notes.md", []byte("# notes\n")), http.StatusCreated, &txt)
	if c := e.upload("eve", key, "x.txt", []byte("x")).Code; c != http.StatusNotFound {
		t.Fatalf("another project's user uploads %d", c)
	}
	l := e.list("bob", key)
	if len(l.Attachments) != 2 || !l.CanUpload || l.Limits.MaxCardFiles != 10 || l.Attachments[0].ID != img.ID ||
		l.Attachments[0].CanDelete || !l.Attachments[1].CanDelete || l.Attachments[0].UploaderName != "alice" {
		t.Fatalf("list %+v", l)
	}
	if c := e.do("eve", "GET", "/api/issues/"+key+"/attachments/"+img.ID, nil).Code; c != http.StatusNotFound {
		t.Fatalf("another project downloads %d", c)
	}
	for _, a := range []CardAttachmentView{img, txt} {
		w := e.do("admin", "GET", "/api/issues/"+key+"/attachments/"+a.ID, nil)
		h := w.Header()
		if w.Code != http.StatusOK || h.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("Content-Type") != a.ContentType {
			t.Fatalf("download %s %d %v", a.Name, w.Code, h)
		}
		want := map[bool]string{true: "inline", false: "attachment"}[a.Kind == "image"]
		if !strings.HasPrefix(h.Get("Content-Disposition"), want+";") {
			t.Fatalf("%s disposition %q", a.Name, h.Get("Content-Disposition"))
		}
	}
	if c := e.do("bob", "DELETE", "/api/issues/"+key+"/attachments/"+img.ID, nil).Code; c != http.StatusForbidden {
		t.Fatalf("a member deleted another's file %d", c)
	}
	e.ok(e.do("bob", "DELETE", "/api/issues/"+key+"/attachments/"+txt.ID, nil), http.StatusNoContent, nil)
	e.ok(e.do("admin", "DELETE", "/api/issues/"+key+"/attachments/"+img.ID, nil), http.StatusNoContent, nil)
	e.ok(e.do("admin", "DELETE", "/api/issues/"+key+"/attachments/"+img.ID, nil), http.StatusNoContent, nil) // again: no change
	l = e.list("alice", key)
	if len(l.Attachments) != 2 || l.Attachments[0].PurgeReason != "deleted" || l.Attachments[0].PurgedAt == nil ||
		l.Attachments[0].CanDelete {
		t.Fatalf("after delete %+v", l)
	}
	if w := e.do("alice", "GET", "/api/issues/"+key+"/attachments/"+img.ID, nil); w.Code != http.StatusGone {
		t.Fatalf("purged download %d", w.Code)
	}
	if f := e.files(); len(f) != 0 {
		t.Fatalf("files left %v", f)
	}
	// A live row whose file went missing (a partial restore) reads as removed, not as a server error.
	var lost CardAttachmentView
	e.ok(e.upload("alice", key, "lost.txt", []byte("lost")), http.StatusCreated, &lost)
	if err := os.Remove(filepath.Join(e.root, e.issueID(key), lost.ID)); err != nil {
		t.Fatal(err)
	}
	if w := e.do("alice", "GET", "/api/issues/"+key+"/attachments/"+lost.ID, nil); w.Code != http.StatusGone {
		t.Fatalf("missing file %d", w.Code)
	}
	kinds := e.auditKinds()
	if !contains(kinds, app.KindAttachmentUploaded) || !contains(kinds, app.KindAttachmentDeleted) {
		t.Fatalf("audit %v", kinds)
	}
}

// AC (KIN-250): size and type limits as in the plan chat — the type comes from the bytes (unsupported 415, empty
// 422), one file at most MaxFileBytes (413), a card at most a chat message's files and bytes, and card files share
// the installation's attachment quota with the plan chat (507).
func TestCardAttachmentLimitsAsPlanChat(t *testing.T) {
	t.Parallel()
	lim := workflow.AttachmentLimits{MaxFileBytes: 300, MaxMessageBytes: 500, MaxFiles: 3, Quota: 1 << 20,
		TerminalGrace: time.Hour}
	e := newAttachEnv(t, lim)
	key := e.create("alice", "p1", CreateIssueRequest{Title: "Limits"}).Key
	for name, c := range map[string]struct {
		file   string
		data   []byte
		status int
		code   string
	}{
		"binary":   {"x.bin", []byte{0, 1, 2, 0xff, 0xfe, 0, 7}, http.StatusUnsupportedMediaType, domain.AttachmentUnsupported},
		"empty":    {"x.txt", nil, http.StatusUnprocessableEntity, domain.AttachmentEmpty},
		"too big":  {"x.txt", []byte(strings.Repeat("a", 301)), http.StatusRequestEntityTooLarge, domain.AttachmentFileTooLarge},
		"html ok?": {"x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), http.StatusCreated, ""},
	} {
		w := e.upload("alice", key, c.file, c.data)
		if w.Code != c.status || c.code != "" && attachmentErr(t, w) != c.code {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if f := e.list("alice", key).Attachments; len(f) != 1 || f[0].Kind != "text" || f[0].ContentType != "text/plain; charset=utf-8" {
		t.Fatalf("an SVG is stored as text: %+v", f)
	}
	e.ok(e.upload("alice", key, "b.txt", []byte(strings.Repeat("b", 300))), http.StatusCreated, nil)
	if w := e.upload("alice", key, "c.txt", []byte(strings.Repeat("c", 200))); w.Code != http.StatusRequestEntityTooLarge ||
		attachmentErr(t, w) != domain.AttachmentCardTooLarge {
		t.Fatalf("card bytes %d %s", w.Code, w.Body)
	}
	e.ok(e.upload("alice", key, "c.txt", []byte("c")), http.StatusCreated, nil)
	if w := e.upload("alice", key, "d.txt", []byte("d")); w.Code != http.StatusConflict || attachmentErr(t, w) != domain.AttachmentTooManyFiles {
		t.Fatalf("card files %d %s", w.Code, w.Body)
	}
	other := e.create("alice", "p1", CreateIssueRequest{Title: "Quota"}).Key
	lim.Quota = 600 // stored: ~380 bytes of card files; a new upload reserves a whole file (300)
	e.wf.AttachmentLimits = lim
	if w := e.upload("alice", other, "q.txt", []byte("q")); w.Code != http.StatusInsufficientStorage || attachmentErr(t, w) != domain.AttachmentQuotaExceeded {
		t.Fatalf("shared quota %d %s", w.Code, w.Body)
	}
}

// AC (KIN-250): deleting a card deletes its files.
func TestDeletingACardDeletesItsFiles(t *testing.T) {
	t.Parallel()
	e := newAttachEnv(t, workflow.DefaultAttachmentLimits())
	v := e.create("alice", "p1", CreateIssueRequest{Title: "Gone"})
	keep := e.create("alice", "p1", CreateIssueRequest{Title: "Stays"})
	e.ok(e.upload("alice", v.Key, "a.txt", []byte("a")), http.StatusCreated, nil)
	e.ok(e.upload("alice", v.Key, "b.png", pngBytes), http.StatusCreated, nil)
	e.ok(e.upload("alice", keep.Key, "c.txt", []byte("c")), http.StatusCreated, nil)
	e.ok(e.do("admin", "DELETE", "/api/issues/"+v.Key+"?version="+strconv.FormatInt(v.Version, 10), nil), http.StatusNoContent, nil)
	if f := e.files(); len(f) != 1 {
		t.Fatalf("files after deleting the card %v", f)
	}
	var n int
	_ = e.db.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM tracker_attachments").Scan(&n)
	if n != 1 {
		t.Fatalf("rows %d", n)
	}
}

// AC (KIN-250): card files follow the plan chat's retention — purged an hour after the card's task finished
// (COMPLETED/CANCELLED), a week after it FAILED, an hour after the card reached a done column without a running
// task, after 30 days in any case; an open card's files stay. Rows stay, marked with the reason; the sweep also
// removes stored files without a row.
func TestCardAttachmentRetention(t *testing.T) {
	t.Parallel()
	e := newAttachEnv(t, workflow.DefaultAttachmentLimits())
	ctx := t.Context()
	card := func(title string) IssueView {
		v := e.create("alice", "p1", CreateIssueRequest{Title: title})
		e.ok(e.upload("alice", v.Key, title+".txt", []byte(title)), http.StatusCreated, nil)
		return v
	}
	finished, failed, done, open, running := card("finished"), card("failed"), card("done"), card("open"), card("running")
	start := e.svc.Now()
	e.env.wf.tasks[finished.ID] = app.TaskSummary{TaskID: "t1", State: "COMPLETED", UpdatedAt: start}
	e.env.wf.tasks[failed.ID] = app.TaskSummary{TaskID: "t2", State: "FAILED", UpdatedAt: start}
	e.ok(e.do("alice", "POST", "/api/issues/"+running.Key+"/move", MoveIssueRequest{ColumnID: e.column("p1", domain.CategoryDone),
		Version: running.Version}), http.StatusOK, nil)
	e.env.wf.tasks[running.ID] = app.TaskSummary{TaskID: "t3", State: "RUNNING", UpdatedAt: start} // done, task still runs
	e.ok(e.do("alice", "POST", "/api/issues/"+done.Key+"/move", MoveIssueRequest{ColumnID: e.column("p1", domain.CategoryDone),
		Version: done.Version}), http.StatusOK, nil)
	reason := func(v IssueView) string {
		l := e.list("alice", v.Key)
		if len(l.Attachments) != 1 {
			t.Fatalf("%s: %+v", v.Key, l)
		}
		return l.Attachments[0].PurgeReason
	}
	sweep := func() int {
		n, err := e.svc.SweepAttachments(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := sweep(); n != 0 {
		t.Fatalf("swept %d within the grace", n)
	}
	e.later(61 * time.Minute)
	if n := sweep(); n != 2 || reason(finished) != "task_finished" || reason(done) != "card_done" || reason(failed) != "" ||
		reason(open) != "" || reason(running) != "" {
		t.Fatalf("after an hour: %d", n)
	}
	e.later(7 * 24 * time.Hour)
	if n := sweep(); n != 1 || reason(failed) != "task_finished" || reason(open) != "" {
		t.Fatalf("after a week: %d", n)
	}
	e.later(30 * 24 * time.Hour)
	if n := sweep(); n != 2 || reason(open) != "expired" || reason(running) != "expired" {
		t.Fatalf("after 30 days: %d", n)
	}
	if f := e.files(); len(f) != 0 {
		t.Fatalf("files left %v", f)
	}
	if !contains(e.auditKinds(), app.KindAttachmentsPurged) {
		t.Fatal("purge not audited")
	}
	// A file without a row (an upload that never committed) goes after an hour.
	orphan := filepath.Join(e.root, open.ID, "stray")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(orphan, old, old)
	e.mu.Lock()
	e.now = time.Now()
	e.mu.Unlock()
	if n := sweep(); n != 1 {
		t.Fatalf("orphan sweep %d", n)
	}
}

// AC (KIN-250): the workflow sees a card's stored files (the planner's delivery), every digest (the leak guard) and
// opens a stored one for the runner; purged files are not delivered.
func TestWorkflowSeesTheCardsFiles(t *testing.T) {
	t.Parallel()
	e := newAttachEnv(t, workflow.DefaultAttachmentLimits())
	v := e.create("alice", "p1", CreateIssueRequest{Title: "Run me"})
	var a, b CardAttachmentView
	e.ok(e.upload("alice", v.Key, "a.txt", []byte("alpha")), http.StatusCreated, &a)
	e.ok(e.upload("alice", v.Key, "b.txt", []byte("beta")), http.StatusCreated, &b)
	e.ok(e.do("alice", "DELETE", "/api/issues/"+v.Key+"/attachments/"+b.ID, nil), http.StatusNoContent, nil)
	cf := workflowfiles.CardFiles{Tracker: e.svc}
	ctx := t.Context()
	live, err := cf.LiveCardFiles(ctx, v.ID)
	if err != nil || len(live) != 1 || live[0].ID != a.ID || live[0].Kind != workflow.AttachmentText || live[0].Size != 5 {
		t.Fatalf("live %+v %v", live, err)
	}
	if d, err := cf.CardFileDigests(ctx, v.ID); err != nil || len(d) != 2 {
		t.Fatalf("digests %+v %v", d, err)
	}
	f, r, err := cf.OpenCardFile(ctx, a.ID)
	if err != nil || f.Name != "a.txt" {
		t.Fatalf("open %+v %v", f, err)
	}
	body, _ := io.ReadAll(r)
	_ = r.Close()
	if string(body) != "alpha" {
		t.Fatalf("body %q", body)
	}
	if _, _, err := cf.OpenCardFile(ctx, b.ID); !errors.Is(err, workflow.ErrNotFound) {
		t.Fatalf("purged file opened: %v", err)
	}
	if n, err := cf.CardFileBytes(ctx); err != nil || n != 5 {
		t.Fatalf("bytes %d %v", n, err)
	}
}
