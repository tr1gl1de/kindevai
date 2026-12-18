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
	if _, err := svc.ReviseRunningPlan(ctx, task.ID, next, "planner"); err != nil {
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
