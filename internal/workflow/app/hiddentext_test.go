package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-618: a revision stored before, with characters the Owner cannot see, keeps its hash and is refused with that
// reason; it can still be rejected for a new plan.
func TestPendingPlanWithHiddenCharactersIsRefusedNotApproved(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	task := e.analyzingTask(t)
	first, err := e.svc.SubmitPlan(ctx, task.ID, plan(domain.RiskL2), "planner")
	if err != nil {
		t.Fatal(err)
	}
	old := first.Plan()
	old.Summary += "\U000E0070"
	raw, err := old.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := old.Hash()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := domain.RestorePlanRevision(task.ID, 1, raw, hash, domain.RiskL2, "planner", first.CreatedAt())
	if err != nil {
		t.Fatal(err)
	}
	e.repo.revisions[revKey(task.ID, 1)] = stored

	if _, err := e.svc.ApprovePlan(ctx, task.ID, 1, hash); !errors.Is(err, domain.ErrHiddenText) {
		t.Fatalf("approve: %v", err)
	}
	if got, _ := e.repo.Task(ctx, task.ID); got.State != domain.TaskAwaitingApproval {
		t.Fatalf("task = %s", got.State)
	}
	if got, err := e.svc.RejectPlan(ctx, task.ID, 1, hash); err != nil || got.State != domain.TaskAnalyzing {
		t.Fatalf("reject: %v %s", err, got.State)
	}
}

// KIN-618: the risk policy judges the text the Owner reads, so nothing hidden can split a word it looks for.
func TestTheRiskPolicyJudgesTheSeenText(t *testing.T) {
	t.Parallel()
	e := newEnv()
	task := e.analyzingTask(t)
	p := plan(domain.RiskL1)
	p.Summary = "mig\u200bration"
	if _, err := e.svc.SubmitPlan(t.Context(), task.ID, p, "planner"); err != nil {
		t.Fatal(err)
	}
	if e.policy.saw.Summary != "migration" {
		t.Fatalf("%+q", e.policy.saw.Summary)
	}
}

// storeAsBefore replaces the task's first revision with one holding what only an earlier version stored.
func storeAsBefore(t *testing.T, e env, rev domain.PlanRevision, change func(*domain.Plan)) string {
	t.Helper()
	old := rev.Plan()
	change(&old)
	raw, err := old.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := old.Hash()
	if err != nil {
		t.Fatal(err)
	}
	stored, err := domain.RestorePlanRevision(rev.TaskID(), rev.Number(), raw, hash, rev.Risk(), "planner", rev.CreatedAt())
	if err != nil {
		t.Fatal(err)
	}
	e.repo.revisions[revKey(rev.TaskID(), rev.Number())] = stored
	return hash
}

// KIN-618 review: a plan whose path reads as another one never runs, neither new nor stored before.
func TestPlanWithAHiddenPathNeverStartsWithoutAnApproval(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	task := e.analyzingTask(t)
	disguised := plan(domain.RiskL1)
	disguised.Steps[0].Scope = []string{"internal/au\u200dth"}
	var ve *domain.ValidationError
	if _, err := e.svc.SubmitPlan(ctx, task.ID, disguised, "planner"); !errors.As(err, &ve) || ve.Code != "scope_path" {
		t.Fatalf("submit: %v", err)
	}
	rev, err := e.svc.SubmitPlan(ctx, task.ID, plan(domain.RiskL1), "planner")
	if err != nil {
		t.Fatal(err)
	}
	storeAsBefore(t, e, rev, func(p *domain.Plan) { p.Steps[0].Scope = []string{"internal/au\u200dth"} })
	if _, err := e.svc.StartExecution(ctx, task.ID); !errors.Is(err, domain.ErrHiddenText) {
		t.Fatalf("start: %v", err)
	}
	if _, err := e.repo.RunningExecution(ctx, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an execution started: %v", err)
	}
}

// With a start gate the Owner is asked, where approving answers with the reason and rejecting asks for a new plan.
func TestAReadyPlanWithAHiddenPathGoesBackToTheOwner(t *testing.T) {
	t.Parallel()
	e := newEnv()
	gate := &fakeStarts{decision: StartAllowed}
	e.svc.Starts = gate
	ctx := t.Context()
	id := e.analyzingTask(t).ID
	rev, err := e.svc.SubmitPlan(ctx, id, plan(domain.RiskL1), "planner")
	if err != nil {
		t.Fatal(err)
	}
	hash := storeAsBefore(t, e, rev, func(p *domain.Plan) { p.Steps[0].Scope = []string{"internal/au\u200dth"} })
	if _, err := e.svc.StartExecution(ctx, id); !errors.Is(err, ErrStartHeld) || !errors.Is(err, domain.ErrHiddenText) {
		t.Fatalf("start: %v", err)
	}
	if got, _ := e.repo.Task(ctx, id); got.State != domain.TaskAwaitingApproval || gate.requested != 1 {
		t.Fatalf("task %s, asked %d", got.State, gate.requested)
	}
	if _, err := e.svc.ApprovePlan(ctx, id, 1, hash); !errors.Is(err, domain.ErrHiddenText) {
		t.Fatalf("approve: %v", err)
	}
}

// A run that started before claims no further step of such a plan.
func TestARunningPlanWithAHiddenPathStopsWithTheReason(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	id := e.analyzingTask(t).ID
	rev, err := e.svc.SubmitPlan(ctx, id, plan(domain.RiskL1), "planner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartExecution(ctx, id); err != nil {
		t.Fatal(err)
	}
	storeAsBefore(t, e, rev, func(p *domain.Plan) { p.Steps[0].Scope = []string{"internal/au\u200dth"} })
	if err := e.svc.ScheduleTask(ctx, id); err != nil {
		t.Fatal(err)
	}
	got, _ := e.repo.Task(ctx, id)
	if got.State != domain.TaskFailed || !strings.Contains(got.Reason.Detail, "hidden characters") {
		t.Fatalf("task %s: %q", got.State, got.Reason.Detail)
	}
}
