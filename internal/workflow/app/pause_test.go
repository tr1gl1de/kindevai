package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-533: a person pauses one task and resumes it; the scheduler hands a paused task nothing.

func newPauseEnv() (schedEnv, *memAudit) {
	e := newSchedEnv()
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "admin": {"p1": RoleProjectAdmin}, "zoe": {"p2": "starter"}}
	a := &memAudit{}
	e.svc.Audit = a
	return e, a
}

func TestPausedQueuedTaskIsNotStartedUntilResumed(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if got, err := e.repo.Task(t.Context(), task.ID); err != nil || got.State != domain.TaskReady {
		t.Fatalf("a paused queued task must stay READY: %v %v", got.State, err)
	}
	if _, err := e.repo.LatestExecution(t.Context(), task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no execution while paused: %v", err)
	}
	if _, err := e.svc.ResumeTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	got, ex := e.state(t, task.ID)
	if got.State != domain.TaskRunning || ex.Steps[0].State != domain.StepClaimed {
		t.Fatalf("resumed task %s step %s", got.State, ex.Steps[0].State)
	}
}

func twoSteps() domain.Plan {
	return domain.Plan{Risk: domain.RiskL1, MaxParallel: 1, Summary: "s", Steps: []domain.PlanStep{
		{Key: "a", Title: "A", Repository: "api", Capabilities: []string{"git"}, Scope: []string{"src/"}},
		{Key: "b", Title: "B", Repository: "api", Capabilities: []string{"git"}, Scope: []string{"src/"}, DependsOn: []string{"a"}}}}
}

func TestPausedRunningTaskGetsNoNewStepClaimUntilResumed(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, twoSteps())
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	e.schedule(t)
	got, ex := e.state(t, task.ID)
	if got.State != domain.TaskRunning || ex.Steps[0].State != domain.StepClaimed {
		t.Fatalf("task %s step %s", got.State, ex.Steps[0].State)
	}
	e.disp.take()
	if _, err := e.svc.PauseTaskAs(t.Context(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	st := ex.Steps[0]
	if err := e.svc.StartStep(t.Context(), st.ID, "r1", st.Fence); err != nil { // the attempt in flight finishes
		t.Fatal(err)
	}
	if err := e.svc.CompleteStep(t.Context(), st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if c := e.disp.take(); len(c) != 0 {
		t.Fatalf("a paused task is assigned nothing: %v", c)
	}
	if _, err := e.svc.ResumeTaskAs(t.Context(), admin, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if c := e.disp.take(); !slices.Equal(c, []string{"assign r1 b/1 p1 api"}) {
		t.Fatalf("after resume: %v", c)
	}
}

// Review: a task paused while its last step is in flight does not go on to verification (CI, merge) until resumed.
func TestTaskPausedDuringItsLastStepIsNotVerifiedUntilResumed(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	e.schedule(t)
	_, ex := e.state(t, task.ID)
	st := ex.Steps[0]
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.StartStep(t.Context(), st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CompleteStep(t.Context(), st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.state(t, task.ID); got.State != domain.TaskRunning {
		t.Fatalf("paused task moved to %s", got.State)
	}
	got, err := e.svc.ResumeTaskAs(t.Context(), owner, task.ID)
	if err != nil || got.State != domain.TaskVerifying || got.Paused {
		t.Fatalf("resume: %+v %v", got, err)
	}
}

// Review: a closed task has no pause, so a retry can start.
func TestAFailedPausedTaskLosesItsPause(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CancelTask(t.Context(), task.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.repo.TaskPaused(t.Context(), task.ID); p {
		t.Fatal("pause survived the cancellation")
	}
}

// Review: a task BLOCKED for a runner is not paused (its block has its own alerts).
func TestABlockedTaskCannotBePaused(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	e.schedule(t) // no runner: BLOCKED(runner)
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("pause of a blocked task: %v", err)
	}
}

func TestPauseTwiceIsIdempotentAndAudited(t *testing.T) {
	t.Parallel()
	e, a := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	for range 2 {
		if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n := countKind(a, KindTaskPaused); n != 1 {
		t.Fatalf("paused audit entries: %d, want 1", n)
	}
	d, err := e.svc.TaskDetail(t.Context(), owner, task.ID)
	if err != nil || !d.Task.Paused {
		t.Fatalf("detail paused=%v err=%v", d.Task.Paused, err)
	}
	if _, err := e.svc.ResumeTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	if n := countKind(a, KindTaskResumed); n != 1 {
		t.Fatalf("resumed audit entries: %d, want 1", n)
	}
	if e := a.last(KindTaskPaused); e.Subject != auditSubjectTaskPrefix+task.ID || e.ProjectID != "p1" {
		t.Fatalf("audit entry %+v", e)
	}
}

func TestPauseIsRefusedForNonMembersAndFinishedTasks(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	if _, err := e.svc.PauseTaskAs(t.Context(), zoe, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("non-member: %v", err)
	}
	if _, err := e.svc.ResumeTaskAs(t.Context(), zoe, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("non-member resume: %v", err)
	}
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if _, err := e.svc.CancelTask(t.Context(), task.ID, "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("finished task: %v", err)
	}
	if _, err := e.svc.ResumeTaskAs(t.Context(), owner, task.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("resume of a task that is not paused or blocked: %v", err)
	}
}

func TestStartExecutionHoldsAPausedTask(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	if _, err := e.svc.PauseTaskAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartExecution(t.Context(), task.ID); !errors.Is(err, ErrStartHeld) {
		t.Fatalf("start of a paused task: %v", err)
	}
}

func countKind(a *memAudit, kind string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, e := range a.entries {
		if e.Kind == kind {
			n++
		}
	}
	return n
}
