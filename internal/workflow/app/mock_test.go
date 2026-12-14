package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeAccess map[string]map[string]string // user → project → role

func (f fakeAccess) Visible(_ context.Context, p auth.Principal) (map[string]string, error) {
	return f[p.UserID], nil
}

var (
	owner  = auth.Principal{UserID: "owner", Owner: true}
	admin  = auth.Principal{UserID: "admin"}
	member = auth.Principal{UserID: "member"}
	other  = auth.Principal{UserID: "other"}
)

func accessEnv() schedEnv {
	e := newSchedEnv()
	e.svc.Projects = fakeProjects{"p1": {"acme/app"}, "p2": {}}
	e.svc.Access = fakeAccess{
		"owner":  {"p1": RoleOwner, "p2": RoleOwner},
		"admin":  {"p1": RoleProjectAdmin},
		"member": {"p1": "member"},
	}
	return e
}

// task → mock plan → L1 READY → the scheduler starts it.
func TestRunMockPlansAndTheSchedulerStartsIt(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	task, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Try the pipeline"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.RunMock(ctx, admin, task.ID, "flaky")
	if err != nil || got.State != domain.TaskReady || got.PlanRevision != 1 {
		t.Fatalf("RunMock = %+v, %v", got, err)
	}
	rev, _ := e.repo.Revision(ctx, task.ID, 1)
	if s := rev.Plan().Steps; len(s) != 1 || s[0].Key != MockStepKey("flaky") || s[0].Repository != "acme/app" || rev.CreatedBy() != MockPlanner {
		t.Fatalf("mock plan %+v by %s", s, rev.CreatedBy())
	}
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	e.schedule(t)
	if c := e.disp.take(); len(c) != 1 || c[0] != "assign r1 flaky-step/1 p1 acme/app" {
		t.Fatalf("commands %v", c)
	}
	d, err := e.svc.TaskDetail(ctx, member, task.ID)
	if err != nil || d.Task.State != domain.TaskRunning || d.Execution == nil || d.Revision == nil || d.CanManage {
		t.Fatalf("detail %+v, %v", d, err)
	}
}

func TestTaskAPIAccess(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	task, err := e.svc.CreateTaskAs(ctx, owner, ManualTask{ProjectID: "p1", Title: "T"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateTaskAs(ctx, member, ManualTask{ProjectID: "p1", Title: "T"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member create: %v", err)
	}
	if _, err := e.svc.CreateTaskAs(ctx, other, ManualTask{ProjectID: "p1", Title: "T"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider create: %v", err)
	}
	if _, err := e.svc.TaskDetail(ctx, other, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider detail: %v", err)
	}
	if _, err := e.svc.RunMock(ctx, member, task.ID, "success"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member run: %v", err)
	}
	var ve *domain.ValidationError
	if _, err := e.svc.RunMock(ctx, owner, task.ID, "rm -rf"); !errors.As(err, &ve) || ve.Code != "scenario_unknown" {
		t.Fatalf("bad scenario: %v", err)
	}
	t2, _ := e.svc.CreateTaskAs(ctx, owner, ManualTask{ProjectID: "p2", Title: "No repos"})
	if _, err := e.svc.RunMock(ctx, owner, t2.ID, "success"); !errors.As(err, &ve) || ve.Code != "repository_required" {
		t.Fatalf("no repository: %v", err)
	}
	if l, err := e.svc.ListTasks(ctx, member, TaskQuery{}); err != nil || len(l.Tasks) != 1 {
		t.Fatalf("member list %d, %v", len(l.Tasks), err)
	}
	if l, _ := e.svc.ListTasks(ctx, owner, TaskQuery{ProjectID: "p2"}); len(l.Tasks) != 1 || l.Tasks[0].Task.ID != t2.ID {
		t.Fatalf("owner list p2 %+v", l)
	}
	if l, _ := e.svc.ListTasks(ctx, other, TaskQuery{}); len(l.Tasks) != 0 {
		t.Fatalf("outsider list %+v", l)
	}
	if _, err := e.svc.CancelTaskAs(ctx, member, task.ID, "x"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member cancel: %v", err)
	}
	if got, err := e.svc.CancelTaskAs(ctx, admin, task.ID, "not needed"); err != nil || got.State != domain.TaskCancelled {
		t.Fatalf("admin cancel %+v, %v", got, err)
	}
}

// AC (KIN-184): in demo mode "Plan with AI" plans with the demo planner's happy path: the task is READY at once with a
// plan named after the task and no mock jargon or raw scenario value; outside demo mode StartPlanning is unchanged.
func TestDemoPlannerAnswersPlanWithAI(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	task, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Show a receipt link after payment"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartPlanning(ctx, admin, task.ID); !errors.Is(err, ErrPlannerUnavailable) {
		t.Fatalf("StartPlanning outside demo mode = %v, want ErrPlannerUnavailable (no planner wired)", err)
	}
	e.svc.DemoPlanner = true
	got, err := e.svc.StartPlanning(ctx, admin, task.ID)
	if err != nil || got.State != domain.TaskReady || got.PlanRevision != 1 {
		t.Fatalf("StartPlanning in demo mode = %+v, %v", got, err)
	}
	rev, _ := e.repo.Revision(ctx, task.ID, 1)
	p := rev.Plan()
	if rev.CreatedBy() != MockPlanner || p.Summary != task.Title || len(p.Steps) != 1 || p.Steps[0].Title != task.Title ||
		p.Steps[0].Key != "implement" || MockScenarioOf(p.Steps[0].Key) != "success" {
		t.Fatalf("demo plan %+v by %s", p, rev.CreatedBy())
	}
	for _, sc := range MockScenarios {
		if k := MockStepKey(sc); k == "" || k == sc || MockScenarioOf(k) != sc {
			t.Errorf("scenario %s: step key %q does not round-trip", sc, k)
		}
	}
}

// AC (KIN-184, review): in demo mode "Plan with AI" also re-plans a FAILED task (as the AI planner would), so a
// presenter never meets an error on the main button.
func TestDemoPlannerReplansAFailedTask(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	task, step, fence := mockRunning(t, e, "fail")
	for range 2 {
		if err := e.svc.StartStepAt(ctx, step, "r1", fence, t0, "mock"); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.FailStepAt(ctx, step, "r1", fence, "exit 1", t0.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		e.schedule(t)
		_, ex := e.state(t, task.ID)
		fence = ex.Steps[0].Fence
	}
	if got, _ := e.repo.Task(ctx, task.ID); got.State != domain.TaskFailed {
		t.Fatalf("task %s, want FAILED", got.State)
	}
	e.svc.DemoPlanner = true
	got, err := e.svc.StartPlanning(ctx, admin, task.ID)
	if err != nil || got.State != domain.TaskReady || got.PlanRevision != 2 {
		t.Fatalf("demo re-plan of a failed task = %+v, %v", got, err)
	}
}

// Starter: the role "starter" is a member of a project that lets its members start agents.
func (f fakeAccess) Starter(_ context.Context, projectID, userID string) (Starter, error) {
	role := f[userID][projectID]
	manager := role == RoleOwner || role == RoleProjectAdmin
	return Starter{Login: userID, Manager: manager, MayStart: manager || role == "starter", MayBePlanned: manager || role == "starter"}, nil
}
