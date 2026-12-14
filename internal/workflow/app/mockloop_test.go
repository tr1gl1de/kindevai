package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// mockLoopEnv is a mock-planned task in a project with a test command and one runner.
func mockLoopEnv(t *testing.T, loop bool, scenario string) (schedEnv, domain.Task) {
	t.Helper()
	e := accessEnv()
	e.svc.MockReviewLoop = loop
	e.svc.TestCommands = fakeTestCommands{"p1/acme/app": "make test"}
	task, err := e.svc.CreateTaskAs(t.Context(), owner, ManualTask{ProjectID: "p1", Title: "Live demo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RunMock(t.Context(), owner, task.ID, scenario); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	return e, task
}

func (e schedEnv) scheduleTask(t *testing.T, taskID string) []Assignment {
	t.Helper()
	if err := e.svc.ScheduleTask(t.Context(), taskID); err != nil {
		t.Fatal(err)
	}
	return e.disp.takeAssigned()
}

// AC (KIN-169): in demo mode a mock plan runs the review loop with the mock agent — implement (with the repository's
// test command), an independent review of the work, then the publish of the reviewed head.
func TestMockReviewLoopPlaysImplementReviewPublish(t *testing.T) {
	t.Parallel()
	e, task := mockLoopEnv(t, true, "success")
	got := e.scheduleTask(t, task.ID)
	if len(got) != 1 || got[0].Role != domain.StepRoleImplementer || got[0].Agent != "" || got[0].TestCommand != "make test" {
		t.Fatalf("implementer assignment %+v", got)
	}
	ch := domain.WorkChanges{BaseSHA: "b0", HeadSHA: "h1", Files: []string{"mock/README.md"}, Total: 1}
	runAssigned(t, e, task.ID, MockStepKey("success"), "r1", `{"summary":"done","docs":[],"openQuestions":[]}`,
		&domain.TestRun{Command: "make test", Output: "ok"}, ch)
	got = e.scheduleTask(t, task.ID)
	if len(got) != 1 || got[0].Role != domain.StepRoleReviewer || got[0].DiffHead != "h1" {
		t.Fatalf("review assignment %+v", got)
	}
	runAssigned(t, e, task.ID, MockStepKey("success"), "r1", `{"verdict":"approve","summary":"good","findings":[]}`, nil, ch)
	got = e.scheduleTask(t, task.ID)
	if len(got) != 1 || got[0].Role != domain.StepRolePublisher || got[0].DiffHead != "h1" {
		t.Fatalf("publish assignment %+v", got)
	}
}

// AC (KIN-169): outside demo mode a mock plan stays a single mock attempt, no review and no publish.
func TestMockPlansSkipTheReviewLoopByDefault(t *testing.T) {
	t.Parallel()
	e, task := mockLoopEnv(t, false, "success")
	got := e.scheduleTask(t, task.ID)
	if len(got) != 1 || got[0].TestCommand != "" {
		t.Fatalf("assignment %+v", got)
	}
	runAssigned(t, e, task.ID, MockStepKey("success"), "r1", "", nil, domain.WorkChanges{})
	if got := e.scheduleTask(t, task.ID); len(got) != 0 {
		t.Fatalf("a mock plan got another phase: %+v", got)
	}
	if _, ex := e.state(t, task.ID); ex.Steps[0].Review || ex.Steps[0].Phase != domain.PhaseImplement {
		t.Fatalf("mock step review %v phase %s, want no review loop", ex.Steps[0].Review, ex.Steps[0].Phase)
	}
}

// AC (KIN-169): ScheduleTask schedules that task only; other READY tasks wait for the scheduler.
func TestScheduleTaskLeavesOtherTasksAlone(t *testing.T) {
	t.Parallel()
	e, task := mockLoopEnv(t, true, "success")
	other, err := e.svc.CreateTaskAs(t.Context(), owner, ManualTask{ProjectID: "p1", Title: "Seeded"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RunMock(t.Context(), owner, other.ID, "success"); err != nil {
		t.Fatal(err)
	}
	if got := e.scheduleTask(t, task.ID); len(got) != 1 || got[0].TaskID != task.ID {
		t.Fatalf("assignments %+v", got)
	}
	if cur, err := e.repo.Task(t.Context(), other.ID); err != nil || cur.State != domain.TaskReady {
		t.Fatalf("other task %s, %v; want READY", cur.State, err)
	}
	if err := e.svc.ScheduleTask(t.Context(), "nope"); err == nil {
		t.Fatal("ScheduleTask of an unknown task succeeded")
	}
}
