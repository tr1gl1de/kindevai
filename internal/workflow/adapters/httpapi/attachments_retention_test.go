package httpapi

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// retentionEnv is the discussion API with attachments, an audit log and a clock the test moves (KIN-229).
type retentionEnv struct {
	t     *testing.T
	svc   *app.Service
	log   *kindLog
	later func(time.Duration)
	task  string
	base  string
	root  string
	do    func(user, method, path, body string, out any) int
	send  func(names ...string) []AttachmentView
}

func newRetentionEnv(t *testing.T, lim domain.AttachmentLimits) *retentionEnv {
	t.Helper()
	srv, id, svc, later := discussionSetup(t)
	e := &retentionEnv{t: t, svc: svc, log: &kindLog{}, later: later, task: id, base: "/api/tasks/" + id + "/discussion",
		root: filepath.Join(t.TempDir(), "attachments")}
	svc.Audit = e.log
	repo := svc.Repo.(*sqlite.Repository)
	svc.Attachments, svc.AttachmentFiles, svc.AttachmentLimits, svc.Uploads = repo, attachfs.Store{Root: e.root}, lim, app.NewUploadGate()
	e.do = func(user, method, path, body string, out any) int { return call(t, srv, user, method, path, body, out) }
	e.send = func(names ...string) []AttachmentView {
		t.Helper()
		var ids []string
		for _, name := range names {
			var b bytes.Buffer
			mw := multipart.NewWriter(&b)
			fw, _ := mw.CreateFormFile("file", name)
			_, _ = fw.Write([]byte("contents of " + name))
			_ = mw.Close()
			req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+e.base+"/attachments", &b)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-User", "owner")
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			var a AttachmentView
			err = json.NewDecoder(resp.Body).Decode(&a)
			_ = resp.Body.Close()
			if err != nil || resp.StatusCode != http.StatusCreated {
				t.Fatalf("upload %d %v", resp.StatusCode, err)
			}
			ids = append(ids, a.ID)
		}
		body, _ := json.Marshal(map[string]any{"text": "see", "attachments": ids})
		var m MessageView
		if c := e.do("owner", "POST", e.base+"/messages", string(body), &m); c != http.StatusAccepted {
			t.Fatalf("send %d", c)
		}
		return m.Attachments
	}
	return e
}

func (e *retentionEnv) stored(a AttachmentView) bool {
	_, err := os.Lstat(filepath.Join(e.root, e.task, a.ID))
	return err == nil
}

func (e *retentionEnv) thread() map[string]AttachmentView {
	e.t.Helper()
	var th ThreadView
	if c := e.do("viewer", "GET", e.base, "", &th); c != http.StatusOK {
		e.t.Fatalf("thread %d", c)
	}
	out := map[string]AttachmentView{}
	for _, m := range th.Messages {
		for _, a := range m.Attachments {
			out[a.ID] = a
		}
	}
	return out
}

func (e *retentionEnv) sweep() int {
	e.t.Helper()
	n, err := e.svc.SweepAttachments(e.t.Context())
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

// AC 1 (KIN-229): once the task reached a terminal state and the grace period passed, the sweep removes its files;
// the rows stay, marked purged with the reason (name, size kept), the download answers 410, the quota is freed and
// the purge is audited once per task — a further sweep changes nothing.
func TestAttachmentsPurgedAfterTaskFinished(t *testing.T) {
	t.Parallel()
	e := newRetentionEnv(t, domain.DefaultAttachmentLimits())
	files := e.send("a.txt", "b.txt")
	if _, err := e.svc.CancelTask(t.Context(), e.task, "done here"); err != nil {
		t.Fatal(err)
	}
	e.later(30 * time.Minute)
	e.sweep()
	if !e.stored(files[0]) || !e.stored(files[1]) || e.log.count(app.KindDiscussionAttachmentsPurged) != 0 {
		t.Fatal("removed within the grace period")
	}
	e.later(31 * time.Minute)
	if n := e.sweep(); n != 2 {
		t.Fatalf("swept %d", n)
	}
	got := e.thread()
	for _, f := range files {
		if e.stored(f) {
			t.Fatalf("%s kept", f.Name)
		}
		a := got[f.ID]
		if a.PurgedAt == nil || a.PurgeReason != string(domain.PurgeTaskFinished) || a.Name != f.Name || a.Size != f.Size {
			t.Fatalf("thread shows %+v", a)
		}
		if c := e.do("viewer", "GET", e.base+"/attachments/"+f.ID, "", nil); c != http.StatusGone {
			t.Fatalf("download of a purged file %d", c)
		}
	}
	if n, err := e.svc.Attachments.AttachmentBytes(t.Context()); err != nil || n != 0 {
		t.Fatalf("quota still holds %d %v", n, err)
	}
	e.later(time.Hour)
	if n := e.sweep(); n != 0 || e.log.count(app.KindDiscussionAttachmentsPurged) != 1 {
		t.Fatalf("second sweep %d, audited %d", n, e.log.count(app.KindDiscussionAttachmentsPurged))
	}
}

// AC 1: a grace period of 0 removes the files with the next sweep.
func TestAttachmentsZeroGracePurgesAtOnce(t *testing.T) {
	t.Parallel()
	lim := domain.DefaultAttachmentLimits()
	lim.TerminalGrace = 0
	e := newRetentionEnv(t, lim)
	files := e.send("a.txt")
	if _, err := e.svc.CancelTask(t.Context(), e.task, "x"); err != nil {
		t.Fatal(err)
	}
	e.later(time.Second)
	if n := e.sweep(); n != 1 || e.stored(files[0]) {
		t.Fatalf("swept %d", n)
	}
}

// fail moves the task to FAILED now, as a failed step or planning attempt would.
func (e *retentionEnv) fail() {
	e.t.Helper()
	repo := e.svc.Repo.(*sqlite.Repository)
	task, err := repo.Task(e.t.Context(), e.task)
	if err != nil {
		e.t.Fatal(err)
	}
	task.State, task.UpdatedAt = domain.TaskFailed, e.svc.Now()
	if err := repo.SaveTask(e.t.Context(), &task); err != nil {
		e.t.Fatal(err)
	}
}

// AC 2 (KIN-256): a FAILED task may be retried, so its files stay for the failed grace (default 7 days), not the
// terminal grace; then the sweep removes them like a finished task's (reason task_finished, audited once).
func TestAttachmentsOfFailedTaskKeptForFailedGrace(t *testing.T) {
	t.Parallel()
	e := newRetentionEnv(t, domain.DefaultAttachmentLimits())
	files := e.send("a.txt")
	e.fail()
	e.later(2 * time.Hour)
	e.sweep()
	e.later(6 * 24 * time.Hour)
	if e.sweep(); !e.stored(files[0]) || e.log.count(app.KindDiscussionAttachmentsPurged) != 0 {
		t.Fatal("a failed task's file removed within the failed grace")
	}
	e.later(23 * time.Hour)
	if n := e.sweep(); n != 1 || e.stored(files[0]) {
		t.Fatalf("swept %d after the failed grace", n)
	}
	if a := e.thread()[files[0].ID]; a.PurgeReason != string(domain.PurgeTaskFinished) ||
		e.log.count(app.KindDiscussionAttachmentsPurged) != 1 {
		t.Fatalf("purged %+v", a)
	}
}

// AC 2 (KIN-256): a failed grace of 0 means the terminal grace. (AC 1, CANCELLED keeping the 1 h terminal grace with
// the 7-day failed grace of the defaults: TestAttachmentsPurgedAfterTaskFinished.)
func TestAttachmentsFailedGraceZeroFollowsTerminalGrace(t *testing.T) {
	t.Parallel()
	lim := domain.DefaultAttachmentLimits()
	lim.FailedGrace = 0
	e := newRetentionEnv(t, lim)
	files := e.send("a.txt")
	e.fail()
	e.later(30 * time.Minute)
	if e.sweep(); !e.stored(files[0]) {
		t.Fatal("removed within the terminal grace")
	}
	e.later(31 * time.Minute)
	if n := e.sweep(); n != 1 {
		t.Fatalf("swept %d", n)
	}
}

// AC 3 (KIN-256): retrying a FAILED task (it leaves FAILED) cancels the pending purge; failing again restarts the
// failed grace.
func TestRetriedFailedTaskKeepsAttachments(t *testing.T) {
	t.Parallel()
	e := newRetentionEnv(t, domain.DefaultAttachmentLimits())
	files := e.send("a.txt")
	e.fail()
	e.later(6 * 24 * time.Hour)
	if _, err := e.svc.RetryTask(t.Context(), auth.Principal{UserID: "owner", Owner: true}, e.task); err != nil {
		t.Fatal(err)
	}
	e.later(3 * 24 * time.Hour)
	if e.sweep(); !e.stored(files[0]) {
		t.Fatal("a retried task's file removed")
	}
	e.fail()
	e.later(6 * 24 * time.Hour)
	if e.sweep(); !e.stored(files[0]) {
		t.Fatal("the failed grace did not start over")
	}
	e.later(25 * time.Hour)
	if n := e.sweep(); n != 1 || e.stored(files[0]) {
		t.Fatalf("swept %d after failing again", n)
	}
}

// AC 2: sent files of a task still open go once older than the maximum age (reason expired); 0 turns it off.
func TestAttachmentsMaxAge(t *testing.T) {
	t.Parallel()
	for _, maxAge := range []time.Duration{0, 30 * 24 * time.Hour} {
		lim := domain.DefaultAttachmentLimits()
		lim.MaxAge = maxAge
		e := newRetentionEnv(t, lim)
		files := e.send("a.txt")
		e.later(29 * 24 * time.Hour)
		if e.sweep(); !e.stored(files[0]) {
			t.Fatalf("max age %v: removed early", maxAge)
		}
		e.later(2 * 24 * time.Hour)
		e.sweep()
		a := e.thread()[files[0].ID]
		if maxAge == 0 {
			if !e.stored(files[0]) || a.PurgedAt != nil {
				t.Fatal("removed with the max age off")
			}
			continue
		}
		if e.stored(files[0]) || a.PurgeReason != string(domain.PurgeExpired) ||
			e.log.count(app.KindDiscussionAttachmentsPurged) != 1 {
			t.Fatalf("expired %+v", a)
		}
	}
}

// AC 3: the Owner or a project admin deletes a sent file (a secret sent by mistake): the file goes, the row is
// marked deleted and audited once; members and viewers cannot; the thread tells managers they may delete.
func TestSentAttachmentDeletedByManager(t *testing.T) {
	t.Parallel()
	e := newRetentionEnv(t, domain.DefaultAttachmentLimits())
	files := e.send("secret.env.txt", "keep.txt")
	path := e.base + "/attachments/" + files[0].ID
	for _, u := range []string{"member", "viewer"} {
		if c := e.do(u, "DELETE", path, "", nil); c != http.StatusForbidden {
			t.Fatalf("%s deletes %d", u, c)
		}
	}
	if c := e.do("outsider", "DELETE", path, "", nil); c != http.StatusNotFound {
		t.Fatalf("outsider deletes %d", c)
	}
	var th ThreadView
	if e.do("viewer", "GET", e.base, "", &th); th.CanDeleteAttachments {
		t.Fatal("a viewer may delete")
	}
	if e.do("admin", "GET", e.base, "", &th); !th.CanDeleteAttachments {
		t.Fatal("an admin may not delete")
	}
	if c := e.do("admin", "DELETE", path, "", nil); c != http.StatusNoContent {
		t.Fatalf("admin deletes %d", c)
	}
	if c := e.do("owner", "DELETE", path, "", nil); c != http.StatusNoContent {
		t.Fatalf("deleted twice %d", c)
	}
	got := e.thread()
	if e.stored(files[0]) || got[files[0].ID].PurgeReason != string(domain.PurgeDeleted) || !e.stored(files[1]) ||
		got[files[1].ID].PurgedAt != nil {
		t.Fatalf("after delete %+v", got)
	}
	if n := e.log.count(app.KindDiscussionAttachmentDeleted); n != 1 {
		t.Fatalf("audited %d", n)
	}
	if c := e.do("viewer", "GET", path, "", nil); c != http.StatusGone {
		t.Fatalf("download %d", c)
	}
	// A planner turn of the message gets only the files still stored.
	if e.do("viewer", "GET", e.base, "", &th); len(th.Messages) == 0 {
		t.Fatal("no message")
	}
	list, err := e.svc.MessageAttachments(t.Context(), th.Messages[0].ID)
	if err != nil || len(list) != 1 || list[0].ID != files[1].ID {
		t.Fatalf("turn attachments %+v %v", list, err)
	}
}

// KIN-297: files that existed before the retention rules stay until their date although their task finished long ago or
// they are past the maximum age; the Owner and the project's admins see how many, until when and where; then the rules apply.
func TestFilesFromBeforeTheRetentionRulesAreKeptAndAnnounced(t *testing.T) {
	t.Parallel()
	e := newRetentionEnv(t, domain.DefaultAttachmentLimits())
	files := e.send("old.txt", "new.txt")
	kept := func(user string) KeptAttachmentsView {
		t.Helper()
		var v KeptAttachmentsView
		if c := e.do(user, "GET", "/api/attachments/kept", "", &v); c != http.StatusOK {
			t.Fatalf("kept as %s = %d", user, c)
		}
		return v
	}
	if v := kept("owner"); v.Files != 0 || v.Until != nil || v.Tasks == nil {
		t.Fatalf("nothing is held, yet %+v", v)
	}
	until := e.svc.Now().UTC().Add(40 * 24 * time.Hour).Truncate(time.Second)
	hold := func(at time.Time) {
		t.Helper()
		if _, err := e.svc.Tx.(db.Transactor).DB.ExecContext(t.Context(), "UPDATE plan_discussion_attachments SET keep_until = ? WHERE id = ?",
			at.Format("2006-01-02T15:04:05.000000000Z07:00"), files[0].ID); err != nil { // as the migration does
			t.Fatal(err)
		}
	}
	hold(until)
	e.later(31 * 24 * time.Hour) // past the maximum age: only the file without a hold goes
	e.sweep()
	if !e.stored(files[0]) || e.stored(files[1]) {
		t.Fatal("the maximum age removed a held file or kept another one")
	}
	if _, err := e.svc.CancelTask(t.Context(), e.task, "done here"); err != nil {
		t.Fatal(err)
	}
	e.later(8 * 24 * time.Hour)
	e.sweep()
	if !e.stored(files[0]) {
		t.Fatal("a held file went with its finished task")
	}
	for _, u := range []string{"owner", "admin"} {
		if v := kept(u); v.Files != 1 || v.Bytes != files[0].Size || v.Until == nil || !v.Until.Equal(until) || len(v.Tasks) != 1 ||
			v.Tasks[0].ID != e.task || v.Tasks[0].Title == "" || v.Tasks[0].Files != 1 {
			t.Errorf("kept as %s = %+v", u, v)
		}
	}
	for _, u := range []string{"member", "viewer", "outsider"} {
		if v := kept(u); v.Files != 0 || len(v.Tasks) != 0 {
			t.Errorf("%s sees %+v", u, v)
		}
	}
	if a := e.thread()[files[0].ID]; a.KeepUntil == nil || !a.KeepUntil.Equal(until) {
		t.Errorf("the chat shows %+v", a)
	}
	e.later(48 * time.Hour)
	e.sweep()
	if a := e.thread()[files[0].ID]; e.stored(files[0]) || a.PurgeReason != "task_finished" || a.KeepUntil != nil {
		t.Errorf("after its date the file is still there: %+v", a)
	}
	if v := kept("owner"); v.Files != 0 {
		t.Errorf("kept after the date = %+v", v)
	}
}
