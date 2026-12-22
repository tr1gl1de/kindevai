package sqlite_test

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-534: a revision applied to a running execution survives a save and load: its new steps, the dropped pending
// step, the revision number and hash.
func TestRevisedExecutionIsStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	repo := sqlite.New(d)
	task, _ := running(t, svc)
	next := plan()
	next.Steps = []domain.PlanStep{next.Steps[0], next.Steps[2],
		{Key: "docs", Title: "Docs", Repository: "api", Scope: []string{"internal/"}, DependsOn: []string{"backend"}}}
	if _, err := svc.ReviseRunningPlan(ctx, task.ID, next, "planner", "m1", 0); err != nil {
		t.Fatal(err)
	}
	e, err := repo.RunningExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if e.PlanRevision != 2 || len(e.Steps) != 4 || e.StepByKey("frontend").State != domain.StepCancelled ||
		e.StepByKey("docs").State != domain.StepPending || e.StepByKey("docs").Title != "Docs" {
		t.Fatalf("execution %+v", e)
	}
	if tk, _ := repo.Task(ctx, task.ID); tk.PlanRevision != 2 || tk.State != domain.TaskRunning {
		t.Fatalf("task %s revision %d", tk.State, tk.PlanRevision)
	}
}

// KIN-534: a step a revision created is claimable like any other (all its columns are stored).
func TestStepCreatedByARevisionCanBeClaimed(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	repo := sqlite.New(d)
	task, _ := running(t, svc)
	next := plan()
	next.Steps = append(next.Steps, domain.PlanStep{Key: "docs", Title: "Docs", Repository: "api", Scope: []string{"internal/"}})
	if _, err := svc.ReviseRunningPlan(ctx, task.ID, next, "planner", "m1", 0); err != nil {
		t.Fatal(err)
	}
	e, _ := repo.RunningExecution(ctx, task.ID)
	if _, err := svc.Claim(ctx, e.StepByKey("docs").ID, "r1"); err != nil {
		t.Fatal(err)
	}
}

// KIN-534: only a PENDING step takes a revision's title and repository in the database; a READY one (e.g. one an
// interrupt put back, KIN-532) keeps what it has.
func TestSaveExecutionLeavesAReadyStepAlone(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	repo := sqlite.New(d)
	task, _ := running(t, svc)
	next := plan()
	next.Steps = append(next.Steps, domain.PlanStep{Key: "docs", Title: "Docs", Repository: "api", Scope: []string{"internal/"}})
	if _, err := svc.ReviseRunningPlan(ctx, task.ID, next, "planner", "m1", 0); err != nil {
		t.Fatal(err)
	}
	e, _ := repo.RunningExecution(ctx, task.ID)
	ready := e.StepByKey("lint") // a root step: READY
	if ready.State != domain.StepReady {
		t.Fatalf("lint %s", ready.State)
	}
	ready.Title, ready.Repository, ready.DependsOn = "Other", "web", []string{"backend"}
	e.PlanRevision = 1 // differs from the stored 2: a revised save
	if err := repo.SaveExecution(ctx, &e); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.Execution(ctx, e.ID)
	if l := got.StepByKey("lint"); l.Title != "Lint" || l.Repository != "api" || len(l.DependsOn) != 0 {
		t.Fatalf("a READY step was rewritten: %+v", l)
	}
}
