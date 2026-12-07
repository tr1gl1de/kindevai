package telegram_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// upload is one multipart request the fake Bot API received.
type upload struct {
	path   string
	length int64
	fields map[string]string
	files  map[string]string // form field → "filename:content"
}

// fakeUploads is a Bot API stand-in for sendDocument / sendMediaGroup answering with the queued statuses.
type fakeUploads struct {
	mu      sync.Mutex
	got     []upload
	answers []int
}

func (f *fakeUploads) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := upload{path: r.URL.Path, length: r.ContentLength, fields: map[string]string{}, files: map[string]string{}}
	_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err != nil {
			break
		}
		b, _ := io.ReadAll(p)
		if p.FileName() != "" {
			u.files[p.FormName()] = p.FileName() + ":" + string(b)
		} else {
			u.fields[p.FormName()] = string(b)
		}
	}
	f.got = append(f.got, u)
	status := http.StatusOK
	if len(f.answers) > 0 {
		status, f.answers = f.answers[0], f.answers[1:]
	}
	w.WriteHeader(status)
	if status == http.StatusOK {
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
		return
	}
	_, _ = io.WriteString(w, `{"ok":false,"error_code":413,"description":"Request Entity Too Large"}`)
}

type memFiles map[string]string // artifact id → content (task T1)

func (m memFiles) OpenArtifact(_ context.Context, taskID, id string) (telegram.ArtifactFile, error) {
	c, ok := m[id]
	if !ok || taskID != "T1" {
		return telegram.ArtifactFile{}, telegram.ErrArtifactGone
	}
	return telegram.ArtifactFile{Name: id + ".md", Size: int64(len(c)), Body: io.NopCloser(strings.NewReader(c))}, nil
}

type recipients struct {
	mu      sync.Mutex
	allowed bool
	sent    []string
}

func (r *recipients) DocumentChat(_ context.Context, user, project string) (int64, bool, error) {
	return 42, r.allowed && user == "u1" && project == "p1", nil
}

func (r *recipients) DocumentSent(_ context.Context, p app.DocumentPayload, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, p.UserID+"/"+id)
	return nil
}

func newDocSender(t *testing.T, api *fakeUploads, rc *recipients, logs io.Writer) *telegram.DocumentSender {
	t.Helper()
	s, _ := newSender(t, &fakeAPI{}, bot{token: token})
	srv := httptestServer(t, api)
	s.APIBase, s.Client = srv.URL, srv.Client()
	s.Logger = slog.New(slog.NewTextHandler(logs, nil))
	return &telegram.DocumentSender{Sender: s, Files: memFiles{"A1": "# Report", "A2": "a,b\n1,2"}, Recipients: rc}
}

func docDelivery(t *testing.T, ids ...string) messaging.Delivery {
	t.Helper()
	p := app.DocumentPayload{UserID: "u1", TaskID: "T1", ProjectID: "p1", Title: "Fix login", Language: "en"}
	for _, id := range ids {
		p.Files = append(p.Files, app.DocumentItem{ArtifactID: id, Caption: id + ".md\nTask: Fix login"})
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return messaging.Delivery{Topic: app.TopicTelegramSendDocument, Key: "tgdoc/u1/" + ids[0], Payload: b, Attempt: 1}
}

// KIN-134 AC: one file goes with sendDocument (multipart, streamed with its length known) and its caption; the
// delivery is audited per file; the logs hold neither the token nor the file content.
func TestDeliverDocumentSendsTheFile(t *testing.T) {
	t.Parallel()
	api, rc, logs := &fakeUploads{}, &recipients{allowed: true}, &bytes.Buffer{}
	s := newDocSender(t, api, rc, logs)
	if err := s.Deliver(t.Context(), docDelivery(t, "A1", "GONE")); err != nil {
		t.Fatal(err)
	}
	if len(api.got) != 1 {
		t.Fatalf("requests = %d", len(api.got))
	}
	u := api.got[0]
	if u.path != "/bot"+token+"/sendDocument" || u.fields["chat_id"] != "42" || u.fields["caption"] != "A1.md\nTask: Fix login" ||
		u.files["document"] != "A1.md:# Report" || u.length <= 0 {
		t.Fatalf("upload = %+v", u)
	}
	if strings.Join(rc.sent, ",") != "u1/A1" {
		t.Fatalf("audited = %v", rc.sent)
	}
	if strings.Contains(logs.String(), token) || strings.Contains(logs.String(), "# Report") {
		t.Fatalf("logs leak: %s", logs)
	}
}

// KIN-134 AC: several files of one message go as one album of documents (sendMediaGroup), each with its caption.
func TestDeliverDocumentsAsAnAlbum(t *testing.T) {
	t.Parallel()
	api, rc := &fakeUploads{}, &recipients{allowed: true}
	s := newDocSender(t, api, rc, io.Discard)
	if err := s.Deliver(t.Context(), docDelivery(t, "A1", "A2")); err != nil {
		t.Fatal(err)
	}
	if len(api.got) != 1 {
		t.Fatalf("requests = %d", len(api.got))
	}
	u := api.got[0]
	var media []map[string]string
	if err := json.Unmarshal([]byte(u.fields["media"]), &media); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(u.path, "/sendMediaGroup") || len(media) != 2 || media[0]["type"] != "document" ||
		media[0]["media"] != "attach://file0" || media[1]["caption"] != "A2.md\nTask: Fix login" ||
		u.files["file1"] != "A2.md:a,b\n1,2" {
		t.Fatalf("upload = %+v, media %v", u, media)
	}
	if len(rc.sent) != 2 {
		t.Fatalf("audited = %v", rc.sent)
	}
}

// KIN-134 AC: a recipient no longer allowed (unlinked, left the project, muted, type off) gets nothing; so does a
// message whose files were all deleted; without a bot token nothing is sent either.
func TestDeliverDocumentSkipsWhenNotAllowed(t *testing.T) {
	t.Parallel()
	api := &fakeUploads{}
	s := newDocSender(t, api, &recipients{allowed: false}, io.Discard)
	if err := s.Deliver(t.Context(), docDelivery(t, "A1")); err != nil {
		t.Fatal(err)
	}
	s = newDocSender(t, api, &recipients{allowed: true}, io.Discard)
	if err := s.Deliver(t.Context(), docDelivery(t, "GONE")); err != nil {
		t.Fatal(err)
	}
	s.Bot = bot{err: telegram.ErrNotConfigured}
	if err := s.Deliver(t.Context(), docDelivery(t, "A1")); err != nil {
		t.Fatal(err)
	}
	if len(api.got) != 0 {
		t.Fatalf("sent %d requests", len(api.got))
	}
}

// KIN-134 AC: Telegram refusing the upload (413) is permanent — the message goes dead and its hook sends a link
// and raises the alert; 5xx is retried; nothing is audited for an undelivered file.
func TestDeliverDocumentFailures(t *testing.T) {
	t.Parallel()
	api, rc := &fakeUploads{answers: []int{http.StatusRequestEntityTooLarge, http.StatusBadGateway}}, &recipients{allowed: true}
	s := newDocSender(t, api, rc, io.Discard)
	err := s.Deliver(t.Context(), docDelivery(t, "A1"))
	if err == nil || !messaging.IsPermanent(err) || strings.Contains(err.Error(), token) {
		t.Fatalf("413: %v", err)
	}
	err = s.Deliver(t.Context(), docDelivery(t, "A1"))
	if err == nil || messaging.IsPermanent(err) {
		t.Fatalf("502: %v", err)
	}
	if len(rc.sent) != 0 {
		t.Fatalf("audited undelivered files: %v", rc.sent)
	}
	if err := s.Deliver(t.Context(), messaging.Delivery{Topic: app.TopicTelegramSendDocument, Payload: []byte(`{}`)}); !messaging.IsPermanent(err) {
		t.Fatalf("bad payload: %v", err)
	}
}

func httptestServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}
