package httpapi

import (
	"net/http"
	"testing"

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
