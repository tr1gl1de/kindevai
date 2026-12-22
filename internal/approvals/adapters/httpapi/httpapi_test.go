package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/adapters/httpapi"
	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	bridge "github.com/tr1gl1de/kindevai/internal/approvals/adapters/workflow"
	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	wfdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	wfapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	wf "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var people = map[string]auth.Principal{
	"owner": {UserID: "u-owner", Login: "owner", Owner: true},
	"alice": {UserID: "u-alice", Login: "alice"}, // project admin of p1
	"bob":   {UserID: "u-bob", Login: "bob"},     // member of p1
	"carol": {UserID: "u-carol", Login: "carol"}, // no projects
}

type projects struct{}

func (projects) Visible(_ context.Context, p auth.Principal) ([]app.ProjectRef, error) {
	switch {
	case p.Owner:
		return []app.ProjectRef{{ID: "p1", Name: "Alpha", Role: app.RoleOwner}}, nil
	case p.Login == "alice":
		return []app.ProjectRef{{ID: "p1", Name: "Alpha", Role: app.RoleProjectAdmin}}, nil
	case p.Login == "bob":
		return []app.ProjectRef{{ID: "p1", Name: "Alpha", Role: app.RoleMember}}, nil
	}
	return nil, nil
}

type repos struct{}

func (repos) Repositories(_ context.Context, id string) ([]string, error) {
	if id != "p1" {
		return nil, wf.ErrNotFound
	}
	return []string{"api"}, nil
}

type stack struct {
	h   http.Handler
	d   *sql.DB
	wf  *wfapp.Service
	apv *app.Service
	api *httpapi.Handler
	// refuse: the default fake step-up asks for every scope; while false it confirms approvals and risk policies (KIN-441).
	refuse *atomic.Bool
}

func newStack(t *testing.T) stack {
	t.Helper()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u-owner', 'owner', 'h', 'owner', 'x'), ('u-alice', 'alice', 'h', 'user', 'x'), ('u-bob', 'bob', 'h', 'user', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	var n atomic.Int64
	newID := func() string { return fmt.Sprintf("id%d", n.Add(1)) }
	tx := db.Transactor{DB: d}
	apv := &app.Service{Repo: approvalsdb.New(d), Projects: projects{}, Tx: tx,
		Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Outbox: messaging.NewOutbox(d, messaging.Config{}),
		Now: time.Now, NewID: newID}
	w := &wfapp.Service{Repo: wfdb.New(d), Projects: repos{}, Policy: bridge.Hooks{Svc: apv}, Events: bridge.Hooks{Svc: apv},
		Tx: tx, Now: time.Now, NewID: newID}
	apv.Workflow = bridge.Port{Svc: w}
	mux := http.NewServeMux()
	api := &httpapi.Handler{Service: apv}
	refuse := &atomic.Bool{}
	api.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if sc := scope(r); refuse.Load() || !strings.HasPrefix(sc, "approval") && !strings.HasPrefix(sc, "risk_policy:") {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "step_up_required", "scope": sc})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	api.Register(mux)
	h := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if p, ok := people[r.Header.Get("X-Test-User")]; ok {
			r = r.WithContext(auth.WithPrincipal(r.Context(), p))
		}
		mux.ServeHTTP(rw, r)
	})
	return stack{h: h, d: d, wf: w, apv: apv, api: api, refuse: refuse}
}

func (s stack) do(t *testing.T, user, method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	r := httptest.NewRequest(method, path, &buf)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Test-User", user)
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func (s stack) list(t *testing.T, user, query string) []map[string]any {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/approvals"+query, nil)
	r.Header.Set("X-Test-User", user)
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body)
	}
	var out []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// hold makes the Owner hold the task ("ask me"): since KIN-514 the only thing that asks before a start.
func (s stack) hold(t *testing.T, taskID string) {
	t.Helper()
	s.apv.Autonomy, s.apv.Facts = approvalsdb.New(s.d), facts{}
	if _, err := s.apv.SetAskMe(t.Context(), people["owner"], taskID, true); err != nil {
		t.Fatal(err)
	}
}

func plan(risk wf.Risk, summary string, scope ...string) wf.Plan {
	return wf.Plan{Risk: risk, MaxParallel: 1, Summary: summary, Steps: []wf.PlanStep{
		{Key: "backend", Title: "API", Repository: "api", Scope: scope}}}
}

func pendingExecute(t *testing.T, items []map[string]any) map[string]any {
	t.Helper()
	for _, it := range items {
		if it["scope"] == "execute" && it["state"] == "pending" {
			return it
		}
	}
	t.Fatalf("no pending execute approval in %v", items)
	return nil
}

func count(t *testing.T, d *sql.DB, q string) int {
	t.Helper()
	var n int
	if err := d.QueryRowContext(t.Context(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The Approval Center end to end on SQLite: the policy raises the AI's L1 to L2, the task waits for the Owner,
// a newer revision makes the old approval stale (409), only the Owner decides (403), decisions are audited.
func TestApprovalCenterFlow(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, err := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	s.hold(t, task.ID)
	if _, err := s.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	r1, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner")
	if err != nil {
		t.Fatal(err)
	}
	if r1.Risk() != wf.RiskL2 {
		t.Fatalf("effective risk = %s, want the policy's L2", r1.Risk())
	}
	if got, _ := s.wf.Task(ctx, task.ID); got.State != wf.TaskAwaitingApproval {
		t.Fatalf("task = %s", got.State)
	}

	pend := s.list(t, "owner", "?state=pending")
	if len(pend) != 2 {
		t.Fatalf("pending = %v", pend)
	}
	old := pendingExecute(t, pend)
	if old["risk"] != "L2" || old["proposedRisk"] != "L1" || old["projectName"] != "Alpha" {
		t.Fatalf("approval = %v", old)
	}
	if got := s.list(t, "alice", ""); len(got) != 2 {
		t.Fatalf("project admin sees %d", len(got))
	}
	if got := s.list(t, "bob", ""); len(got) != 0 {
		t.Fatalf("member sees %d", len(got))
	}
	if w, _ := s.do(t, "owner", http.MethodGet, "/api/approvals?state=weird", nil); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad filter = %d", w.Code)
	}
	// KIN-25: the task page lists the task's approvals.
	if got := s.list(t, "owner", "?taskId="+task.ID); len(got) != 2 {
		t.Fatalf("approvals of the task = %d", len(got))
	}
	if got := s.list(t, "owner", "?taskId=other"); len(got) != 0 {
		t.Fatalf("approvals of another task = %d", len(got))
	}

	approve1 := map[string]any{"planRevision": 1, "planHash": r1.Hash(), "comment": ""}
	for _, u := range []string{"alice", "bob"} {
		if w, _ := s.do(t, u, http.MethodPost, "/api/approvals/"+old["id"].(string)+"/approve", approve1); w.Code != http.StatusForbidden {
			t.Fatalf("%s approve = %d", u, w.Code)
		}
	}

	// The plan chat produces revision 2: revision 1 can no longer be approved.
	r2, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v2", "db/migrations", "docs"), "chat")
	if err != nil {
		t.Fatal(err)
	}
	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+old["id"].(string)+"/approve", approve1)
	if w.Code != http.StatusConflict || body["error"] != "stale_revision" {
		t.Fatalf("approve old revision = %d %v", w.Code, body)
	}
	cur := pendingExecute(t, s.list(t, "owner", "?state=pending"))
	w, body = s.do(t, "owner", http.MethodPost, "/api/approvals/"+cur["id"].(string)+"/approve", approve1)
	if w.Code != http.StatusConflict || body["error"] != "stale_revision" {
		t.Fatalf("approve the new approval with the old revision = %d %v", w.Code, body)
	}

	w, body = s.do(t, "alice", http.MethodGet, "/api/approvals/"+cur["id"].(string), nil)
	if w.Code != http.StatusOK || body["canDecide"] != false || body["previous"] == nil || len(body["changes"].([]any)) == 0 {
		t.Fatalf("detail for the project admin = %d %v", w.Code, body)
	}
	if w, _ := s.do(t, "bob", http.MethodGet, "/api/approvals/"+cur["id"].(string), nil); w.Code != http.StatusNotFound {
		t.Fatalf("member detail = %d", w.Code)
	}
	if _, body := s.do(t, "owner", http.MethodGet, "/api/approvals/"+cur["id"].(string), nil); body["canDecide"] != true {
		t.Fatal("the Owner can decide")
	}

	reject := map[string]any{"planRevision": 2, "planHash": r2.Hash(), "comment": " "}
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+cur["id"].(string)+"/reject", reject); w.Code != http.StatusUnprocessableEntity || body["field"] != "comment" {
		t.Fatalf("reject without comment = %d %v", w.Code, body)
	}
	approve2 := map[string]any{"planRevision": 2, "planHash": r2.Hash(), "comment": "migration reviewed"}
	w, body = s.do(t, "owner", http.MethodPost, "/api/approvals/"+cur["id"].(string)+"/approve", approve2)
	if w.Code != http.StatusOK || body["state"] != "approved" || body["approver"] != "owner" {
		t.Fatalf("approve = %d %v", w.Code, body)
	}
	if got, _ := s.wf.Task(ctx, task.ID); got.State != wf.TaskReady {
		t.Fatalf("task after approval = %s", got.State)
	}
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+cur["id"].(string)+"/approve", approve2); w.Code != http.StatusConflict || body["error"] != "already_decided" {
		t.Fatalf("second decision = %d %v", w.Code, body)
	}

	// integrate_dev is separate and waits for verification.
	var integ map[string]any
	for _, it := range s.list(t, "owner", "?state=pending") {
		if it["scope"] == "integrate_dev" {
			integ = it
		}
	}
	if integ == nil || integ["planRevision"].(float64) != 2 {
		t.Fatalf("integrate_dev request = %v", integ)
	}
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+integ["id"].(string)+"/approve", approve2); w.Code != http.StatusConflict || body["error"] != "not_ready" {
		t.Fatalf("integrate_dev before verification = %d %v", w.Code, body)
	}

	if n := count(t, s.d, "SELECT count(*) FROM audit_events WHERE kind = 'approval.approved'"); n != 1 {
		t.Fatalf("approved audit events = %d", n)
	}
	if n := count(t, s.d, "SELECT count(*) FROM audit_events WHERE kind = 'approval.superseded'"); n != 2 {
		t.Fatalf("superseded audit events = %d", n)
	}
	if n := count(t, s.d, "SELECT count(*) FROM outbox_events WHERE topic = 'telegram.approval_requested'"); n != 2 {
		t.Fatalf("notifications = %d", n)
	}
}

func TestRiskPolicyAPI(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	w, body := s.do(t, "alice", http.MethodGet, "/api/projects/p1/risk-policy", nil)
	if w.Code != http.StatusOK || body["custom"] != false || len(body["rules"].([]any)) != 4 {
		t.Fatalf("default policy = %d %v", w.Code, body)
	}
	recommended := body["defaults"] // KIN-593: the recommended rules come from the server, with or without own ones
	if !reflect.DeepEqual(recommended, body["rules"]) || len(recommended.([]any)) != 4 {
		t.Fatalf("defaults = %v", recommended)
	}
	if w, _ := s.do(t, "bob", http.MethodGet, "/api/projects/p1/risk-policy", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", w.Code)
	}
	version := body["version"]
	if body["maxPatterns"] != float64(domain.MaxPatterns) {
		t.Fatalf("maxPatterns = %v", body["maxPatterns"])
	}
	req := map[string]any{"version": version, "rules": []map[string]any{{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}
	if w, _ := s.do(t, "alice", http.MethodPut, "/api/projects/p1/risk-policy", req); w.Code != http.StatusForbidden {
		t.Fatalf("project admin write = %d", w.Code)
	}
	w, body = s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", req)
	if w.Code != http.StatusOK || body["custom"] != true || !reflect.DeepEqual(body["defaults"], recommended) {
		t.Fatalf("owner write = %d %v", w.Code, body)
	}
	if _, body := s.do(t, "alice", http.MethodGet, "/api/projects/p1/risk-policy", nil); !reflect.DeepEqual(body["defaults"], recommended) ||
		reflect.DeepEqual(body["rules"], recommended) {
		t.Fatalf("own rules = %v", body)
	}
	if w, body := s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", req); w.Code != http.StatusConflict || body["error"] != "policy_changed" {
		t.Fatalf("stale write = %d %v", w.Code, body)
	}
	bad := map[string]any{"version": body["version"], "rules": []map[string]any{{"category": "paths", "risk": "L3", "patterns": []string{"../x"}}}}
	if w, body := s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", bad); w.Code != http.StatusUnprocessableEntity || body["field"] != "rules[0].patterns[0]" {
		t.Fatalf("bad pattern = %d %v", w.Code, body)
	}
	if w, _ := s.do(t, "owner", http.MethodGet, "/api/projects/p9/risk-policy", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project = %d", w.Code)
	}

	// The new rule takes effect for the next plan.
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Invoices", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	rev, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL0, "s", "billing/invoice.go"), "planner")
	if err != nil || rev.Risk() != wf.RiskL3 {
		t.Fatalf("revision = %v, %v", rev.Risk(), err)
	}
	if n := count(t, s.d, "SELECT count(*) FROM audit_events WHERE kind = 'risk_policy.updated'"); n != 1 {
		t.Fatalf("policy audit events = %d", n)
	}
}

// KIN-593: a stored path that does not work as written is named by GET and PUT, and blocks neither the switch nor the save.
func TestRiskPolicyNamesSuspectPaths(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	stored, err := domain.NewPolicy([]domain.Rule{{Category: domain.CategoryPaths, Risk: domain.RiskL0, Patterns: []string{"{a,b}/**", "ok/**"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := approvalsdb.New(s.d).SavePolicy(t.Context(), "p1", stored, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"pattern": "{a,b}/**", "code": "pattern_braces"}}
	check := func(w *httptest.ResponseRecorder, body map[string]any, risk string) {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %v", w.Code, body)
		}
		rules := body["rules"].([]any)
		first := rules[0].(map[string]any)
		if !reflect.DeepEqual(first["suspect"], want) || first["risk"] != risk || len(first["patterns"].([]any)) != 2 {
			t.Fatalf("rule = %v", first)
		}
		if _, has := rules[1].(map[string]any)["suspect"]; has {
			t.Fatalf("a rule without such paths = %v", rules[1])
		}
	}
	w, body := s.do(t, "owner", http.MethodGet, "/api/projects/p1/risk-policy", nil)
	check(w, body, "L0")
	if body["version"] != stored.Version(true) {
		t.Fatal("the marks changed the version")
	}
	// The rules go back as they came, marks included, with the category switched on.
	body["rules"].([]any)[0].(map[string]any)["risk"] = "L2"
	w, body = s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", map[string]any{"version": body["version"], "rules": body["rules"]})
	check(w, body, "L2")
}

// A runner reports changes beyond the approved scope: the step stops and waits for the Owner (SQLite end to end).
func TestFilesOutsideTheScopeNoLongerStopTheStep(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Docs", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	if _, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL0, "s", "docs"), "planner"); err != nil {
		t.Fatal(err)
	}
	ex, err := s.wf.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	step := ex.StepByKey("backend").ID
	l, err := s.wf.Claim(ctx, step, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.wf.StartStep(ctx, step, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	// The runner gateway (KIN-23) calls the use case with the authenticated runner's report.
	if _, err := s.apv.CheckChanges(ctx, app.StepChanges{StepID: step, RunnerID: "r1", Fence: l.Fence,
		Changed: []string{"docs/a.md", "internal/auth/x.go"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.wf.Execution(ctx, ex.ID)
	if st := got.Step(step); st.State != wf.StepRunning {
		t.Fatalf("step = %+v", st)
	}
	for _, it := range s.list(t, "owner", "?state=pending") {
		if it["reason"] == "scope_exceeded" || it["scope"] == "execute" {
			t.Fatalf("asked about the changed files: %v", it)
		}
	}
}

// KIN-97: GET /api/tasks/{id}/revisions/{n} returns any revision with the previous one (or ?base=) and the
// structured diff, for every role that sees the task; another project's task or a bad revision is 404.
func TestRevisionDiffAPI(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, err := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	p1 := plan(wf.RiskL0, "v1", "docs")
	p1.Tests = []string{"go test ./..."}
	if _, err := s.wf.SubmitPlan(ctx, task.ID, p1, "planner"); err != nil {
		t.Fatal(err)
	}
	p2 := plan(wf.RiskL0, "v2", "docs", "README.md")
	p2.Tests = []string{"go test ./...", "make lint"}
	if _, err := s.wf.SubmitPlan(ctx, task.ID, p2, "chat"); err != nil {
		t.Fatal(err)
	}
	url := "/api/tasks/" + task.ID + "/revisions/"

	for _, u := range []string{"owner", "alice", "bob"} {
		w, body := s.do(t, u, http.MethodGet, url+"2", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", u, w.Code, w.Body)
		}
		rev, prev := body["revision"].(map[string]any), body["previous"].(map[string]any)
		if rev["number"].(float64) != 2 || prev["number"].(float64) != 1 || body["task"].(map[string]any)["planRevision"].(float64) != 2 {
			t.Fatalf("%s: body = %v", u, body)
		}
		if tests := rev["plan"].(map[string]any)["tests"].([]any); len(tests) != 2 {
			t.Fatalf("%s: plan tests = %v", u, tests)
		}
	}
	_, body := s.do(t, "bob", http.MethodGet, url+"2", nil)
	changes := body["changes"].([]any)
	byField := map[string]map[string]any{}
	for _, c := range changes {
		byField[c.(map[string]any)["field"].(string)] = c.(map[string]any)
	}
	if len(changes) != 3 || byField["summary"]["after"] != "v2" {
		t.Fatalf("changes = %v", changes)
	}
	if added := byField["scope"]["added"].([]any); len(added) != 1 || added[0] != "README.md" || byField["scope"]["stepKey"] != "backend" {
		t.Fatalf("scope change = %v", byField["scope"])
	}
	if added := byField["tests"]["added"].([]any); len(added) != 1 || added[0] != "make lint" {
		t.Fatalf("tests change = %v", byField["tests"])
	}
	if removed := byField["tests"]["removed"].([]any); len(removed) != 0 {
		t.Fatalf("tests removed = %v", removed)
	}

	// Revision 1 has no previous revision; ?base= compares any two.
	if w, body := s.do(t, "bob", http.MethodGet, url+"1", nil); w.Code != http.StatusOK || body["previous"] != nil || len(body["changes"].([]any)) != 0 {
		t.Fatalf("revision 1 = %d %v", w.Code, body)
	}
	if w, body := s.do(t, "owner", http.MethodGet, url+"1?base=2", nil); w.Code != http.StatusOK || body["previous"].(map[string]any)["number"].(float64) != 2 {
		t.Fatalf("1 against 2 = %d %v", w.Code, body)
	}
	for _, q := range []string{"2?base=2", "2?base=x", "2?base=-1"} {
		if w, body := s.do(t, "owner", http.MethodGet, url+q, nil); w.Code != http.StatusUnprocessableEntity || body["field"] != "base" {
			t.Fatalf("%s = %d %v", q, w.Code, body)
		}
	}
	for _, c := range []struct{ user, path string }{
		{"carol", url + "2"},                     // not a member of p1
		{"owner", url + "3"},                     // no such revision
		{"owner", url + "0"},                     // revisions start at 1
		{"owner", url + "two"},                   // not a number
		{"owner", url + "1?base=7"},              // no such base
		{"owner", "/api/tasks/nope/revisions/1"}, // no such task
	} {
		if w, body := s.do(t, c.user, http.MethodGet, c.path, nil); w.Code != http.StatusNotFound || body["error"] != "not_found" {
			t.Fatalf("%s %s = %d %v", c.user, c.path, w.Code, body)
		}
	}
}

// KIN-597: POST reset answers custom:false behind the same step-up as PUT, and leaves an open request as it was.
func TestRiskPolicyResetAPI(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	const path = "/api/projects/p1/risk-policy"
	_, body := s.do(t, "owner", http.MethodGet, path, nil)
	req := map[string]any{"version": body["version"], "rules": []map[string]any{{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}
	_, body = s.do(t, "owner", http.MethodPut, path, req)
	version := body["version"]

	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Invoices", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	if _, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL0, "s", "billing/invoice.go"), "planner"); err != nil {
		t.Fatal(err)
	}
	const pending = "SELECT count(*) FROM approvals WHERE state = 'pending' AND risk = 'L3'"
	open := count(t, s.d, pending)
	if open == 0 {
		t.Fatal("no open request to keep")
	}

	if body["defaultsVersion"] == "" || body["defaultsVersion"] == nil {
		t.Fatalf("no defaultsVersion: %v", body)
	}
	in := map[string]any{"version": version, "defaultsVersion": body["defaultsVersion"]}
	other := map[string]any{"version": version, "defaultsVersion": "older"}
	if w, body := s.do(t, "owner", http.MethodPost, path+"/reset", other); w.Code != http.StatusConflict || body["error"] != "policy_changed" {
		t.Fatalf("other defaults = %d %v", w.Code, body)
	}
	if w, _ := s.do(t, "alice", http.MethodPost, path+"/reset", in); w.Code != http.StatusForbidden {
		t.Fatalf("project admin reset = %d", w.Code)
	}
	if w, body := s.do(t, "owner", http.MethodPost, path+"/reset", map[string]any{"version": "old", "defaultsVersion": in["defaultsVersion"]}); w.Code != http.StatusConflict || body["error"] != "policy_changed" {
		t.Fatalf("stale reset = %d %v", w.Code, body)
	}
	s.refuse.Store(true)
	if w, body := s.do(t, "owner", http.MethodPost, path+"/reset", in); w.Code != http.StatusForbidden || body["scope"] != "risk_policy:p1" {
		t.Fatalf("reset without step-up = %d %v", w.Code, body)
	}
	s.refuse.Store(false)
	w, body := s.do(t, "owner", http.MethodPost, path+"/reset", in)
	if w.Code != http.StatusOK || body["custom"] != false || !reflect.DeepEqual(body["rules"], body["defaults"]) {
		t.Fatalf("reset = %d %v", w.Code, body)
	}
	if _, body := s.do(t, "owner", http.MethodGet, path, nil); body["custom"] != false {
		t.Fatalf("after reset = %v", body)
	}
	if n := count(t, s.d, "SELECT count(*) FROM risk_policies"); n != 0 {
		t.Fatalf("stored policies = %d", n)
	}
	if n := count(t, s.d, pending); n != open {
		t.Fatalf("open requests = %d, want %d", n, open)
	}
	if n := count(t, s.d, "SELECT count(*) FROM audit_events WHERE kind = 'risk_policy.reset'"); n != 1 {
		t.Fatalf("reset audit events = %d", n)
	}
}
