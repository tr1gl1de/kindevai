package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// revisionEnv: a RUNNING task (one step "only" on api, scope src/) with a discussion turn waiting for its answer.
func revisionEnv(t *testing.T) (planEnv, domain.PlanningRun) {
	t.Helper()
	e, _, run := planDecisionEnv(t)
	if _, err := e.svc.StartExecution(t.Context(), e.task.ID); err != nil {
		t.Fatal(err)
	}
	return e, run
}

func asJSON(t *testing.T, p domain.Plan) string {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return "Added a step.\n\n```json\n" + string(b) + "\n```\n"
}

func withStep(s domain.PlanStep) domain.Plan {
	p := onlyStep()
	p.Steps = append(p.Steps, s)
	return p
}

func TestRunningTask_RevisionAppliesWithoutApproval(t *testing.T) {
	t.Parallel()
	e, run := revisionEnv(t)
	ctx := t.Context()
	planned := e.events.accepted
	next := withStep(domain.PlanStep{Key: "tests", Title: "Tests", Repository: "api", Scope: []string{"src/x_test.go"}, DependsOn: []string{"only"}})
	if err := e.complete(t, run, asJSON(t, next)); err != nil {
		t.Fatal(err)
	}
	task, _ := e.state(t, e.task.ID)
	if task.State != domain.TaskRunning || task.PlanRevision != 2 {
		t.Fatalf("task %s revision %d", task.State, task.PlanRevision)
	}
	ex, err := e.svc.Repo.RunningExecution(ctx, e.task.ID)
	if err != nil || ex.PlanRevision != 2 || len(ex.Steps) != 2 || ex.StepByKey("tests").State != domain.StepPending {
		t.Fatalf("execution %+v err %v", ex, err)
	}
	if ex.StepByKey("only").State != domain.StepReady {
		t.Fatalf("the started plan's step %s", ex.StepByKey("only").State)
	}
	if e.disc.notices(e.task.ID, domain.NoticeRevisionCreated) != 1 {
		t.Fatal("no notice for the revision")
	}
	if len(e.events.accepted) != len(planned) {
		t.Fatalf("an approval flow was started: %v", e.events.accepted)
	}
	var audited bool
	for _, a := range e.audit.entries {
		audited = audited || a.Kind == KindDiscussionRevisionCreated && a.Details["applied"] == "running"
	}
	if !audited {
		t.Fatal("revision not audited")
	}
}

func TestRunningTask_WideningRevisionIsRejected(t *testing.T) {
	t.Parallel()
	for name, step := range map[string]domain.PlanStep{
		"capability": {Key: "x", Title: "X", Repository: "api", Capabilities: []string{"docker"}, Scope: []string{"src/"}},
		"scope":      {Key: "x", Title: "X", Repository: "api", Scope: []string{".github/"}},
		"repository": {Key: "x", Title: "X", Repository: "web", Scope: []string{"src/"}},
		"reads":      {Key: "x", Title: "X", Repository: "api", Scope: []string{"src/"}, Reads: []string{"web"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, run := revisionEnv(t)
			if err := e.complete(t, run, asJSON(t, withStep(step))); err != nil {
				t.Fatal(err)
			}
			if task, _ := e.state(t, e.task.ID); task.PlanRevision != 1 {
				t.Fatalf("revision %d applied", task.PlanRevision)
			}
			if e.disc.notices(e.task.ID, domain.NoticePlanRejected) != 1 {
				t.Fatal("no rejection notice")
			}
		})
	}
}

func TestRunningTask_RaisedRiskAndStartedStepChangesAreRejected(t *testing.T) {
	t.Parallel()
	e, run := revisionEnv(t)
	e.policy.raise = domain.RiskL2 // any change of the risk is refused
	if err := e.complete(t, run, asJSON(t, withStep(domain.PlanStep{Key: "x", Title: "X", Repository: "api", Scope: []string{"src/"}}))); err != nil {
		t.Fatal(err)
	}
	if task, _ := e.state(t, e.task.ID); task.PlanRevision != 1 || e.disc.notices(e.task.ID, domain.NoticePlanRejected) != 1 {
		t.Fatalf("a risk-raising revision was applied: %d", task.PlanRevision)
	}
	// Dropping the step that already runs is refused too.
	err := e.svc.Tx.InTx(t.Context(), func(ctx_ context.Context) error {
		_, err := e.svc.ReviseRunningPlan(ctx_, e.task.ID, domain.Plan{Risk: domain.RiskL1, MaxParallel: 1, Summary: "s",
			Steps: []domain.PlanStep{{Key: "other", Title: "O", Repository: "api", Scope: []string{"src/"}}}}, "p", "m1", 0)
		return err
	})
	var ve *domain.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("got %v", err)
	}
}

func TestRunningTask_RevisionDropsPendingStepAndChangesNothingRunning(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	ctx := t.Context()
	two := withStep(domain.PlanStep{Key: "tests", Title: "Tests", Repository: "api", Scope: []string{"src/"}, DependsOn: []string{"only"}})
	if _, err := e.svc.ReviseRunningPlan(ctx, e.task.ID, two, "p", "m1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ReviseRunningPlan(ctx, e.task.ID, onlyStep(), "p", "m1", 0); err != nil {
		t.Fatal(err)
	}
	ex, _ := e.svc.Repo.RunningExecution(ctx, e.task.ID)
	if st := ex.StepByKey("tests"); st.State != domain.StepCancelled || ex.PlanRevision != 3 {
		t.Fatalf("step %s revision %d", st.State, ex.PlanRevision)
	}
}

// KIN-582: the base revision is compared where the revision is written, not on an earlier read.
func TestRunningTask_RevisionAgainstAStaleBaseIsRefused(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	ctx := t.Context()
	two := withStep(domain.PlanStep{Key: "tests", Title: "Tests", Repository: "api", Scope: []string{"src/"}, DependsOn: []string{"only"}})
	if _, err := e.svc.ReviseRunningPlan(ctx, e.task.ID, two, "p", "m1", 1); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.ReviseRunningPlan(ctx, e.task.ID, onlyStep(), "p", "m2", 1)
	if task, _ := e.state(t, e.task.ID); !errors.Is(err, domain.ErrInvalidTransition) || task.PlanRevision != 2 {
		t.Fatalf("revision %d, err %v", task.PlanRevision, err)
	}
}

func TestRunningTask_NonMemberCannotDiscuss(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	if _, err := e.svc.PostMessage(t.Context(), auth.Principal{UserID: "zoe", Login: "zoe"}, e.task.ID, "add a step"); !errors.Is(err, ErrForbidden) && !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("a non-member wrote to a running task")
	}
}

func TestRunningTask_LoweredRiskIsRejected(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	e.policy.lower = true // the evaluator returns L0 for an L1 plan
	_, err := e.svc.ReviseRunningPlan(t.Context(), e.task.ID, withStep(domain.PlanStep{Key: "x", Title: "X", Repository: "api", Scope: []string{"src/"}}), "p", "m1", 0)
	var ve *domain.ValidationError
	if !errors.As(err, &ve) || ve.Code != "revision_changes_risk" {
		t.Fatalf("got %v", err)
	}
}

func TestRunningTask_RevisionWhilePausedIsRejected(t *testing.T) {
	t.Parallel()
	e, _ := revisionEnv(t)
	if _, err := e.svc.Repo.SetTaskPaused(t.Context(), e.task.ID, true, "owner", t0); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.ReviseRunningPlan(t.Context(), e.task.ID, withStep(domain.PlanStep{Key: "x", Title: "X", Repository: "api", Scope: []string{"src/"}}), "p", "m1", 0)
	var ve *domain.ValidationError
	if !errors.As(err, &ve) || ve.Code != "revision_while_paused" {
		t.Fatalf("got %v", err)
	}
	if task, _ := e.state(t, e.task.ID); task.PlanRevision != 1 {
		t.Fatalf("revision %d", task.PlanRevision)
	}
}
