package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/agentsettings/app"
	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

type projects struct{}

func (projects) Manages(_ context.Context, a app.Actor, id string) (bool, error) {
	if id != "p1" {
		return false, domain.ErrNotFound
	}
	return a.Owner || a.Login == "admin", nil
}

type audit struct{ kinds []string }

func (a *audit) Record(_ context.Context, e auditapp.Entry) error {
	a.kinds = append(a.kinds, e.Kind)
	return e.Check()
}

var hash = strings.Repeat("a", 64)

func newHandler(t *testing.T) (*Handler, *audit) {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), `INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'p1', 'P', '2026-01-01T00:00:00Z');
		INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')`); err != nil {
		t.Fatal(err)
	}
	au := &audit{}
	svc := &app.Service{Store: sqlite.New(d), Projects: projects{}, Audit: au, Tx: db.Transactor{DB: d},
		RunnerNames: func(context.Context) (map[string]string, error) { return map[string]string{"r1": "laptop"}, nil }}
	if err := svc.Observe(t.Context(), domain.Observation{ProjectID: "p1", Repository: "acme/app", RunnerID: "r1",
		Files: []domain.File{{Path: domain.ClaudeSettings, SHA256: hash}}, Repo: domain.Layer{Deny: []string{"Bash(rm:*)"}},
		Machine: domain.Layer{Allow: []string{"Read"}}, Dropped: []string{"Bash(make lint)"}}); err != nil {
		t.Fatal(err)
	}
	return &Handler{Service: svc}, au
}

func call(t *testing.T, h *Handler, p auth.Principal, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	h.Register(mux)
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), method, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

var (
	owner  = auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	admin  = auth.Principal{UserID: "u2", Login: "admin"}
	member = auth.Principal{UserID: "u3", Login: "dev"}
)

func TestGetIsForOwnerAndAdmins(t *testing.T) {
	t.Parallel()
	h, _ := newHandler(t)
	if w := call(t, h, member, "GET", "/api/projects/p1/agent-settings", nil); w.Code != http.StatusForbidden {
		t.Errorf("member: %d", w.Code)
	}
	w := call(t, h, admin, "GET", "/api/projects/p1/agent-settings", nil)
	var v View
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("admin: %d %s", w.Code, w.Body)
	}
	if v.CanApprove || len(v.Repositories) != 1 || v.Repositories[0].Dropped[0].Runners[0].Name != "laptop" ||
		v.Runners[0].Machine.Allow[0] != "Read" || v.Repositories[0].Repo.Deny[0] != "Bash(rm:*)" {
		t.Errorf("view %+v", v)
	}
}

// AC (KIN-425): an approval needs the Owner and a step-up of exactly its scope; a refused one never asks for a step-up;
// without a step-up service it is refused (fail closed).
func TestApproveIsGuardedByAStepUpOfItsScope(t *testing.T) {
	t.Parallel()
	h, au := newHandler(t)
	req := ApproveRequest{Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: hash, Allow: []string{"Bash(make lint)"}}
	if w := call(t, h, owner, "POST", "/api/projects/p1/agent-settings/approvals", req); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), "step_up_required") {
		t.Errorf("no step-up service: %d %s", w.Code, w.Body)
	}
	var scopes []string
	h.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scopes = append(scopes, scope(r))
			next.ServeHTTP(w, r)
		})
	}
	if w := call(t, h, admin, "POST", "/api/projects/p1/agent-settings/approvals", req); w.Code != http.StatusForbidden {
		t.Errorf("admin: %d", w.Code)
	}
	stale := req
	stale.SHA256 = strings.Repeat("b", 64)
	if w := call(t, h, owner, "POST", "/api/projects/p1/agent-settings/approvals", stale); w.Code != http.StatusConflict {
		t.Errorf("stale hash: %d %s", w.Code, w.Body)
	}
	if len(scopes) != 0 {
		t.Fatalf("a refused request asked for a step-up: %q", scopes)
	}
	ask := ap0(t, req)
	h.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
		})
	}
	if w := call(t, h, owner, "POST", "/api/projects/p1/agent-settings/approvals", req); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), `"scope":"`+WidenScope("p1", ask)+`"`) {
		t.Fatalf("without a grant: %d %s", w.Code, w.Body)
	}
	stepuptest.Covers(t, "POST /api/projects/{id}/agent-settings/approvals", "agent_settings_widen:id")
	h.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			scopes = append(scopes, scope(r))
			next.ServeHTTP(w, r)
		})
	}
	w := call(t, h, owner, "POST", "/api/projects/p1/agent-settings/approvals", req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"approved":true`) {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	ap, _ := domain.NewApproval("p1", req.Repository, req.Path, req.SHA256, req.Allow)
	if len(scopes) != 1 || scopes[0] != WidenScope("p1", ap) || WidenScope("p1", ap) == WidenScope("p1", domain.Approval{}) {
		t.Errorf("scopes %q", scopes)
	}
	if w := call(t, h, owner, "POST", "/api/projects/p1/agent-settings/approvals/revoke",
		RevokeRequest{Repository: "acme/app", Path: domain.ClaudeSettings}); w.Code != http.StatusOK {
		t.Errorf("revoke: %d %s", w.Code, w.Body)
	}
	if strings.Join(au.kinds, ",") != app.KindWideningApproved+","+app.KindWideningRevoked {
		t.Errorf("audit %q", au.kinds)
	}
}

// ap0 is the approval a request asks for.
func ap0(t *testing.T, req ApproveRequest) domain.Approval {
	t.Helper()
	ap, err := domain.NewApproval("p1", req.Repository, req.Path, req.SHA256, req.Allow)
	if err != nil {
		t.Fatal(err)
	}
	return ap
}
