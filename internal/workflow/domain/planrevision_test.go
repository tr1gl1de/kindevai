package domain

import (
	"errors"
	"testing"
	"time"
)

func revStep(key, role string, deps ...string) PlanStep {
	return PlanStep{Key: key, Title: key, Repository: "api", Role: role, DependsOn: deps, Scope: []string{"src/"}}
}

func revPlan(steps ...PlanStep) Plan {
	return Plan{Risk: RiskL1, MaxParallel: 2, Summary: "s", Steps: steps}
}

// revExec is a running execution of p whose steps are in the given states (missing ones are PENDING/READY by promote).
func revExec(t *testing.T, p Plan) Execution {
	t.Helper()
	n := 0
	rev, err := NewPlanRevision("T", 1, p, RiskL1, []string{"api", "web"}, "p", time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return NewExecution("E", rev, func() string { n++; return string(rune('a' + n)) }, time.Unix(0, 0))
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

func TestRevisionCannotBypassTheReviewGate(t *testing.T) {
	t.Parallel()
	cur := revPlan(revStep("impl", ""), revStep("review", StepRoleReviewer, "impl"), revStep("ship", "", "review"))
	e := revExec(t, cur)
	wantCode(t, CheckRevision(cur, revPlan(revStep("impl", ""), revStep("review", StepRoleReviewer, "impl"), revStep("ship", "")), e),
		"revision_drops_dependency")
	wantCode(t, CheckRevision(cur, revPlan(revStep("impl", ""), revStep("ship", "", "impl")), e), "revision_drops_reviewer")
	wantCode(t, CheckRevision(cur, revPlan(revStep("impl", ""), revStep("review", "", "impl"), revStep("ship", "", "review")), e),
		"revision_changes_role")
	if err := CheckRevision(cur, revPlan(revStep("impl", ""), revStep("review", StepRoleReviewer, "impl"),
		revStep("ship", "", "review"), revStep("more", "", "impl")), e); err != nil {
		t.Fatal(err)
	}
}

func TestRevisionCannotReAddACancelledStep(t *testing.T) {
	t.Parallel()
	cur := revPlan(revStep("a", ""), revStep("b", "", "a"))
	e := revExec(t, cur)
	rev, _ := NewPlanRevision("T", 2, revPlan(revStep("a", "")), RiskL1, []string{"api"}, "p", time.Unix(0, 0))
	if err := e.ApplyRevision(rev, func() string { return "x" }); err != nil {
		t.Fatal(err)
	}
	wantCode(t, CheckRevision(revPlan(revStep("a", "")), cur, e), "revision_readds_cancelled_step")
}

func TestRevisionWideningIsPerRepositoryAndPerList(t *testing.T) {
	t.Parallel()
	a := revStep("a", "")
	a.Capabilities = []string{"docker"}
	b := PlanStep{Key: "b", Title: "b", Repository: "web", Scope: []string{"src/"}}
	cur := revPlan(a, b)
	e := revExec(t, cur)
	c := PlanStep{Key: "c", Title: "c", Repository: "web", Scope: []string{"src/"}, Capabilities: []string{"docker"}}
	wantCode(t, CheckRevision(cur, revPlan(a, b, c), e), "revision_widens_capabilities") // docker was api's only
	n := cur
	n.Migrations = []string{"add a table"}
	wantCode(t, CheckRevision(cur, n, e), "revision_widens_impact")
}

func TestStartedStepsAreFrozenAndTaskRevisesOnlyWhileRunning(t *testing.T) {
	t.Parallel()
	cur := revPlan(revStep("a", ""), revStep("b", "", "a"))
	e := revExec(t, cur)
	wantCode(t, CheckRevision(cur, revPlan(revStep("b", "", "a")), e), "revision_drops_started_step") // a is READY
	e.State = ExecutionCancelled
	if err := CheckRevision(cur, cur, e); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
	tk := Task{ID: "T", State: TaskReady, PlanRevision: 1}
	if err := tk.ReviseRunning(2, time.Unix(0, 0)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
}
