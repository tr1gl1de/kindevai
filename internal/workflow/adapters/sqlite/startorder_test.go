package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// orderEnv is a project with one runner of one slot and tasks with or without a card (KIN-251).
type orderEnv struct {
	d      *sql.DB
	repo   *sqlite.Repository
	svc    *app.Service
	q      *app.Queues
	disp   *claims
	clock  time.Time
	number int
}

// claims records the assignments in order.
type claims struct{ got []app.Assignment }

func (c *claims) Assign(_ context.Context, _ string, a app.Assignment) error {
	c.got = append(c.got, a)
	return nil
}
func (*claims) Cancel(context.Context, string, string, int64, string) error { return nil }

func newOrderEnv(t *testing.T) *orderEnv {
	t.Helper()
	d, _ := testDB(t)
	e := &orderEnv{d: d, repo: sqlite.New(d), disp: &claims{}, clock: t0}
	e.exec(t, "INSERT OR REPLACE INTO tracker_settings(project_id, provider, key, updated_at) VALUES ('p1', 'local', 'DEMO', 'x')")
	e.exec(t, "INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES ('c1', 'p1', 'To do', 0, 'todo', 'x')")
	e.svc = service(d, func() time.Time { e.clock = e.clock.Add(time.Millisecond); return e.clock })
	e.svc.Runners = queuePool{cands: []app.Candidate{{ID: "r1", DiskHeavyAllowed: true, MaxParallel: 1}}}
	e.svc.Dispatcher, e.svc.Access = e.disp, allVisible{}
	e.q = &app.Queues{Service: e.svc, Repo: e.repo, Runners: queueDirectory{
		{ID: "r1", Availability: app.RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1}}}
	return e
}

func (e *orderEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.d.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// ready makes a READY task titled title; priority "" makes it without a card.
func (e *orderEnv) ready(t *testing.T, title string, p trackerdomain.Priority) {
	t.Helper()
	ctx := t.Context()
	e.clock = e.clock.Add(time.Second)
	task, err := domain.NewTask("task-"+title, "p1", title, "", "u1", e.clock)
	if err != nil {
		t.Fatal(err)
	}
	if p != "" {
		e.number++
		task.LocalIssueID = "card-" + title
		e.exec(t, `INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, priority, created_at, updated_at)
			VALUES (?, 'p1', ?, 'c1', 'i', ?, ?, 'x', 'x')`, task.LocalIssueID, e.number, title, p)
	}
	if err := e.repo.CreateTask(ctx, &task); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SubmitPlan(ctx, task.ID, wideplan(1), "planner"); err != nil {
		t.Fatal(err)
	}
}

func (e *orderEnv) schedule(t *testing.T) {
	t.Helper()
	if err := e.svc.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// shown is the queue as the API gives it: the running tasks and the queued ones.
func (e *orderEnv) shown(t *testing.T) (running, queued []string) {
	t.Helper()
	s, err := e.q.Snapshot(t.Context(), auth.Principal{UserID: "u1", Owner: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range s.Running {
		running = append(running, it.TaskTitle)
	}
	for i, it := range s.Queue {
		if it.Position != i+1 {
			t.Fatalf("item %d has position %d", i, it.Position)
		}
		queued = append(queued, it.TaskTitle)
	}
	return running, queued
}

// drain ends the running step and runs a scheduler pass until nothing is left; it returns the tasks claimed in order.
func (e *orderEnv) drain(t *testing.T) []string {
	t.Helper()
	ctx := t.Context()
	var got []string
	for len(e.disp.got) > 0 {
		if len(e.disp.got) != 1 {
			t.Fatalf("one slot, %d steps claimed", len(e.disp.got))
		}
		a := e.disp.got[0]
		e.disp.got = nil
		if err := e.svc.StartStep(ctx, a.StepID, "r1", a.Fence); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CompleteStep(ctx, a.StepID, "r1", a.Fence); err != nil {
			t.Fatal(err)
		}
		e.schedule(t)
		for _, a := range e.disp.got {
			got = append(got, a.TaskID[len("task-"):])
		}
	}
	return got
}

// Acceptance criteria (KIN-251): work starts by card priority, then first in first out, running executions and READY
// tasks alike; the running step is not preempted; the queue shown is the order the scheduler then claims in.
func TestScheduleAndQueueFollowTheCardPriority(t *testing.T) {
	t.Parallel()
	e := newOrderEnv(t)
	e.ready(t, "running-low", trackerdomain.PriorityLow)
	e.schedule(t) // takes the only slot
	e.ready(t, "low", trackerdomain.PriorityLow)
	e.ready(t, "manual", "")
	e.ready(t, "high", trackerdomain.PriorityHigh)
	e.schedule(t) // their executions start and wait for the runner
	e.ready(t, "normal", trackerdomain.PriorityNormal)
	e.ready(t, "critical", trackerdomain.PriorityCritical) // READY: no execution yet

	want := []string{"critical", "high", "manual", "normal", "low"}
	running, queued := e.shown(t)
	if !slices.Equal(running, []string{"running-low"}) || !slices.Equal(queued, want) {
		t.Fatalf("running %v, queued %v, want %v", running, queued, want)
	}
	e.schedule(t)
	if running, queued = e.shown(t); len(e.disp.got) != 1 || !slices.Equal(running, []string{"running-low"}) || !slices.Equal(queued, want) {
		t.Fatalf("a critical task must wait for the running step: claims %d, running %v, queued %v", len(e.disp.got), running, queued)
	}
	if got := e.drain(t); !slices.Equal(got, want) {
		t.Fatalf("claimed %v, want %v", got, want)
	}
}

// Changing a card's priority moves its work that is still queued, in the queue and in the scheduler.
func TestPriorityChangeMovesQueuedWork(t *testing.T) {
	t.Parallel()
	e := newOrderEnv(t)
	for i := range 4 {
		e.ready(t, fmt.Sprintf("n%d", i), trackerdomain.PriorityNormal)
	}
	e.schedule(t)
	if running, queued := e.shown(t); !slices.Equal(running, []string{"n0"}) || !slices.Equal(queued, []string{"n1", "n2", "n3"}) {
		t.Fatalf("running %v, queued %v", running, queued)
	}
	e.exec(t, "UPDATE tracker_issues SET priority = 'high' WHERE id = 'card-n3'")
	e.exec(t, "UPDATE tracker_issues SET priority = 'low' WHERE id IN ('card-n0', 'card-n1')")
	want := []string{"n3", "n2", "n1"}
	if running, queued := e.shown(t); !slices.Equal(running, []string{"n0"}) || !slices.Equal(queued, want) {
		t.Fatalf("running %v, queued %v, want %v", running, queued, want)
	}
	if got := e.drain(t); !slices.Equal(got, want) {
		t.Fatalf("claimed %v, want %v", got, want)
	}
}

// Regression: with equal priorities, without cards and in a YouTrack project (whatever its old cards say) work stays
// first in first out.
func TestEqualPrioritiesStayFirstInFirstOut(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		provider   string
		priorities []trackerdomain.Priority
	}{
		"no cards":         {"local", []trackerdomain.Priority{"", "", "", "", ""}},
		"all low":          {"local", []trackerdomain.Priority{"low", "low", "low", "low", "low"}},
		"normal or none":   {"local", []trackerdomain.Priority{"normal", "", "normal", "", "normal"}},
		"youtrack project": {"youtrack", []trackerdomain.Priority{"low", "normal", "", "critical", "high"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newOrderEnv(t)
			e.exec(t, "UPDATE tracker_settings SET provider = ?", c.provider)
			for i, p := range c.priorities {
				e.ready(t, fmt.Sprintf("t%d", i), p)
				if i == 2 {
					e.schedule(t) // t0 runs, t1 and t2 wait as executions, t3 and t4 stay READY
				}
			}
			want := []string{"t1", "t2", "t3", "t4"}
			if _, queued := e.shown(t); !slices.Equal(queued, want) {
				t.Fatalf("queued %v, want %v", queued, want)
			}
			if got := e.drain(t); !slices.Equal(got, want) {
				t.Fatalf("claimed %v, want %v", got, want)
			}
		})
	}
}

// Planning runs are read with their card's priority, the same for the scheduler and the queue.
func TestPlanningRunsCarryTheCardPriority(t *testing.T) {
	t.Parallel()
	e := newOrderEnv(t)
	e.ready(t, "card", trackerdomain.PriorityHigh)
	e.ready(t, "manual", "")
	for i, id := range []string{"task-card", "task-manual"} {
		run := domain.PlanningRun{ID: fmt.Sprintf("run%d", i), TaskID: id, State: domain.PlanningQueued,
			Kind: domain.PlanningKindPlan, CreatedAt: t0.Add(time.Duration(i) * time.Minute), UpdatedAt: t0}
		if err := e.repo.CreatePlanningRun(t.Context(), &run); err != nil {
			t.Fatal(err)
		}
	}
	want := []app.StartEntry{{ID: "run0", Priority: trackerdomain.PriorityHigh, Since: t0}, {ID: "run1", Since: t0.Add(time.Minute)}}
	got, err := e.repo.ActivePlanningRuns(t.Context())
	if err != nil || !slices.EqualFunc(got, want, func(a, b app.StartEntry) bool {
		return a.ID == b.ID && a.Priority == b.Priority && a.Since.Equal(b.Since)
	}) {
		t.Fatalf("runs %+v (%v), want %+v", got, err, want)
	}
	st, err := e.repo.QueueState(t.Context())
	if err != nil || len(st.Planning) != 2 || st.Planning[0].Priority != trackerdomain.PriorityHigh || st.Planning[1].Priority != "" {
		t.Fatalf("queue state %+v (%v)", st.Planning, err)
	}
}

// KIN-538: a pin and a raise reach the queue read model (order and the Pinned flag per row), the scheduler's reads and
// the planning runs, so a pinned task is first everywhere it waits. Raise compares across the ready and the execution
// queues although the scheduler claims them in separate loops: that is intended, the read model replays the same.
func TestPinAndRaiseOrderTheQueueAndPlanningRuns(t *testing.T) {
	t.Parallel()
	e := newOrderEnv(t)
	for _, n := range []string{"a", "b", "c"} {
		e.ready(t, n, "")
	}
	ctx := t.Context()
	if _, err := e.repo.SetTaskPin(ctx, "task-c", true, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := e.repo.SetTaskRaise(ctx, "task-b", t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	s, err := e.q.Snapshot(ctx, auth.Principal{UserID: "u1", Owner: true})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, it := range s.Queue {
		order = append(order, it.TaskTitle)
		if it.Pinned != (it.TaskTitle == "c") {
			t.Fatalf("row %s pinned=%v", it.TaskTitle, it.Pinned)
		}
	}
	if !slices.Equal(order, []string{"c", "b", "a"}) {
		t.Fatalf("queue order %v", order)
	}
	for i, id := range []string{"task-a", "task-c"} {
		run := domain.PlanningRun{ID: fmt.Sprintf("run%d", i), TaskID: id, State: domain.PlanningQueued,
			Kind: domain.PlanningKindPlan, CreatedAt: t0.Add(time.Duration(i) * time.Minute), UpdatedAt: t0}
		if err := e.repo.CreatePlanningRun(ctx, &run); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := e.repo.ActivePlanningRuns(ctx)
	if err != nil || len(runs) != 2 || !runs[0].Pinned.IsZero() || runs[1].Pinned.IsZero() {
		t.Fatalf("planning runs %+v (%v)", runs, err)
	}
	st, err := e.repo.QueueState(ctx)
	if err != nil || len(st.Planning) != 2 || st.Planning[0].Task.Pinned || !st.Planning[1].Task.Pinned {
		t.Fatalf("queue state planning %+v (%v)", st.Planning, err)
	}
}
