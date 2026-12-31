package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/filestest"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

const pngBytes = "\x89PNG\r\n\x1a\n-pixels-"

// team: the owner manages both projects, the admin the first one; nobody else manages any.
type team struct{}

func (team) CanManage(_ context.Context, project, u string) (bool, error) {
	return u == "owner" && (project == "p1" || project == "p2") || u == "admin" && project == "p1", nil
}

func (team) Projects(_ context.Context, u string) ([]domain.ProjectRef, error) {
	switch u {
	case "owner":
		return []domain.ProjectRef{{ID: "p1", Name: "A"}, {ID: "p2", Name: "B"}}, nil
	case "admin":
		return []domain.ProjectRef{{ID: "p1", Name: "A"}}, nil
	}
	return nil, nil
}

// filesSetup is the API over a database with two projects and three accounts, storing files in memory.
func filesSetup(t *testing.T, lim domain.AttachmentLimits) (*http.ServeMux, *filestest.Store) {
	t.Helper()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')",
		`INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner','owner','h','owner','x'),
			('admin','admin','h','user','x'), ('stranger','stranger','h','user','x')`,
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	files := filestest.New(lim)
	store := sqlite.New(d)
	svc := &app.Service{Repo: store, Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: team{}, Projects: team{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) },
		Attachments: store, Files: files, Intake: files}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	return mux, files
}

var apiLimits = domain.AttachmentLimits{MaxFileBytes: 64, MaxMessageBytes: 100, MaxFiles: 2}

// send uploads body as the file part named name.
func send(mux http.Handler, user, path, name, body string) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	part, _ := mw.CreateFormFile("file", name)
	_, _ = part.Write([]byte(body))
	_ = mw.Close()
	req := httptest.NewRequest("POST", path, &b)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if user != "" {
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: user, Login: user}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func uploaded(t *testing.T, mux http.Handler, user, base, name, body string) httpapi.AttachmentView {
	t.Helper()
	rec := send(mux, user, base+"/attachments", name, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("uploading %s as %s: %d %s", name, user, rec.Code, rec.Body)
	}
	var v httpapi.AttachmentView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func errorCode(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error
}

const (
	chat1 = "/api/projects/p1/orchestrator"
	chat2 = "/api/projects/p2/orchestrator"
	own   = "/api/orchestrator"
)

// Only who may use the chat uploads, asks for its limits or reads its files; the file's name is made a display name and
// its type comes from its bytes.
func TestUploadNeedsTheChatAndCleansTheName(t *testing.T) {
	t.Parallel()
	mux, files := filesSetup(t, apiLimits)
	if rec := send(mux, "", chat1+"/attachments", "a.txt", "x"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", rec.Code)
	}
	for user, base := range map[string]string{"stranger": chat1, "admin": chat2, "owner": "/api/projects/nope/orchestrator", "admin ": "/api/projects/user:owner/orchestrator"} {
		user = strings.TrimSpace(user)
		if rec := send(mux, user, base+"/attachments", "a.txt", "x"); rec.Code != http.StatusNotFound {
			t.Fatalf("%s uploads to %s: %d %s", user, base, rec.Code, rec.Body)
		}
		if rec := do(mux, user, "GET", base+"/attachments/limits", ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s reads the limits of %s: %d", user, base, rec.Code)
		}
	}
	if got := files.Names(); len(got) != 0 {
		t.Fatalf("a refused upload was stored: %v", got)
	}
	if rec := do(mux, "owner", "GET", chat1+"/attachments/limits", ""); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"maxFileBytes":64,"maxMessageBytes":100,"maxFiles":2}` {
		t.Fatalf("limits %d %s", rec.Code, rec.Body)
	}
	for raw, want := range map[string]string{`../../../etc/passwd`: "passwd", `C:\Users\me\..\shot.png`: "shot.png", "..": "file"} {
		v := uploaded(t, mux, "owner", chat1, raw, pngBytes)
		if v.Name != want || v.Kind != "image" || v.ContentType != "image/png" || v.Size != int64(len(pngBytes)) {
			t.Errorf("%q stored as %+v", raw, v)
		}
		if rec := do(mux, "owner", "DELETE", chat1+"/attachments/"+v.ID, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("removing the draft: %d %s", rec.Code, rec.Body)
		}
	}
	for _, name := range files.Names() {
		t.Errorf("left on disk: %s", name)
	}
	// Not a multipart body, and a part that is no file.
	if rec := do(mux, "owner", "POST", chat1+"/attachments", `{"file":"x"}`); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("a JSON body: %d", rec.Code)
	}
}

// The refusals name their reason and the bound: the size, the type by the bytes, the number of files, the quota.
func TestUploadRefusalsNameTheLimit(t *testing.T) {
	t.Parallel()
	mux, files := filesSetup(t, apiLimits)
	refused := func(rec *httptest.ResponseRecorder, status int, code string, limit int64) {
		t.Helper()
		var body httpapi.AttachmentErrorBody
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != status || body.Error != code || body.Limit != limit || body.Message == "" {
			t.Fatalf("got %d %s, want %d %s limit %d", rec.Code, rec.Body, status, code, limit)
		}
	}
	refused(send(mux, "owner", chat1+"/attachments", "big.txt", strings.Repeat("x", 65)), http.StatusRequestEntityTooLarge, domain.AttachmentFileTooLarge, 64)
	refused(send(mux, "owner", chat1+"/attachments", "empty.txt", ""), http.StatusUnprocessableEntity, domain.AttachmentEmpty, 0)
	refused(send(mux, "owner", chat1+"/attachments", "photo.png", "MZ\x00\x90\x00"), http.StatusUnsupportedMediaType, domain.AttachmentUnsupported, 0)
	// Far over the bound: the body is cut off before it is read whole.
	if rec := send(mux, "owner", chat1+"/attachments", "huge.txt", strings.Repeat("x", 1<<20)); rec.Code != http.StatusRequestEntityTooLarge ||
		errorCode(rec) != domain.AttachmentFileTooLarge {
		t.Fatalf("a huge body: %d %s", rec.Code, rec.Body)
	}
	a := uploaded(t, mux, "owner", chat1, "1.txt", strings.Repeat("a", 60))
	refused(send(mux, "owner", chat1+"/attachments", "2.txt", strings.Repeat("b", 41)), http.StatusRequestEntityTooLarge, domain.AttachmentMessageTooLarge, 100)
	b := uploaded(t, mux, "owner", chat1, "2.txt", "b")
	refused(send(mux, "owner", chat1+"/attachments", "3.txt", "c"), http.StatusConflict, domain.AttachmentTooManyFiles, 2)
	// Sent, the drafts make room for the next message's.
	if rec := do(mux, "owner", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"","attachments":[%q,%q]}`, a.ID, b.ID)); rec.Code != http.StatusCreated {
		t.Fatalf("sending: %d %s", rec.Code, rec.Body)
	}
	uploaded(t, mux, "owner", chat1, "3.txt", "c")
	files.Quota = 62
	refused(send(mux, "owner", chat2+"/attachments", "q.txt", "x"), http.StatusInsufficientStorage, domain.AttachmentQuotaExceeded, 62)
	// Three ids in one message: more than it carries.
	refused(do(mux, "owner", "POST", chat1+"/messages", `{"text":"x","attachments":["a","b","c"]}`), http.StatusConflict, domain.AttachmentTooManyFiles, 2)
}

// A message of files alone is sent and shows its files; without text and files it is refused. A sent file is read by
// every reader of the chat and by nobody else; a draft only by its uploader, who alone may send or remove it.
func TestFilesAreSentReadAndGuarded(t *testing.T) {
	t.Parallel()
	mux, _ := filesSetup(t, apiLimits)
	if rec := do(mux, "owner", "POST", chat1+"/messages", `{"text":"  ","attachments":[]}`); rec.Code != http.StatusBadRequest || errorCode(rec) != "invalid_message" {
		t.Fatalf("an empty message: %d %s", rec.Code, rec.Body)
	}
	draft := uploaded(t, mux, "owner", chat1, "plan.txt", "the owner's draft")
	inP2 := uploaded(t, mux, "owner", chat2, "other.txt", "of the other chat")
	inMain := uploaded(t, mux, "owner", own, "main.txt", "of the owner's main chat")
	// Another person who may use the chat: the draft is not theirs to read, remove or send.
	if rec := do(mux, "admin", "GET", chat1+"/attachments/"+draft.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("admin reads the owner's draft: %d", rec.Code)
	}
	if rec := do(mux, "admin", "DELETE", chat1+"/attachments/"+draft.ID, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("admin removes the owner's draft: %d", rec.Code)
	}
	if rec := do(mux, "admin", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"mine now","attachments":[%q]}`, draft.ID)); rec.Code != http.StatusBadRequest ||
		errorCode(rec) != "unknown_attachment" {
		t.Fatalf("admin sends the owner's draft: %d %s", rec.Code, rec.Body)
	}
	// A file of another chat goes with no message of this one, whoever asks, and is not read through this one.
	for _, id := range []string{inP2.ID, inMain.ID} {
		if rec := do(mux, "owner", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"look","attachments":[%q]}`, id)); rec.Code != http.StatusBadRequest ||
			errorCode(rec) != "unknown_attachment" {
			t.Fatalf("a file of another chat was sent: %d %s", rec.Code, rec.Body)
		}
		if rec := do(mux, "owner", "GET", chat1+"/attachments/"+id, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("a file of another chat read through this one: %d", rec.Code)
		}
	}
	if rec := do(mux, "owner", "GET", chat1+"/messages", ""); !strings.Contains(rec.Body.String(), `"messages":[]`) {
		t.Fatalf("a refused message was stored: %s", rec.Body)
	}
	rec := do(mux, "owner", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"","attachments":[%q],"requestKey":"key-0001"}`, draft.ID))
	var sent httpapi.MessageView
	if err := json.Unmarshal(rec.Body.Bytes(), &sent); err != nil || rec.Code != http.StatusCreated || sent.Text != "" || len(sent.Attachments) != 1 ||
		sent.Attachments[0].Name != "plan.txt" || sent.Attachments[0].Kind != "text" {
		t.Fatalf("sent %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"","attachments":[%q],"requestKey":"key-0001"}`, draft.ID)); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `"name":"plan.txt"`) {
		t.Fatalf("the retry: %d %s", rec.Code, rec.Body)
	}
	// Every reader of the chat sees the message with its file and may download it, served as a download that cannot run.
	list := do(mux, "admin", "GET", chat1+"/messages", "")
	if !strings.Contains(list.Body.String(), `"attachments":[{"id":"`+draft.ID+`","name":"plan.txt","size":17,"contentType":"text/plain; charset=utf-8","kind":"text"`) {
		t.Fatalf("the admin's list: %s", list.Body)
	}
	got := do(mux, "admin", "GET", chat1+"/attachments/"+draft.ID, "")
	if got.Code != http.StatusOK || got.Body.String() != "the owner's draft" || got.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(got.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(got.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download %d %q %v", got.Code, got.Body, got.Header())
	}
	for user, base := range map[string]string{"stranger": chat1, "owner": chat2, "admin": own} {
		if rec := do(mux, user, "GET", base+"/attachments/"+draft.ID, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s reads it through %s: %d", user, base, rec.Code)
		}
	}
	if rec := do(mux, "", "GET", chat1+"/attachments/"+draft.ID, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous download %d", rec.Code)
	}
	// A sent file stays with its message.
	if rec := do(mux, "owner", "DELETE", chat1+"/attachments/"+draft.ID, ""); rec.Code != http.StatusConflict || errorCode(rec) != "attachment_sent" {
		t.Fatalf("removing a sent file: %d %s", rec.Code, rec.Body)
	}
	// The main chat is its owner's alone: nobody else reads its file, by any route.
	if rec := do(mux, "owner", "POST", own+"/messages", fmt.Sprintf(`{"text":"see","attachments":[%q]}`, inMain.ID)); rec.Code != http.StatusCreated {
		t.Fatalf("the main chat's message: %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "GET", own+"/attachments/"+inMain.ID, ""); rec.Code != http.StatusOK {
		t.Fatalf("the owner reads their main chat's file: %d", rec.Code)
	}
	for _, base := range []string{own, chat1, "/api/projects/user:owner/orchestrator"} {
		if rec := do(mux, "admin", "GET", base+"/attachments/"+inMain.ID, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("admin reads the owner's main chat file through %s: %d", base, rec.Code)
		}
	}
}

// An image is shown inline for a preview, still with nosniff and the sandbox.
func TestImageIsServedInline(t *testing.T) {
	t.Parallel()
	mux, _ := filesSetup(t, apiLimits)
	shot := uploaded(t, mux, "owner", chat1, "shot.png", pngBytes)
	got := do(mux, "owner", "GET", chat1+"/attachments/"+shot.ID, "")
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(got.Header().Get("Content-Disposition"), "inline") ||
		got.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("%d %v", got.Code, got.Header())
	}
}

// Without a file store the chat still takes text; uploads answer 503.
func TestAttachmentsOffKeepsTheChat(t *testing.T) {
	t.Parallel()
	mux := setup(t)
	if rec := send(mux, "owner", chat1+"/attachments", "a.txt", "x"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("upload %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", chat1+"/messages", `{"text":"hi","attachments":["x"]}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a message with a file %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", chat1+"/messages", `{"text":"hi"}`); rec.Code != http.StatusCreated {
		t.Fatalf("a plain message %d %s", rec.Code, rec.Body)
	}
}

// The web's contract (web/src/features/projectChat reads testdata/chat_attachments.golden.json): the kinds a file may
// be, the refusal codes with their statuses, and the shapes of a file, the limits, a refusal and a message with a file.
// Change the API, the golden (go test -update) and the web's types together.
func TestChatAttachmentsContract(t *testing.T) {
	t.Parallel()
	mux, _ := filesSetup(t, apiLimits)
	a := uploaded(t, mux, "owner", chat1, "shot.png", pngBytes)
	a.CreatedAt = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	refusal := send(mux, "owner", chat1+"/attachments", "big.txt", strings.Repeat("x", 65))
	limits := do(mux, "owner", "GET", chat1+"/attachments/limits", "")
	sent := do(mux, "owner", "POST", chat1+"/messages", fmt.Sprintf(`{"text":"","attachments":[%q]}`, a.ID))
	var message map[string]any
	if err := json.Unmarshal(sent.Body.Bytes(), &message); err != nil {
		t.Fatal(err)
	}
	fields := func(v any) []string {
		b, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	file := message["attachments"].([]any)[0]
	got, err := json.MarshalIndent(map[string]any{
		"kinds":            domain.AttachmentKinds,
		"errors":           httpapi.AttachmentStatus,
		"messageErrors":    map[string]int{"unknown_attachment": http.StatusBadRequest, "invalid_message": http.StatusBadRequest},
		"removeErrors":     map[string]int{"attachment_sent": http.StatusConflict},
		"unavailable":      map[string]int{"attachments_unavailable": http.StatusServiceUnavailable},
		"attachmentFields": fields(file),
		"attachment":       a,
		"limits":           json.RawMessage(strings.TrimSpace(limits.Body.String())),
		"refusal":          json.RawMessage(strings.TrimSpace(refusal.Body.String())),
		"postFields":       fields(httpapi.PostMessageRequest{Text: "t", RequestKey: "k", Attachments: []string{"a"}}),
		"upload":           map[string]string{"method": "POST", "path": "attachments", "part": "file"},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "chat_attachments.golden.json")
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("the contract changed (go test -update rewrites it, then change the web's types):\n%s", got)
	}
}
