package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

type access struct{}

func (access) CanManage(_ context.Context, _, u string) (bool, error) { return u == "owner", nil }

type noTasks struct{}

func (noTasks) ProjectOf(context.Context, string) (string, error) { return "", domain.ErrNotFound }
func (noTasks) InProject(context.Context, string, []string, []string) ([]domain.TaskRef, error) {
	return nil, nil
}

func setup(t *testing.T) *http.ServeMux {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	return mux
}

func do(mux http.Handler, user, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: user, Login: user}))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestOwnerOnlyChatAndPaging(t *testing.T) {
	t.Parallel()
	mux := setup(t)
	const msgs = "/api/projects/p1/orchestrator/messages"
	if rec := do(mux, "", "GET", msgs, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", rec.Code)
	}
	for _, path := range []string{msgs, "/api/projects/p1/orchestrator/actions"} {
		if rec := do(mux, "stranger", "GET", path, ""); rec.Code != http.StatusNotFound {
			t.Fatalf("%s as stranger %d", path, rec.Code)
		}
	}
	if rec := do(mux, "stranger", "POST", msgs, `{"text":"hi"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("post as stranger %d", rec.Code)
	}
	for i := range 3 {
		if rec := do(mux, "owner", "POST", msgs, fmt.Sprintf(`{"text":"m%d"}`, i)); rec.Code != http.StatusCreated {
			t.Fatalf("post %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := do(mux, "owner", "POST", msgs, `{"text":""}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty %d", rec.Code)
	}
	if rec := do(mux, "owner", "GET", msgs+"?limit=x", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit %d", rec.Code)
	}
	var v httpapi.MessagesView
	rec := do(mux, "owner", "GET", msgs+"?limit=2", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Messages) != 2 || v.Messages[0].Text != "m2" || v.NextBefore == 0 {
		t.Fatalf("page %s", rec.Body)
	}
	rec = do(mux, "owner", "GET", fmt.Sprintf("%s?before=%d", msgs, v.NextBefore), "")
	v = httpapi.MessagesView{}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Messages) != 1 || v.NextBefore != 0 {
		t.Fatalf("page 2 %s", rec.Body)
	}
	rec = do(mux, "owner", "GET", "/api/projects/p1/orchestrator/actions", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Fatalf("actions %d %s", rec.Code, rec.Body)
	}
}

// KIN-580: a message sent again under its request key is the first one, not a second.
func TestPostMessageRequestKey(t *testing.T) {
	t.Parallel()
	mux := setup(t)
	const msgs = "/api/projects/p1/orchestrator/messages"
	first := do(mux, "owner", "POST", msgs, `{"text":"ship it","requestKey":"abcdef0123456789"}`)
	again := do(mux, "owner", "POST", msgs, `{"text":"ship it","requestKey":"abcdef0123456789"}`)
	if first.Code != http.StatusCreated || again.Code != http.StatusOK || first.Body.String() != again.Body.String() {
		t.Fatalf("%d %s / %d %s", first.Code, first.Body, again.Code, again.Body)
	}
	if rec := do(mux, "owner", "POST", msgs, `{"text":"x","requestKey":"short"}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request_key") {
		t.Fatalf("bad key %d %s", rec.Code, rec.Body)
	}
	var list httpapi.MessagesView
	if err := json.Unmarshal(do(mux, "owner", "GET", msgs, "").Body.Bytes(), &list); err != nil || len(list.Messages) != 1 {
		t.Fatalf("messages %+v %v", list, err)
	}
	if list.Messages[0].RequestKey != "abcdef0123456789" { // KIN-620: the author reads the key back
		t.Fatalf("key %+v", list.Messages[0])
	}
}

type mine struct{}

func (mine) Projects(_ context.Context, userID string) ([]domain.ProjectRef, error) {
	if userID != "owner" && userID != "admin" {
		return nil, nil
	}
	return []domain.ProjectRef{{ID: "p1", Name: "A"}}, nil
}

// KIN-652: the same routes without a project are the caller's own chat; nobody reaches another's.
func TestMainChatRoutesAreTheCallersOwn(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner','owner','h','owner','x'), ('admin','admin','h','user','x')",
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Projects: mine{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	const msgs = "/api/orchestrator/messages"
	const body = `{"text":"what runs","requestKey":"draft-00001"}`
	if rec := do(mux, "", "GET", msgs, ""); rec.Code != http.StatusUnauthorized {
		t.Fatal("anonymous", rec.Code)
	}
	if rec := do(mux, "stranger", "POST", msgs, body); rec.Code != http.StatusNotFound {
		t.Fatal("no project, no chat", rec.Code)
	}
	if rec := do(mux, "owner", "POST", msgs, body); rec.Code != http.StatusCreated {
		t.Fatal(rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", msgs, body); rec.Code != http.StatusOK {
		t.Fatal("a retry", rec.Code, rec.Body)
	}
	if rec := do(mux, "admin", "GET", msgs, ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "what runs") {
		t.Fatal(rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "GET", msgs, ""); !strings.Contains(rec.Body.String(), "what runs") || !strings.Contains(rec.Body.String(), "draft-00001") {
		t.Fatal(rec.Body)
	}
	// The key of somebody's chat is no project id.
	if rec := do(mux, "owner", "GET", "/api/projects/user:owner/orchestrator/messages", ""); rec.Code != http.StatusNotFound {
		t.Fatal(rec.Code)
	}
	if rec := do(mux, "owner", "GET", "/api/orchestrator/actions", ""); !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Fatal(rec.Body)
	}
	if rec := do(mux, "owner", "GET", "/api/orchestrator/live", ""); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	if rec := do(mux, "owner", "POST", "/api/orchestrator/stop", `{"runId":"x"}`); rec.Code != http.StatusConflict {
		t.Fatal(rec.Code)
	}
	for _, verb := range []string{"confirm", "dismiss"} {
		if rec := do(mux, "owner", "POST", "/api/orchestrator/actions/nope/"+verb, `{}`); rec.Code != http.StatusNotFound {
			t.Fatal(verb, rec.Code)
		}
	}
}
