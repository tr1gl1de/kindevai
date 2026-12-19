package app

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"

	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// QueueState over the in-memory repository, in the order its RunningExecutions / TasksInState / ActivePlanningRuns
// return (what Schedule visits).
func (r *memRepo) QueueState(ctx context.Context) (QueueState, error) {
	var out QueueState
	ids, _ := r.RunningExecutions(ctx)
	for _, id := range ids {
		e, _ := r.Execution(ctx, id)
		t, _ := r.Task(ctx, e.TaskID)
		rev, _ := r.Revision(ctx, e.TaskID, e.PlanRevision)
		out.Executions = append(out.Executions, QueuedExecution{Execution: e, Task: t, Revision: rev, Priority: r.priorities[t.ID]})
	}
	ready, _ := r.TasksInState(ctx, domain.TaskReady)
	for _, id := range ready {
		t, _ := r.Task(ctx, id)
		rev, _ := r.Revision(ctx, id, t.PlanRevision)
		out.Ready = append(out.Ready, QueuedTask{Task: t, Revision: rev, Priority: r.priorities[t.ID]})
	}
	for _, st := range []domain.TaskState{domain.TaskAwaitingApproval, domain.TaskBlocked} {
		held, _ := r.TasksInState(ctx, st)
		for _, id := range held {
			t, _ := r.Task(ctx, id)
			if t.State == domain.TaskAwaitingApproval || t.BlockReason == domain.WaitCI || t.BlockReason == domain.WaitApproval {
				out.Held = append(out.Held, QueuedTask{Task: t, Priority: r.priorities[t.ID]})
			}
		}
	}
	return out, nil
}

func sortableIDs(e schedEnv) {
	var n atomic.Int64
	e.svc.NewID = func() string { return fmt.Sprintf("id%04d", n.Add(1)) }
}

type fakeSamples map[QueueKey][]time.Duration

type queueRepo struct {
	*memRepo
	samples  fakeSamples
	reads    int
	planning []QueuedPlanning
}

func (q *queueRepo) QueueState(ctx context.Context) (QueueState, error) {
	st, err := q.memRepo.QueueState(ctx)
	st.Planning = q.planning
	return st, err
}

func (q *queueRepo) WorkSamples(context.Context, int, time.Time) (map[QueueKey][]time.Duration, error) {
	q.reads++
	return q.samples, nil
}

type fakeDirectory []QueueRunner

func (d fakeDirectory) QueueRunners(context.Context) ([]QueueRunner, error) {
	return slices.Clone(d), nil
}

func newQueues(e schedEnv, runners ...QueueRunner) (*Queues, *queueRepo) {
	repo := &queueRepo{memRepo: e.repo, samples: fakeSamples{}}
	e.svc.Access = fakeAccess{"admin": {"p1": RoleProjectAdmin}, "member": {"p1": "member"}, "other": {"p2": "member"}}
	return &Queues{Service: e.svc, Repo: repo, Runners: fakeDirectory(runners)}, repo
}

func snapshot(t *testing.T, q *Queues) AgentQueues {
	t.Helper()
	s, err := q.Snapshot(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The queue order is the order Schedule claims in (acceptance criterion): with one runner of one slot, the
// projection's positions name the steps the scheduler then assigns one after another — running executions oldest
// first, then the READY task that has not started yet.
func TestQueueOrderMatchesTheSchedulersClaims(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	sortableIDs(e) // the in-memory repository lists by id: ids sort as they are made, like created_at
	for i := range 3 {
		e.task(t, distinct(onlyStep(), i))
	}
	e.schedule(t) // no runner: the three executions start and wait for one
	e.task(t, distinct(onlyStep(), 9))
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1})
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true, MaxParallel: 1})

	snap := snapshot(t, q)
	var want []string
	for i, it := range snap.Queue {
		if it.Position != i+1 {
			t.Fatalf("item %d position %d", i, it.Position)
		}
		want = append(want, it.TaskID+"/"+it.StepKey)
	}
	if len(want) != 4 || snap.Queue[0].Status != QueueNext || snap.Queue[0].RunnerID != "r1" {
		t.Fatalf("queue %+v", snap.Queue)
	}
	for _, it := range snap.Queue[1:] {
		if it.Status != QueueWaiting || it.Wait != WaitRunnersBusy || !slices.Equal(it.EligibleRunners, []string{"r1"}) {
			t.Fatalf("waiting item %+v", it)
		}
	}
	if snap.Queue[3].Kind != QueueItemTask {
		t.Fatalf("the READY task comes last: %+v", snap.Queue[3])
	}

	var got []string
	for range 4 {
		e.schedule(t)
		as := e.disp.assigned
		if len(as) != len(got)+1 {
			t.Fatalf("pass %d assigned %d", len(got), len(as))
		}
		a := as[len(as)-1]
		got = append(got, a.TaskID+"/"+a.StepKey)
		if err := e.svc.StartStep(t.Context(), a.StepID, "r1", a.Fence); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CompleteStep(t.Context(), a.StepID, "r1", a.Fence); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("scheduler claimed %v, projection said %v", got, want)
	}
}

// The projection changes nothing: the repository's state and the dispatched commands are the same before and after.
func TestSnapshotChangesNothing(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	e.task(t, onlyStep())
	e.schedule(t)
	e.task(t, onlyStep())
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true, MaxParallel: 1})
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1})
	before, _ := e.repo.QueueState(t.Context())
	snapshot(t, q)
	after, _ := e.repo.QueueState(t.Context())
	if !reflect.DeepEqual(before, after) || len(e.disp.assigned) != 0 {
		t.Fatalf("the snapshot changed the state or dispatched %v", e.disp.assigned)
	}
}

// Running work shows on its runner with the phase, start and elapsed time; the ETA is the median minus the elapsed
// time with 5 samples or more, and null with fewer.
func TestRunningWorkAndETA(t *testing.T) {
	t.Parallel()
	e, _ := newRoutedEnv()
	task := e.task(t, onlyStep())
	e.pool.set("p1", Candidate{ID: "r1", Tools: []string{"codex"}, DiskHeavyAllowed: true, MaxParallel: 1})
	e.schedule(t)
	_, ex := e.state(t, task.ID)
	st := ex.Steps[0]
	if err := e.svc.StartStep(t.Context(), st.ID, "r1", st.Fence); err != nil {
		t.Fatal(err)
	}
	e.clock.Add(2 * time.Minute)
	q, repo := newQueues(e, QueueRunner{ID: "r1", Name: "box", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1})
	key := QueueKey{Phase: domain.QueuePhaseImplement, Agent: "codex"}
	repo.samples[key] = []time.Duration{time.Minute, 5 * time.Minute, 5 * time.Minute, 9 * time.Minute}

	snap := snapshot(t, q)
	if len(snap.Running) != 1 {
		t.Fatalf("running %+v", snap.Running)
	}
	run := snap.Running[0]
	if run.Status != QueueRunning || run.RunnerID != "r1" || run.Phase != domain.QueuePhaseImplement ||
		run.Agent != "codex" || run.Elapsed != 2*time.Minute || run.StartedAt == nil || run.ETA != nil {
		t.Fatalf("running item %+v (4 samples: no ETA)", run)
	}
	if len(snap.Runners) != 1 || snap.Runners[0].Busy != 1 || len(snap.Runners[0].Running) != 1 {
		t.Fatalf("runners %+v", snap.Runners)
	}
	if len(snap.Agents) != 1 || snap.Agents[0].Agent != "codex" || len(snap.Agents[0].Running) != 1 {
		t.Fatalf("agents %+v", snap.Agents)
	}

	q.SampleTTL = time.Nanosecond // read the samples again
	repo.samples[key] = append(repo.samples[key], 5*time.Minute)
	e.clock.Add(time.Second)
	run = snapshot(t, q).Running[0]
	if run.ETA == nil || run.ETA.Median != 5*time.Minute || run.ETA.Samples != 5 ||
		run.ETA.FinishIn != 3*time.Minute-time.Second {
		t.Fatalf("ETA %+v", run.ETA)
	}
}

// A queued item behind busy runners starts after the work ahead of it: median × ⌈k / slots⌉.
func TestQueuedETAWaitsForTheWorkAhead(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	for i := range 3 {
		e.task(t, distinct(onlyStep(), i))
	}
	e.schedule(t)
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true, MaxParallel: 1})
	q, repo := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1})
	e.svc.Agents = nil
	repo.samples[QueueKey{Phase: domain.QueuePhaseImplement, Agent: "x"}] = nil
	snap := snapshot(t, q)
	for _, it := range snap.Queue {
		if it.ETA != nil || it.Agent != "" {
			t.Fatalf("unrouted work has no CLI and no ETA: %+v", it)
		}
	}

	e2, _ := newRoutedEnv()
	for i := range 3 {
		e2.task(t, distinct(onlyStep(), i))
	}
	e2.schedule(t)
	e2.pool.set("p1", Candidate{ID: "r1", Tools: []string{"codex"}, DiskHeavyAllowed: true, MaxParallel: 1})
	q2, repo2 := newQueues(e2, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1})
	m := 4 * time.Minute
	repo2.samples[QueueKey{Phase: domain.QueuePhaseImplement, Agent: "codex"}] = []time.Duration{m, m, m, m, m}
	snap = snapshot(t, q2)
	if len(snap.Queue) != 3 {
		t.Fatalf("queue %+v", snap.Queue)
	}
	wantStart := []time.Duration{0, m, 2 * m}
	for i, it := range snap.Queue {
		if it.ETA == nil || it.ETA.StartIn != wantStart[i] || it.ETA.FinishIn != wantStart[i]+m {
			t.Fatalf("item %d ETA %+v", i, it.ETA)
		}
	}
}

// Wait reasons: no compatible runner, offline or disabled runners, a pinned runner that is busy or gone, approval and
// CI holds, and maintenance mode.
func TestWaitReasons(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		runners []QueueRunner
		cands   []Candidate
		want    QueueWait
	}{
		{"no runner at all", nil, nil, WaitNoCompatibleRunner},
		{"online but lacks the capability", []QueueRunner{{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}}},
			[]Candidate{{ID: "r1", DiskHeavyAllowed: true}}, WaitNoCompatibleRunner},
		{"offline", []QueueRunner{{ID: "r1", Availability: RunnerOffline, ProjectIDs: []string{"p1"}}}, nil, WaitRunnerOffline},
		{"disabled", []QueueRunner{{ID: "r1", Availability: RunnerDisabled, ProjectIDs: []string{"p1"}}}, nil, WaitRunnerDisabled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv()
			e.task(t, onlyStep("docker")) // a known tool: unknown ones are ignored (KIN-405)
			e.schedule(t)
			e.pool.set("p1", c.cands...)
			q, _ := newQueues(e, c.runners...)
			snap := snapshot(t, q)
			if len(snap.Queue) != 1 || snap.Queue[0].Wait != c.want || snap.Queue[0].WaitDetail == "" {
				t.Fatalf("queue %+v, want %s", snap.Queue, c.want)
			}
		})
	}
}

func TestPinnedRunnerWaits(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pinned QueueRunner
		cands  []Candidate
		want   QueueWait
	}{
		"busy":     {QueueRunner{ID: "rp", Availability: RunnerOnline, ProjectIDs: []string{"p1"}, MaxParallel: 1}, []Candidate{{ID: "rp", DiskHeavyAllowed: true, MaxParallel: 1}, {ID: "r2", DiskHeavyAllowed: true}}, WaitPinnedRunnerBusy},
		"offline":  {QueueRunner{ID: "rp", Availability: RunnerOffline, ProjectIDs: []string{"p1"}}, []Candidate{{ID: "r2", DiskHeavyAllowed: true}}, WaitPinnedRunnerOffline},
		"disabled": {QueueRunner{ID: "rp", Availability: RunnerDisabled, ProjectIDs: []string{"p1"}}, []Candidate{{ID: "r2", DiskHeavyAllowed: true}}, WaitPinnedRunnerDisabled},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSchedEnv()
			task := e.task(t, onlyStep())
			e.schedule(t)
			// Pin the waiting step and make rp hold another step.
			ex, _ := e.repo.RunningExecution(t.Context(), task.ID)
			ex.Steps[0].PinnedRunner = "rp"
			if err := e.repo.SaveExecution(t.Context(), &ex); err != nil {
				t.Fatal(err)
			}
			e.pool.set("p1", c.cands...)
			q, _ := newQueues(e, c.pinned, QueueRunner{ID: "r2", Availability: RunnerOnline, ProjectIDs: []string{"p1"}})
			if name == "busy" { // rp holds a step of another execution
				q.Service.Repo = &heldRepo{memRepo: e.repo, held: map[string]int{"rp": 1}}
			}
			snap := snapshot(t, q)
			var it *QueueItem
			for i := range snap.Queue {
				if snap.Queue[i].TaskID == task.ID {
					it = &snap.Queue[i]
				}
			}
			if it == nil || it.Wait != c.want || it.PinnedRunner != "rp" {
				t.Fatalf("item %+v, want %s", it, c.want)
			}
			for _, r := range snap.Runners {
				if r.Runner.ID == "r2" && slices.ContainsFunc(r.Queued, func(x QueueItem) bool { return x.TaskID == task.ID }) {
					t.Fatal("a pinned step shows in another runner's queue")
				}
			}
		})
	}
}

type heldRepo struct {
	*memRepo
	held map[string]int
}

func (h *heldRepo) HeldSteps(context.Context) (map[string]int, error) { return h.held, nil }

func TestHeldTasksAndMaintenance(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	approval, err := e.svc.CreateTask(t.Context(), "p1", "Needs approval", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.svc.StartAnalysis(t.Context(), approval.ID)
	p := onlyStep()
	p.Risk = domain.RiskL2
	if _, err := e.svc.SubmitPlan(t.Context(), approval.ID, p, "planner"); err != nil {
		t.Fatal(err)
	}
	e.task(t, onlyStep())
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}})
	e.repo.setPriority(approval.ID, trackerdomain.PriorityHigh)
	snap := snapshot(t, q)
	var held, next *QueueItem
	for i := range snap.Queue {
		switch snap.Queue[i].Kind {
		case QueueItemHeld:
			held = &snap.Queue[i]
		case QueueItemTask:
			next = &snap.Queue[i]
		}
	}
	if held == nil || held.TaskID != approval.ID || held.Wait != WaitForApproval || held.Position != 0 ||
		held.Priority != trackerdomain.PriorityHigh {
		t.Fatalf("held %+v (queue %+v)", held, snap.Queue)
	}
	if next == nil || next.Status != QueueNext || next.Position != 1 {
		t.Fatalf("next %+v", next)
	}

	e.svc.Pause = pauseFunc(func() bool { return true })
	snap = snapshot(t, q)
	if !snap.Paused || snap.Queue[0].Status != QueueWaiting || snap.Queue[0].Wait != WaitPaused {
		t.Fatalf("paused %+v", snap.Queue[0])
	}
}

type pauseFunc func() bool

func (f pauseFunc) SchedulingPaused(context.Context) (bool, error) { return f(), nil }

// A member sees only their projects' work: the other project's items and its runner are left out, but its running
// work still counts in a shared runner's load.
func TestMembersSeeOnlyTheirProjects(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	e.svc.Projects = fakeProjects{"p1": {"api"}, "p2": {"api"}}
	mine := e.task(t, onlyStep())
	theirs, err := e.svc.CreateTask(t.Context(), "p2", "Secret", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.svc.StartAnalysis(t.Context(), theirs.ID)
	if _, err := e.svc.SubmitPlan(t.Context(), theirs.ID, onlyStep(), "planner"); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", Candidate{ID: "shared", DiskHeavyAllowed: true, MaxParallel: 2})
	e.pool.set("p2", Candidate{ID: "shared", DiskHeavyAllowed: true, MaxParallel: 2})
	e.schedule(t)
	q, _ := newQueues(e,
		QueueRunner{ID: "shared", Name: "host", Availability: RunnerOnline, ProjectIDs: []string{"p1", "p2"}, MaxParallel: 2},
		QueueRunner{ID: "only2", Availability: RunnerOnline, ProjectIDs: []string{"p2"}})
	snap, err := q.Snapshot(t.Context(), member)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range append(slices.Clone(snap.Running), snap.Queue...) {
		if it.ProjectID != "p1" {
			t.Fatalf("member sees %+v", it)
		}
	}
	if len(snap.Running) != 1 || snap.Running[0].TaskID != mine.ID {
		t.Fatalf("running %+v", snap.Running)
	}
	for _, r := range snap.Runners {
		if r.Runner.ID == "only2" {
			t.Fatal("member sees a runner of another project only")
		}
		if r.Runner.ID == "shared" && (r.Busy != 1 || len(r.Running) != 1 || r.Runner.Name != "") {
			t.Fatalf("shared runner %+v", r)
		}
	}
	all := snapshot(t, q)
	if len(all.Running) != 2 || len(all.Runners) != 2 || all.Runners[0].Busy != 2 {
		t.Fatalf("owner sees %+v", all)
	}
	if _, err := q.Snapshot(t.Context(), other); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotErrors(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	q, _ := newQueues(e)
	q.Service.Access = nil
	if _, err := q.Snapshot(t.Context(), owner); err == nil {
		t.Fatal("no access configured: no error")
	}
	q.Service.Access = fakeAccess{}
	q.Runners = failingDirectory{}
	if _, err := q.Snapshot(t.Context(), owner); err == nil {
		t.Fatal("directory error swallowed")
	}
}

type failingDirectory struct{}

func (failingDirectory) QueueRunners(context.Context) ([]QueueRunner, error) {
	return nil, errors.New("boom")
}

// A member's positions count only the work they see: the other project's queued step ahead leaves no gap.
func TestMemberPositionsHaveNoGaps(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	sortableIDs(e)
	e.svc.Projects = fakeProjects{"p1": {"api"}, "p2": {"api"}}
	theirs, err := e.svc.CreateTask(t.Context(), "p2", "Secret", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.svc.StartAnalysis(t.Context(), theirs.ID)
	if _, err := e.svc.SubmitPlan(t.Context(), theirs.ID, onlyStep(), "planner"); err != nil {
		t.Fatal(err)
	}
	e.task(t, distinct(onlyStep(), 9))
	q, _ := newQueues(e)
	all := snapshot(t, q)
	mine, err := q.Snapshot(t.Context(), member)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Queue) != 2 || all.Queue[1].Position != 2 || len(mine.Queue) != 1 || mine.Queue[0].Position != 1 {
		t.Fatalf("owner %+v, member %+v", all.Queue, mine.Queue)
	}
}

// A plan chat turn resumes the planner's session: it goes to the runner and CLI holding it (routeDiscussion), not
// to the least loaded runner; a turn past its answer timeout is not queued (the scheduler fails it).
func TestDiscussionTurnPrefersItsSessionRunner(t *testing.T) {
	t.Parallel()
	e, r := newRoutedEnv()
	r.set(func(r *fakeRouter) { r.chains[RolePlanner] = []domain.AgentChoice{{Agent: "codex"}, {Agent: "claude"}} })
	task, err := e.svc.CreateTask(t.Context(), "p1", "Chat", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.svc.StartAnalysis(t.Context(), task.ID)
	p := onlyStep()
	p.Risk = domain.RiskL2 // the plan awaits approval: it may still be discussed
	if _, err := e.svc.SubmitPlan(t.Context(), task.ID, p, "planner"); err != nil {
		t.Fatal(err)
	}
	task, _ = e.repo.Task(t.Context(), task.ID)
	run := domain.PlanningRun{ID: "turn1", TaskID: task.ID, Kind: domain.PlanningKindDiscussion,
		State: domain.PlanningQueued, Session: "sess", SessionRunner: "rb", SessionAgent: "claude", CreatedAt: t0}
	e.pool.set("p1", Candidate{ID: "ra", Tools: []string{"codex", "claude"}, DiskHeavyAllowed: true},
		Candidate{ID: "rb", Tools: []string{"claude"}, DiskHeavyAllowed: true})
	q, repo := newQueues(e)
	repo.planning = []QueuedPlanning{{Run: run, Task: task}}
	snap := snapshot(t, q)
	if len(snap.Queue) == 0 || snap.Queue[0].ID != "turn1" || snap.Queue[0].Status != QueueNext ||
		snap.Queue[0].RunnerID != "rb" || snap.Queue[0].Agent != "claude" {
		t.Fatalf("queue %+v", snap.Queue)
	}
	e.svc.Discussion = limitsOnly{lim: domain.DiscussionLimits{AnswerTimeout: time.Minute}}
	e.clock.Add(2 * time.Minute)
	if snap := snapshot(t, q); slices.ContainsFunc(snap.Queue, func(it QueueItem) bool { return it.ID == "turn1" }) {
		t.Fatal("a turn past its answer timeout is queued")
	}
}

type limitsOnly struct {
	DiscussionRepository
	lim domain.DiscussionLimits
}

func (l limitsOnly) DiscussionLimits(context.Context) (domain.DiscussionLimits, error) {
	return l.lim, nil
}

// KIN-544: a task a person paused (KIN-533) is marked in the read model, so the queue page offers Resume and not Pause.
func TestQueueMarksPausedTasks(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	e.task(t, onlyStep())
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}})
	if snap := snapshot(t, q); len(snap.Queue) != 1 || snap.Queue[0].Paused {
		t.Fatalf("before the pause %+v", snap.Queue)
	}
	taskID := snapshot(t, q).Queue[0].TaskID
	if _, err := e.repo.SetTaskPaused(t.Context(), taskID, true, "u1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if snap := snapshot(t, q); len(snap.Queue) != 1 || !snap.Queue[0].Paused {
		t.Fatalf("after the pause %+v", snap.Queue)
	}
}

// KIN-544: each row says whether the caller may stop (pause, resume) and work with (interrupt) its task, as the task's
// detail does: the managers may both; the creator may stop it always and work while they may start agents.
func TestQueueRowsCarryWhatTheCallerMay(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	e.task(t, onlyStep()) // created by u1
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	q, _ := newQueues(e, QueueRunner{ID: "r1", Availability: RunnerOnline, ProjectIDs: []string{"p1"}})
	e.svc.Access = fakeAccess{"admin": {"p1": RoleProjectAdmin}, "member": {"p1": "member"}, "u1": {"p1": "member"}, "starter": {"p1": "starter"}}
	cases := map[string]struct {
		p          auth.Principal
		stop, work bool
	}{
		"admin":   {admin, true, true},
		"creator": {auth.Principal{UserID: "u1"}, true, false}, // may not start agents: stops, does not work
		"member":  {member, false, false},
	}
	for name, c := range cases {
		snap, err := q.Snapshot(t.Context(), c.p)
		if err != nil || len(snap.Queue) != 1 {
			t.Fatalf("%s: %v %+v", name, err, snap.Queue)
		}
		if it := snap.Queue[0]; it.CanStop != c.stop || it.CanWork != c.work {
			t.Errorf("%s: canStop %v canWork %v, want %v %v", name, it.CanStop, it.CanWork, c.stop, c.work)
		}
	}
}
