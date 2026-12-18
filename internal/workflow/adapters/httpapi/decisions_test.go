package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-480): readers of the project list a task's decision requests (the agent's text as plain fields); who may
// work on the task answers with one of the options — the same answer again is 200, another 409, an unknown option 422;
// others get 404.
func TestDecisionsAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Decisions = repo
	svc.Access = access{"owner": {"p1": app.RoleOwner}, "viewer": {"p1": "viewer"}, "outsider": {"p2": app.RoleProjectAdmin}}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Decide", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: domain.RiskL1, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A", Repository: "acme/app"}}}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPlan(ctx, task.ID, plan, "owner"); err != nil {
		t.Fatal(err)
	}
	e, err := svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := e.Steps[0].ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"kind":"choice","question":"<b>Which</b> store?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}],"recommended":"a"}`
	if err := svc.RecordAgentReport(ctx, id, "r1", l.Fence, domain.AgentReport{Session: "sess", Decision: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CompleteStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/decisions"
	var seen DecisionsView
	if code := call(t, srv, "viewer", http.MethodGet, path, "", &seen); code != http.StatusOK || len(seen.Decisions) != 1 || seen.CanAnswer {
		t.Fatalf("viewer: %d %+v", code, seen)
	}
	d := seen.Decisions[0]
	if d.State != "open" || d.Kind != "choice" || d.Question != "<b>Which</b> store?" || len(d.Options) != 2 || d.Recommended != "a" ||
		d.StepKey != "a" || d.Answer != "" || d.ExpiresAt.IsZero() {
		t.Fatalf("view %+v", d)
	}
	if code := call(t, srv, "outsider", http.MethodGet, path, "", nil); code != http.StatusNotFound {
		t.Fatalf("outsider: %d", code)
	}
	answer := path + "/" + d.ID + "/answer"
	if code := call(t, srv, "viewer", http.MethodPost, answer, `{"option":"a"}`, nil); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Fatalf("viewer answers: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, answer, `{"option":"c"}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("not offered: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, answer, `{"option":"a","extra":1}`, nil); code == http.StatusOK {
		t.Fatalf("unknown field accepted")
	}
	var got DecisionView
	if code := call(t, srv, "owner", http.MethodPost, answer, `{"option":"b"}`, &got); code != http.StatusOK || got.State != "answered" ||
		got.Answer != "b" || got.AnsweredBy != "owner" {
		t.Fatalf("answer: %d %+v", code, got)
	}
	if code := call(t, srv, "owner", http.MethodPost, answer, `{"option":"b"}`, nil); code != http.StatusOK {
		t.Fatalf("repeat: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, answer, `{"option":"a"}`, nil); code != http.StatusConflict {
		t.Fatalf("other answer: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, path+"/nope/answer", `{"option":"a"}`, nil); code != http.StatusNotFound {
		t.Fatalf("unknown decision: %d", code)
	}
}

// waitingDecision makes a task of risk whose only step waits for an agent's choice between a and b; it returns the
// task and the request's id.
func waitingDecision(t *testing.T, svc *app.Service, risk domain.Risk) (domain.Task, string) {
	t.Helper()
	svc.Decisions = svc.Repo.(*sqlite.Repository)
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Decide", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: risk, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A", Repository: "acme/app"}}}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	rev, err := svc.SubmitPlan(ctx, task.ID, plan, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if rev.Risk() != domain.RiskL1 && rev.Risk() != domain.RiskL0 {
		if _, err := svc.ApprovePlan(ctx, task.ID, rev.Number(), rev.Hash()); err != nil {
			t.Fatal(err)
		}
	}
	e, err := svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := e.Steps[0].ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"kind":"choice","question":"q","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`
	if err := svc.RecordAgentReport(ctx, id, "r1", l.Fence, domain.AgentReport{Session: "sess", Decision: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CompleteStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	ds, err := svc.TaskDecisions(ctx, auth.Principal{UserID: "owner", Owner: true}, task.ID)
	if err != nil || len(ds.Decisions) != 1 {
		t.Fatalf("%+v %v", ds, err)
	}
	return task, ds.Decisions[0].ID
}

// KIN-480 review: answering a decision request of an L2 task needs the step-up of an approval (sensitive), of an L3
// task a single-use one bound to this request and option (dangerous); an L1 task's answer needs none. A refused
// answer (not an option) is refused before any prompt.
func TestAnsweringADecisionOfAnL2TaskNeedsStepUp(t *testing.T) {
	t.Parallel()
	refuse := func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
		})
	}
	srv, svc, _ := newServerWith(t, refuse)
	task, id := waitingDecision(t, svc, domain.RiskL2)
	path := "/api/tasks/" + task.ID + "/decisions/" + id + "/answer"
	if code := call(t, srv, "owner", http.MethodPost, path, `{"option":"c"}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("not an option = %d", code)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(`{"option":"b"}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Config.Handler.ServeHTTP(w, req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "owner", Owner: true})))
	stepuptest.Covers(t, "POST /api/tasks/{id}/decisions/{decision}/answer", "decision:"+stepupscope.Target(id, "b"), w.Code, w.Body.Bytes())

	srv3, svc3, _ := newServerWith(t, refuse)
	task3, id3 := waitingDecision(t, svc3, domain.RiskL3)
	path3 := "/api/tasks/" + task3.ID + "/decisions/" + id3 + "/answer"
	w = httptest.NewRecorder()
	req = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path3, strings.NewReader(`{"option":"a"}`))
	req.Header.Set("Content-Type", "application/json")
	srv3.Config.Handler.ServeHTTP(w, req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "owner", Owner: true})))
	stepuptest.Covers(t, "POST /api/tasks/{id}/decisions/{decision}/answer", "decision_critical:"+stepupscope.Target(id3, "a"), w.Code, w.Body.Bytes())

	srv1, svc1, _ := newServerWith(t, refuse)
	task1, id1 := waitingDecision(t, svc1, domain.RiskL1)
	if code := call(t, srv1, "owner", http.MethodPost, "/api/tasks/"+task1.ID+"/decisions/"+id1+"/answer", `{"option":"a"}`, nil); code != http.StatusOK {
		t.Fatalf("L1 answer = %d", code)
	}
	srvN, svcN, _ := newServerWith(t, nil)
	taskN, idN := waitingDecision(t, svcN, domain.RiskL2)
	var body map[string]string
	if code := call(t, srvN, "owner", http.MethodPost, "/api/tasks/"+taskN.ID+"/decisions/"+idN+"/answer", `{"option":"a"}`, &body); code != http.StatusForbidden || body["error"] != "step_up_required" {
		t.Fatalf("without a step-up service = %d %v", code, body)
	}
}

// allowAll is the Owner's switch on for every repository (KIN-482).
type allowAll struct{}

func (allowAll) MayTakeRecommended(context.Context, string, []string) (*app.Allowance, error) {
	return &app.Allowance{By: "owner"}, nil
}
func (allowAll) RecommendedTaken(context.Context, string, string, string, string, int, string, app.Allowance) error {
	return nil
}

// KIN-482: a request answered with the agent's recommendation by the Owner's setting is shown as such: answered,
// auto, by nobody.
func TestATakenRecommendationIsShownAsAuto(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	svc.Decisions, svc.AutoDecide = svc.Repo.(*sqlite.Repository), allowAll{}
	svc.Access = access{"owner": {"p1": app.RoleOwner}}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Decide", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: domain.RiskL0, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A", Repository: "acme/app"}}}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPlan(ctx, task.ID, plan, "owner"); err != nil {
		t.Fatal(err)
	}
	e, err := svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := e.Steps[0].ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"kind":"choice","question":"Which?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}],"recommended":"b"}`
	if err := svc.RecordAgentReport(ctx, id, "r1", l.Fence, domain.AgentReport{Session: "sess", Decision: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CompleteStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	var seen map[string]any
	if code := call(t, srv, "owner", http.MethodGet, "/api/tasks/"+task.ID+"/decisions", "", &seen); code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	d := seen["decisions"].([]any)[0].(map[string]any)
	if d["state"] != "answered" || d["answer"] != "b" || d["auto"] != true || d["answeredBy"] != nil || seen["canAnswer"] != false {
		t.Fatalf("view %v", seen)
	}
}

// KIN-515: an answer in the owner's own words: exactly one of option and text, plain, bounded; on L3 the step-up is
// bound to those words.
func TestAnswerDecisionInWords(t *testing.T) {
	t.Parallel()
	srv, svc, _ := newServerWith(t, nil)
	task, id := waitingDecision(t, svc, domain.RiskL1)
	path := "/api/tasks/" + task.ID + "/decisions/" + id + "/answer"
	for _, body := range []string{`{}`, `{"option":"a","text":"or this"}`, `{"text":"   "}`, `{"text":"bad\u202etext"}`,
		`{"text":"` + strings.Repeat("я", domain.MaxDecisionAnswer+1) + `"}`} {
		if code := call(t, srv, "owner", http.MethodPost, path, body, nil); code != http.StatusUnprocessableEntity {
			t.Fatalf("%.40s: %d", body, code)
		}
	}
	var got DecisionView
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"<b>Neither</b>, use a queue"}`, &got); code != http.StatusOK ||
		got.State != "answered" || got.AnswerText != "<b>Neither</b>, use a queue" || got.Answer != "" || got.AnsweredBy != "owner" {
		t.Fatalf("answer: %d %+v", code, got)
	}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"<b>Neither</b>, use a queue"}`, nil); code != http.StatusOK {
		t.Fatalf("repeat: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"option":"a"}`, nil); code != http.StatusConflict {
		t.Fatalf("option after text: %d", code)
	}
}

func TestAnswerDecisionInWordsNeedsStepUpBoundToTheText(t *testing.T) {
	t.Parallel()
	refuse := func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
		})
	}
	srv, svc, _ := newServerWith(t, refuse)
	task, id := waitingDecision(t, svc, domain.RiskL3)
	path := "/api/tasks/" + task.ID + "/decisions/" + id + "/answer"
	run := func(text string) string {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(`{"text":"`+text+`"}`))
		req.Header.Set("Content-Type", "application/json")
		srv.Config.Handler.ServeHTTP(w, req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{UserID: "owner", Owner: true})))
		if w.Code != http.StatusForbidden {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	one, two := run("first"), run("second")
	if one == two || !strings.Contains(one, "decision_critical:") {
		t.Fatalf("scopes %s / %s", one, two)
	}
}
