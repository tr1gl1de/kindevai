package app

import (
	"errors"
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
