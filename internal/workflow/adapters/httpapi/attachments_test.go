package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 200)...)

// attachServer is the discussion API with attachments stored under a temporary directory.
func attachServer(t *testing.T, lim domain.AttachmentLimits) (do func(user, method, path, body string, out any) int,
	upload func(user, name string, data []byte, out any) int, base string, root string, srv *httptest.Server) {
	t.Helper()
	srv, id, s, _ := discussionSetup(t)
	srvCall := func(user, method, path, body string, out any) int { return call(t, srv, user, method, path, body, out) }
	root = filepath.Join(t.TempDir(), "attachments")
	repo := s.Repo.(*sqlite.Repository)
	s.Attachments, s.AttachmentFiles, s.AttachmentLimits, s.Uploads = repo, attachfs.Store{Root: root}, lim, app.NewUploadGate()
	base = "/api/tasks/" + id + "/discussion"
	upload = func(user, name string, data []byte, out any) int {
		t.Helper()
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, err := mw.CreateFormFile("file", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(data)
		_ = mw.Close()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+base+"/attachments", &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-User", user)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if out != nil {
			_ = json.NewDecoder(resp.Body).Decode(out)
		}
		return resp.StatusCode
	}
	return srvCall, upload, base, root, srv
}

// AC (KIN-123): an upload is typed by its bytes and stored as the uploader's draft; a message carries drafts (text
// optional); the thread lists them; readers of the task download them with safe headers; others get 404.
func TestAttachmentsUploadSendDownload(t *testing.T) {
	t.Parallel()
	do, upload, base, root, srv := attachServer(t, domain.DefaultAttachmentLimits())
	var img, code AttachmentView
	if c := upload("owner", "../../shot.txt", pngBytes, &img); c != http.StatusCreated || img.Kind != "image" ||
		img.ContentType != "image/png" || img.Name != "shot.txt" || img.Size != int64(len(pngBytes)) {
		t.Fatalf("upload png %d %+v", c, img)
	}
	if c := upload("owner", "main.go", []byte("package main\n"), &code); c != http.StatusCreated || code.Kind != "text" {
		t.Fatalf("upload code %d %+v", c, code)
	}
	var th ThreadView
	if c := do("owner", "GET", base, "", &th); c != http.StatusOK || len(th.Drafts) != 2 || th.AttachmentLimits == nil ||
		th.AttachmentLimits.MaxFiles != 10 {
		t.Fatalf("drafts %d %+v", c, th)
	}
	if c := do("admin", "GET", base, "", &th); c != http.StatusOK || len(th.Drafts) != 0 {
		t.Fatalf("another writer sees drafts %d %+v", c, th.Drafts)
	}
	if c := do("admin", "GET", base+"/attachments/"+img.ID, "", nil); c != http.StatusNotFound {
		t.Fatalf("another user downloads a draft %d", c)
	}
	if c := do("admin", "POST", base+"/messages", `{"text":"","attachments":["`+img.ID+`"]}`, nil); c != http.StatusUnprocessableEntity {
		t.Fatalf("someone else's draft sent %d", c)
	}
	var m MessageView
	if c := do("owner", "POST", base+"/messages", `{"text":"","attachments":["`+img.ID+`","`+code.ID+`","`+img.ID+`"]}`, &m); c != http.StatusAccepted ||
		len(m.Attachments) != 2 || m.Text != "" {
		t.Fatalf("send %d %+v", c, m)
	}
	if c := do("member", "GET", base, "", &th); c != http.StatusOK || len(th.Messages) != 1 || len(th.Messages[0].Attachments) != 2 {
		t.Fatalf("thread %d %+v", c, th)
	}
	if c := do("member", "DELETE", base+"/attachments/"+img.ID, "", nil); c != http.StatusForbidden {
		t.Fatalf("a member removed a sent attachment %d", c) // a manager may (KIN-229: TestSentAttachmentDeletedByManager)
	}
	if c := do("outsider", "GET", base+"/attachments/"+img.ID, "", nil); c != http.StatusNotFound {
		t.Fatalf("other project downloads %d", c)
	}
	for _, a := range []AttachmentView{img, code} {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+base+"/attachments/"+a.ID, nil)
		req.Header.Set("X-User", "viewer")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		h := resp.Header
		if resp.StatusCode != http.StatusOK || h.Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || h.Get("Content-Type") != a.ContentType {
			t.Fatalf("download %s %d %v", a.Name, resp.StatusCode, h)
		}
		wantDisp := "attachment"
		if a.Kind == "image" {
			wantDisp = "inline"
		}
		if !strings.HasPrefix(h.Get("Content-Disposition"), wantDisp+";") {
			t.Fatalf("%s disposition %q", a.Name, h.Get("Content-Disposition"))
		}
		if int64(len(body)) != a.Size {
			t.Fatalf("%s body %d", a.Name, len(body))
		}
	}
	if _, err := os.Stat(filepath.Join(root)); err != nil {
		t.Fatal(err)
	}
}

// AC: only writers upload; the client's MIME is ignored; unsupported and empty files, per-file, per-message and
// count limits and the quota refuse with a stable code; a draft is removable before sending.
func TestAttachmentsLimits(t *testing.T) {
	t.Parallel()
	lim := domain.AttachmentLimits{MaxFileBytes: 300, MaxMessageBytes: 500, MaxFiles: 2, Quota: 10_000}
	do, upload, base, root, _ := attachServer(t, lim)
	var e AttachmentErrorBody
	if c := upload("member", "a.png", pngBytes, nil); c != http.StatusForbidden {
		t.Fatalf("member uploads %d", c)
	}
	if c := upload("outsider", "a.png", pngBytes, nil); c != http.StatusNotFound {
		t.Fatalf("outsider uploads %d", c)
	}
	if c := upload("owner", "tool.png", append([]byte("\x7fELF\x02"), make([]byte, 10)...), &e); c != http.StatusUnsupportedMediaType ||
		e.Error != domain.AttachmentUnsupported {
		t.Fatalf("elf %d %+v", c, e)
	}
	if c := upload("owner", "empty.txt", nil, &e); c != http.StatusUnprocessableEntity || e.Error != domain.AttachmentEmpty {
		t.Fatalf("empty %d %+v", c, e)
	}
	if c := upload("owner", "big.txt", bytes.Repeat([]byte("a"), 301), &e); c != http.StatusRequestEntityTooLarge ||
		e.Error != domain.AttachmentFileTooLarge || e.Limit != 300 {
		t.Fatalf("too large %d %+v", c, e)
	}
	var a1, a2 AttachmentView
	if c := upload("owner", "a.txt", bytes.Repeat([]byte("a"), 300), &a1); c != http.StatusCreated {
		t.Fatalf("first %d", c)
	}
	if c := upload("owner", "b.txt", bytes.Repeat([]byte("b"), 201), &e); c != http.StatusRequestEntityTooLarge ||
		e.Error != domain.AttachmentMessageTooLarge {
		t.Fatalf("message too large %d %+v", c, e)
	}
	if c := upload("owner", "b.txt", bytes.Repeat([]byte("b"), 200), &a2); c != http.StatusCreated {
		t.Fatalf("second %d", c)
	}
	if c := upload("owner", "c.txt", []byte("c"), &e); c != http.StatusConflict || e.Error != domain.AttachmentTooManyFiles {
		t.Fatalf("third %d %+v", c, e)
	}
	if c := do("admin", "DELETE", base+"/attachments/"+a2.ID, "", nil); c != http.StatusNotFound {
		t.Fatalf("someone else removes a draft %d", c)
	}
	if c := do("owner", "DELETE", base+"/attachments/"+a2.ID, "", nil); c != http.StatusNoContent {
		t.Fatalf("remove %d", c)
	}
	if _, err := os.Stat(filepath.Join(root, strings.Split(base, "/")[3], a2.ID)); !os.IsNotExist(err) {
		t.Fatalf("removed draft file kept: %v", err)
	}
	if c := do("owner", "POST", base+"/messages", `{"text":"x","attachments":["nope"]}`, nil); c != http.StatusUnprocessableEntity {
		t.Fatalf("unknown attachment %d", c)
	}
	// The quota: room for a whole file must remain.
	do2, upload2, _, _, _ := attachServer(t, domain.AttachmentLimits{MaxFileBytes: 300, MaxMessageBytes: 500, MaxFiles: 5, Quota: 500})
	_ = do2
	if c := upload2("owner", "a.txt", bytes.Repeat([]byte("a"), 250), nil); c != http.StatusCreated {
		t.Fatalf("within quota %d", c)
	}
	if c := upload2("owner", "b.txt", []byte("b"), &e); c != http.StatusInsufficientStorage || e.Error != domain.AttachmentQuotaExceeded {
		t.Fatalf("over quota %d %+v", c, e)
	}
}

// AC: drafts never sent expire after a day; files whose task (or row) is gone are removed by the sweep; sent
// attachments stay.
func TestAttachmentsSweep(t *testing.T) {
	t.Parallel()
	srv, id, svc, later := discussionSetup(t)
	root := filepath.Join(t.TempDir(), "attachments")
	repo := svc.Repo.(*sqlite.Repository)
	svc.Attachments, svc.AttachmentFiles, svc.Uploads = repo, attachfs.Store{Root: root}, app.NewUploadGate()
	base := "/api/tasks/" + id + "/discussion"
	up := func(name string) AttachmentView {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = fw.Write([]byte("hello " + name))
		_ = mw.Close()
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+base+"/attachments", &b)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("X-User", "owner")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var a AttachmentView
		if err := json.NewDecoder(resp.Body).Decode(&a); err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload %d %v", resp.StatusCode, err)
		}
		return a
	}
	sent, draft := up("sent.txt"), up("draft.txt")
	if c := call(t, srv, "owner", "POST", base+"/messages", `{"text":"see","attachments":["`+sent.ID+`"]}`, nil); c != http.StatusAccepted {
		t.Fatalf("send %d", c)
	}
	orphan := filepath.Join(root, id, "orphan1")
	part := filepath.Join(root, id, "upload1.part")
	for _, p := range []string{orphan, part} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := svc.SweepAttachments(t.Context()); err != nil || n != 0 {
		t.Fatalf("fresh files swept: %d %v", n, err)
	}
	later(25 * time.Hour)
	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{orphan, part} {
		_ = os.Chtimes(p, old, old)
	}
	if n, err := svc.SweepAttachments(t.Context()); err != nil || n != 3 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	for _, p := range []string{orphan, part, filepath.Join(root, id, draft.ID)} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s kept", p)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, id, sent.ID)); err != nil {
		t.Fatalf("sent attachment removed: %v", err)
	}
	// The row is gone (deleted with its task or message: cascade, see the sqlite test): the file goes with the
	// next sweep.
	if err := repo.DeleteAttachment(t.Context(), sent.ID); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(filepath.Join(root, id, sent.ID), old, old)
	if n, err := svc.SweepAttachments(t.Context()); err != nil || n != 1 {
		t.Fatalf("sweep after the row: %d %v", n, err)
	}
	if _, err := os.Lstat(filepath.Join(root, id)); !os.IsNotExist(err) {
		t.Fatal("the task's attachment directory kept")
	}
}

// AC: SVG/HTML are stored as text and downloaded as an attachment (never rendered by this origin); a body far over
// the limit is cut by the server (413) and leaves no file; a form without a file part is refused.
func TestAttachmentsActiveContentAndOversizedBodies(t *testing.T) {
	t.Parallel()
	lim := domain.AttachmentLimits{MaxFileBytes: 300, MaxMessageBytes: 500, MaxFiles: 5, Quota: 1 << 20}
	do, upload, base, root, srv := attachServer(t, lim)
	var svg AttachmentView
	if c := upload("owner", "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`), &svg); c != http.StatusCreated ||
		svg.Kind != "text" {
		t.Fatalf("svg %d %+v", c, svg)
	}
	req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+base+"/attachments/"+svg.ID, nil)
	req.Header.Set("X-User", "owner")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if ct, cd := resp.Header.Get("Content-Type"), resp.Header.Get("Content-Disposition"); !strings.HasPrefix(ct, "text/plain") ||
		!strings.HasPrefix(cd, "attachment;") {
		t.Fatalf("svg served as %q %q", ct, cd)
	}
	var e AttachmentErrorBody
	if c := upload("owner", "big.txt", bytes.Repeat([]byte("a"), 200<<10), &e); c != http.StatusRequestEntityTooLarge ||
		e.Error != domain.AttachmentFileTooLarge {
		t.Fatalf("oversized body %d %+v", c, e)
	}
	entries, _ := os.ReadDir(filepath.Join(root, strings.Split(base, "/")[3]))
	if len(entries) != 1 {
		t.Fatalf("files left: %v", entries)
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("note", "no file")
	_ = mw.Close()
	req, _ = http.NewRequestWithContext(t.Context(), "POST", srv.URL+base+"/attachments", &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-User", "owner")
	if resp, err = srv.Client().Do(req); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("no file part %d", resp.StatusCode)
	}
	if c := do("owner", "POST", base+"/attachments", `{"file":"x"}`, nil); c != http.StatusUnsupportedMediaType {
		t.Fatalf("json upload %d", c)
	}
}
