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

func TestPausedRunningTaskGetsNoNewStepClaimUntilResumed(t *testing.T) {
	t.Parallel()
	e, _ := newPauseEnv()
	task := e.task(t, onlyStep("git"))
	e.schedule(t) // no runner: the task runs, its step waits
	if got, _ := e.state(t, task.ID); got.State != domain.TaskRunning && got.State != domain.TaskBlocked {
		t.Fatalf("task %s", got.State)
	}
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"git"}, DiskHeavyAllowed: true})
	if _, err := e.svc.PauseTaskAs(t.Context(), admin, task.ID); err != nil {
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
	if c := e.disp.take(); !slices.Equal(c, []string{"assign r1 only/1 p1 api"}) {
		t.Fatalf("after resume: %v", c)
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
