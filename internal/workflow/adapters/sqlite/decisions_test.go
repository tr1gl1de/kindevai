package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-480: a step paused for a decision is stored WAITING(decision) with its attempt's checked request; the request
// round-trips, is stored once per attempt, and answered, listed and swept by the queries the workflow uses.
func TestDecisionsRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	repo := sqlite.New(d)
	svc.Decisions = repo
	ctx := t.Context()
	task, e := running(t, svc)
	id := e.StepByKey("backend").ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"kind":"choice","question":"Which store?","options":[{"id":"a","label":"A","detail":"d"},` +
		`{"id":"b","label":"B"}],"recommended":"a"}`
	if err := svc.RecordAgentReport(ctx, id, "r1", l.Fence, domain.AgentReport{Session: "sess", Decision: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	if err := svc.CompleteStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	ex, err := repo.ExecutionByStep(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	st := ex.Step(id)
	if st.State != domain.StepWaiting || st.WaitReason != domain.WaitDecision || st.PinnedRunner != "r1" {
		t.Fatalf("step %+v", st)
	}
	req, ok := st.PendingDecision(l.Fence)
	if !ok || req.Kind != domain.DecisionChoice || len(req.Options) != 2 || req.Options[0].Detail != "d" || req.Recommended != "a" {
		t.Fatalf("pending %+v %v", req, ok)
	}
	list, err := repo.TaskDecisions(ctx, task.ID, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("%+v %v", list, err)
	}
	got := list[0]
	if got.State != domain.DecisionOpen || got.Session != "sess" || got.StepKey != "backend" || got.Fence != l.Fence ||
		got.ProjectID != "p1" || got.Request.Question != "Which store?" || got.ClosedAt != nil || got.ExpiresAt.IsZero() {
		t.Fatalf("stored %+v", got)
	}
	if created, err := repo.CreateDecision(ctx, got); err != nil || created {
		t.Fatalf("again: %v %v", created, err)
	}
	if open, err := repo.OpenDecisions(ctx, 10); err != nil || len(open) != 1 {
		t.Fatalf("open %+v %v", open, err)
	}
	if _, err := got.Answer("b", "u1", t0); err != nil {
		t.Fatal(err)
	}
	got.ResumedFence = 9
	if err := repo.SaveDecision(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, err := repo.Decision(ctx, got.ID)
	if err != nil || back.State != domain.DecisionAnswered || back.Choice != "b" || back.AnsweredBy != "u1" || back.ResumedFence != 9 ||
		back.ClosedAt == nil || !back.ClosedAt.Equal(t0) {
		t.Fatalf("answered %+v %v", back, err)
	}
	if steps, err := repo.StepDecisions(ctx, id, 10); err != nil || len(steps) != 1 || steps[0].ID != got.ID {
		t.Fatalf("step decisions %+v %v", steps, err)
	}
	if open, _ := repo.OpenDecisions(ctx, 10); len(open) != 0 {
		t.Fatalf("still open %+v", open)
	}
	// KIN-515: an answer in the owner's own words round-trips in the same column, apart from any option id.
	words := domain.NewDecision("d-words", got.DecisionRef, got.Request, t0, time.Hour)
	words.Fence++
	if created, err := repo.CreateDecision(ctx, words); err != nil || !created {
		t.Fatalf("create: %v %v", created, err)
	}
	if _, err := words.AnswerText("None of them: use a queue.\nSecond line", "u1", t0); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveDecision(ctx, words); err != nil {
		t.Fatal(err)
	}
	if back, err := repo.Decision(ctx, words.ID); err != nil || back.State != domain.DecisionAnswered || back.Choice != "" ||
		back.Text != "None of them: use a queue.\nSecond line" {
		t.Fatalf("words %+v %v", back, err)
	}
	if _, err := repo.Decision(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := repo.SaveDecision(ctx, domain.Decision{ID: "nope", State: domain.DecisionOpen}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("save missing: %v", err)
	}
}

// KIN-482: a request answered with the agent's recommendation by the owner's setting is stored as such, on create and
// on save; a person's answer is not.
func TestTheTakenRecommendationIsStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	repo := sqlite.New(d)
	ctx := t.Context()
	task, e := running(t, svc)
	req := domain.DecisionRequest{Kind: domain.DecisionChoice, Question: "q", Recommended: "a",
		Options: []domain.DecisionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}}
	ref := domain.DecisionRef{TaskID: task.ID, ProjectID: "p1", ExecutionID: e.ID, StepID: e.StepByKey("backend").ID,
		StepKey: "backend", RunnerID: "r1"}
	ref.Fence = 1
	taken := domain.NewDecision("d1", ref, req, t0, time.Hour)
	if !taken.TakeRecommended(domain.RiskL1, t0) {
		t.Fatal("not taken")
	}
	if created, err := repo.CreateDecision(ctx, taken); err != nil || !created {
		t.Fatalf("%v %v", created, err)
	}
	ref.Fence = 2
	later := domain.NewDecision("d2", ref, req, t0, time.Hour)
	if _, err := repo.CreateDecision(ctx, later); err != nil {
		t.Fatal(err)
	}
	if !later.TakeRecommended(domain.RiskL0, t0) {
		t.Fatal("not taken")
	}
	if err := repo.SaveDecision(ctx, later); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"d1", "d2"} {
		if got, err := repo.Decision(ctx, id); err != nil || !got.Auto || got.Choice != "a" || got.AnsweredBy != "" {
			t.Fatalf("%s: %+v %v", id, got, err)
		}
	}
	if n, err := repo.StepAutoDecisions(ctx, ref.StepID); err != nil || n != 2 {
		t.Fatalf("counted %d %v", n, err)
	}
	if n, err := repo.StepAutoDecisions(ctx, "other"); err != nil || n != 0 {
		t.Fatalf("other step %d %v", n, err)
	}
}

// KIN-518: a second open request of the same step (another fence) is not stored and is no error: the completion that
// offered it goes on instead of failing.
func TestCreateDecisionSecondOpenOfAStepIsNotStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	repo := sqlite.New(d)
	task, _ := running(t, svc)
	req := domain.DecisionRequest{Kind: domain.DecisionChoice, Question: "Q?",
		Options: []domain.DecisionOption{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}}
	mk := func(id string, fence int64) domain.Decision {
		return domain.NewDecision(id, domain.DecisionRef{TaskID: task.ID, ProjectID: task.ProjectID, ExecutionID: "planner_r1",
			StepID: "planner_r1", StepKey: "planner", Fence: fence, RunnerID: "r1"}, req, fixed(), time.Hour)
	}
	ctx := t.Context()
	if created, err := repo.CreateDecision(ctx, mk("d1", 1)); err != nil || !created {
		t.Fatalf("first: %v %v", created, err)
	}
	if created, err := repo.CreateDecision(ctx, mk("d2", 2)); err != nil || created {
		t.Fatalf("second open: %v %v", created, err)
	}
}
