package app

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// memRepo is an in-memory Repository with the same optimistic-concurrency contract as the SQLite one.
type memRepo struct {
	paused    map[string]bool // paused tasks (KIN-533)
	released  map[string]bool // tasks that let go of their YouTrack issue
	mu        sync.Mutex
	tasks     map[string]domain.Task
	revisions map[string]domain.PlanRevision // taskID/number
	execs     map[string]domain.Execution
	failures  map[string]int // RecentFailures' answer
	since     time.Time      // RecentFailures' last argument
	// priorities are the cards' priorities by task id (ExecutionQueue, ReadyQueue).
	priorities map[string]trackerdomain.Priority
	order      map[string]memOrder // KIN-538
}

func newMemRepo() *memRepo {
	return &memRepo{tasks: map[string]domain.Task{}, revisions: map[string]domain.PlanRevision{},
		execs: map[string]domain.Execution{}, priorities: map[string]trackerdomain.Priority{}}
}

func (r *memRepo) setPriority(taskID string, p trackerdomain.Priority) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.priorities[taskID] = p
}

func (r *memRepo) ExecutionQueue(ctx context.Context) ([]StartEntry, error) {
	ids, err := r.RunningExecutions(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []StartEntry
	for _, id := range ids {
		e := r.execs[id]
		out = append(out, r.ordered(e.TaskID, StartEntry{ID: id, Priority: r.priorities[e.TaskID], Since: e.CreatedAt}))
	}
	return out, err
}

func (r *memRepo) ReadyQueue(ctx context.Context) ([]StartEntry, error) {
	ids, err := r.TasksInState(ctx, domain.TaskReady)
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []StartEntry
	for _, id := range ids {
		out = append(out, r.ordered(id, StartEntry{ID: id, Priority: r.priorities[id], Since: r.tasks[id].CreatedAt}))
	}
	return out, err
}

func (r *memRepo) SetTaskPaused(_ context.Context, id string, paused bool, _ string, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.paused == nil {
		r.paused = map[string]bool{}
	}
	if r.paused[id] == paused {
		return false, nil
	}
	r.paused[id] = paused
	return true, nil
}

func (r *memRepo) TaskPaused(_ context.Context, id string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.paused[id], nil
}

func (r *memRepo) PausedTasks(_ context.Context) (map[string]bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]bool{}
	for id, p := range r.paused {
		if p {
			out[id] = true
		}
	}
	return out, nil
}

func revKey(taskID string, n int) string { return fmt.Sprintf("%s/%d", taskID, n) }

func (r *memRepo) CreateTask(_ context.Context, t *domain.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.tasks {
		if t.YouTrackIssue != "" && o.ProjectID == t.ProjectID && o.YouTrackIssue == t.YouTrackIssue && !r.released[o.ID] ||
			t.LocalIssueID != "" && o.LocalIssueID == t.LocalIssueID {
			return ErrDuplicateIssue
		}
	}
	t.Version = 1
	r.tasks[t.ID] = *t
	return nil
}

func (r *memRepo) TaskByIssue(_ context.Context, projectID, issue string) (domain.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.tasks {
		if t.ProjectID == projectID && t.YouTrackIssue == issue && !r.released[t.ID] {
			return t, nil
		}
	}
	return domain.Task{}, domain.ErrNotFound
}

func (r *memRepo) TaskDescription(_ context.Context, id string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return "", domain.ErrNotFound
	}
	return t.Description, nil
}

func (r *memRepo) TaskByLocalIssue(_ context.Context, issueID string) (domain.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.tasks {
		if t.LocalIssueID == issueID {
			return t, nil
		}
	}
	return domain.Task{}, domain.ErrNotFound
}

func (r *memRepo) ReleaseIssue(_ context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.released == nil {
		r.released = map[string]bool{}
	}
	r.released[taskID] = true
	return nil
}

func (r *memRepo) UnlinkLocalIssue(_ context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[taskID]
	if !ok {
		return domain.ErrNotFound
	}
	t.LocalIssueID, t.LocalIssueKey = "", ""
	r.tasks[taskID] = t
	return nil
}

func (r *memRepo) Task(_ context.Context, id string) (domain.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return t, domain.ErrNotFound
	}
	return t, nil
}

func (r *memRepo) SaveTask(_ context.Context, t *domain.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.tasks[t.ID]
	if !ok || old.Version != t.Version {
		return domain.ErrConflict
	}
	t.Version++
	r.tasks[t.ID] = *t
	return nil
}

func (r *memRepo) CreateRevision(_ context.Context, rev domain.PlanRevision) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := revKey(rev.TaskID(), rev.Number())
	if _, ok := r.revisions[k]; ok {
		return domain.ErrConflict
	}
	r.revisions[k] = rev
	return nil
}

func (r *memRepo) Revision(_ context.Context, taskID string, n int) (domain.PlanRevision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rev, ok := r.revisions[revKey(taskID, n)]
	if !ok {
		return rev, domain.ErrNotFound
	}
	return rev, nil
}

func (r *memRepo) CreateExecution(_ context.Context, e *domain.Execution) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.execs {
		if o.TaskID == e.TaskID && o.State == domain.ExecutionRunning {
			return domain.ErrConflict
		}
	}
	e.Version = 1
	r.execs[e.ID] = e.Clone()
	return nil
}

func (r *memRepo) Execution(_ context.Context, id string) (domain.Execution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.execs[id]
	if !ok {
		return e, domain.ErrNotFound
	}
	return e.Clone(), nil
}

func (r *memRepo) ExecutionByStep(_ context.Context, stepID string) (domain.Execution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.execs {
		if e.Step(stepID) != nil {
			return e.Clone(), nil
		}
	}
	return domain.Execution{}, domain.ErrNotFound
}

func (r *memRepo) RunningExecution(_ context.Context, taskID string) (domain.Execution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.execs {
		if e.TaskID == taskID && e.State == domain.ExecutionRunning {
			return e.Clone(), nil
		}
	}
	return domain.Execution{}, domain.ErrNotFound
}

func (r *memRepo) SaveExecution(_ context.Context, e *domain.Execution) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, ok := r.execs[e.ID]
	if !ok || old.Version != e.Version {
		return domain.ErrConflict
	}
	e.Version++
	r.execs[e.ID] = e.Clone()
	return nil
}

func (r *memRepo) ExpiredLeaseExecutions(_ context.Context, now time.Time) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, e := range r.execs {
		for _, s := range e.Steps {
			if e.State == domain.ExecutionRunning && s.LeaseExpiresAt != nil && !now.Before(*s.LeaseExpiresAt) {
				ids = append(ids, e.ID)
				break
			}
		}
	}
	return ids, nil
}

// memTx serializes use cases like the single SQLite writer does. It does not roll back: tests that need atomicity
// run against SQLite (adapters/sqlite).
// A nested call joins the outer transaction, like db.Transactor.
type memTx struct{ mu sync.Mutex }

type memTxKey struct{}

func (t *memTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if ctx.Value(memTxKey{}) != nil {
		return fn(ctx)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return fn(context.WithValue(ctx, memTxKey{}, true))
}

type fakeProjects map[string][]string

func (f fakeProjects) Repositories(_ context.Context, projectID string) ([]string, error) {
	r, ok := f[projectID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return r, nil
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (r *memRepo) RunningExecutions(_ context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, e := range r.execs {
		if e.State == domain.ExecutionRunning {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *memRepo) TasksInState(_ context.Context, s domain.TaskState) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, t := range r.tasks {
		if t.State == s {
			ids = append(ids, t.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *memRepo) ExecutionsHeldBy(_ context.Context, runnerID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, e := range r.execs {
		if e.State == domain.ExecutionRunning && slices.ContainsFunc(e.Steps, func(s domain.Step) bool { return s.RunnerID == runnerID }) {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *memRepo) ExecutionsPinnedTo(_ context.Context, runnerID string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, e := range r.execs {
		if e.State == domain.ExecutionRunning && slices.ContainsFunc(e.Steps, func(s domain.Step) bool { return s.PinnedRunner == runnerID }) {
			ids = append(ids, e.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (r *memRepo) RunnersWithWork(context.Context) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var ids []string
	for _, e := range r.execs {
		if e.State != domain.ExecutionRunning {
			continue
		}
		for _, s := range e.Steps {
			if s.Holding() {
				ids = append(ids, s.RunnerID)
			}
			if s.PinnedRunner != "" && s.State != domain.StepSucceeded && s.State != domain.StepFailed && s.State != domain.StepCancelled {
				ids = append(ids, s.PinnedRunner)
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func (r *memRepo) HeldSteps(context.Context) (map[string]int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]int{}
	for _, e := range r.execs {
		for i := range e.Steps {
			if e.State == domain.ExecutionRunning && e.Steps[i].Holding() {
				out[e.Steps[i].RunnerID]++
			}
		}
	}
	return out, nil
}

func (r *memRepo) RecentFailures(_ context.Context, since time.Time) (map[string]int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.since = since
	out := map[string]int{}
	for k, v := range r.failures {
		out[k] = v
	}
	return out, nil
}

func (f TaskFilter) matches(t domain.Task) bool {
	return (len(f.ProjectIDs) > 0 || len(f.TaskIDs) > 0 || len(f.LocalIssueIDs) > 0) &&
		(len(f.LocalIssueIDs) == 0 || slices.Contains(f.LocalIssueIDs, t.LocalIssueID)) &&
		(len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, t.ProjectID)) &&
		(len(f.States) == 0 || slices.Contains(f.States, t.State)) &&
		(len(f.TaskIDs) == 0 || slices.Contains(f.TaskIDs, t.ID))
}

func (r *memRepo) ListTasks(_ context.Context, f TaskFilter, limit int) ([]domain.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []domain.Task
	for _, t := range r.tasks {
		if f.matches(t) {
			out = append(out, t)
		}
	}
	at := func(t domain.Task) TaskCursor { return TaskCursor{CreatedAt: t.CreatedAt, ID: t.ID} }
	if f.Before != nil {
		out = slices.DeleteFunc(out, func(t domain.Task) bool { return newestFirst(*f.Before, at(t)) >= 0 })
	}
	slices.SortFunc(out, func(a, b domain.Task) int { return newestFirst(at(a), at(b)) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *memRepo) TaskStandings(_ context.Context, projectIDs []string, states []domain.TaskState) ([]TaskStanding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []TaskStanding
	for _, t := range r.tasks {
		if (TaskFilter{ProjectIDs: projectIDs, States: states}).matches(t) {
			out = append(out, TaskStanding{ID: t.ID, State: t.State, Reason: t.BlockReason, CreatedAt: t.CreatedAt})
		}
	}
	return out, nil
}

func (r *memRepo) TaskCounts(ctx context.Context, projectIDs []string, states []domain.TaskState) (map[domain.TaskState]int, error) {
	standings, err := r.TaskStandings(ctx, projectIDs, states)
	out := map[domain.TaskState]int{}
	for _, t := range standings {
		out[t.State]++
	}
	return out, err
}

// AgentTimes scans every attempt (the calculation the SQLite aggregate must equal).
func (r *memRepo) AgentTimes(_ context.Context, f TaskFilter, ids []string, now time.Time) (map[string]domain.AgentTime, domain.AgentTime, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]domain.AgentTime{}
	for _, id := range ids {
		out[id] = domain.AgentTime{Status: domain.WorkNone}
	}
	total := domain.AgentTime{Status: domain.WorkNone}
	for _, e := range r.execs {
		inTotal := f.matches(r.tasks[e.TaskID])
		t, listed := out[e.TaskID]
		for _, s := range e.Clone().Steps {
			for _, a := range s.Attempts {
				st, d := a.Work(now)
				if inTotal {
					total.Add(st, d)
				}
				if listed {
					t.Add(st, d)
				}
			}
		}
		if listed {
			out[e.TaskID] = t
		}
	}
	return out, total, nil
}

func (r *memRepo) ExecutionSpans(_ context.Context, taskIDs []string) (map[string]ExecutionSpan, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]ExecutionSpan{}
	running := map[string]bool{}
	for _, e := range r.execs {
		if !slices.Contains(taskIDs, e.TaskID) {
			continue
		}
		sp, ok := out[e.TaskID]
		if !ok || e.CreatedAt.Before(sp.Start) {
			sp.Start = e.CreatedAt
		}
		if e.FinishedAt == nil {
			running[e.TaskID] = true
		} else if sp.End == nil || e.FinishedAt.After(*sp.End) {
			f := *e.FinishedAt
			sp.End = &f
		}
		out[e.TaskID] = sp
	}
	for id := range running {
		sp := out[id]
		sp.End = nil
		out[id] = sp
	}
	return out, nil
}

func (r *memRepo) LatestExecution(_ context.Context, taskID string) (domain.Execution, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *domain.Execution
	for _, e := range r.execs {
		if e.TaskID == taskID && (best == nil || e.CreatedAt.After(best.CreatedAt) || e.CreatedAt.Equal(best.CreatedAt) && e.ID > best.ID) {
			c := e.Clone()
			best = &c
		}
	}
	if best == nil {
		return domain.Execution{}, domain.ErrNotFound
	}
	return *best, nil
}

// memPlanning is an in-memory PlanningRepository.
type memPlanning struct {
	mu   sync.Mutex
	runs map[string]domain.PlanningRun
	ord  []string // creation order
	// tasks resolves a run's project for PlanningRunsSince; nil: every run counts.
	tasks *memRepo
}

func newMemPlanning() *memPlanning { return &memPlanning{runs: map[string]domain.PlanningRun{}} }

func (m *memPlanning) CreatePlanningRun(_ context.Context, r *domain.PlanningRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.runs {
		if o.TaskID == r.TaskID && o.State.Active() {
			return domain.ErrConflict
		}
	}
	r.Version = 1
	m.runs[r.ID] = *r
	m.ord = append(m.ord, r.ID)
	return nil
}

func (m *memPlanning) PlanningRun(_ context.Context, id string) (domain.PlanningRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runs[id]
	if !ok {
		return r, domain.ErrNotFound
	}
	return r, nil
}

func (m *memPlanning) LatestPlanningRun(_ context.Context, taskID string) (domain.PlanningRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.ord) - 1; i >= 0; i-- {
		if r := m.runs[m.ord[i]]; r.TaskID == taskID {
			return r, nil
		}
	}
	return domain.PlanningRun{}, domain.ErrNotFound
}

func (m *memPlanning) LatestPlanRun(_ context.Context, taskID string) (domain.PlanningRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.ord) - 1; i >= 0; i-- {
		if r := m.runs[m.ord[i]]; r.TaskID == taskID && r.Kind != domain.PlanningKindDiscussion {
			return r, nil
		}
	}
	return domain.PlanningRun{}, domain.ErrNotFound
}

func (m *memPlanning) SavePlanningRun(_ context.Context, r *domain.PlanningRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.runs[r.ID]
	if !ok || old.Version != r.Version {
		return domain.ErrConflict
	}
	r.Version++
	m.runs[r.ID] = *r
	return nil
}

func (m *memPlanning) ActivePlanningRuns(context.Context) ([]StartEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []StartEntry
	for _, id := range m.ord {
		if r := m.runs[id]; r.State.Active() {
			e := StartEntry{ID: id, Since: r.CreatedAt}
			if m.tasks != nil {
				m.tasks.mu.Lock()
				e.Priority = m.tasks.priorities[r.TaskID]
				m.tasks.mu.Unlock()
			}
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *memPlanning) PlanningRunsHeldBy(_ context.Context, runnerID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, id := range m.ord {
		if r := m.runs[id]; r.State == domain.PlanningRunning && r.RunnerID == runnerID {
			out = append(out, id)
		}
	}
	return out, nil
}

func (m *memPlanning) PlanningRunsSince(ctx context.Context, projectID string, since time.Time) (int, error) {
	m.mu.Lock()
	runs := make([]domain.PlanningRun, 0, len(m.runs))
	for _, r := range m.runs {
		runs = append(runs, r)
	}
	m.mu.Unlock()
	n := 0
	for _, r := range runs {
		if r.CreatedAt.Before(since) {
			continue
		}
		if m.tasks != nil {
			t, err := m.tasks.Task(ctx, r.TaskID)
			if err != nil || t.ProjectID != projectID {
				continue
			}
		}
		n++
	}
	return n, nil
}

func (m *memPlanning) StartsSince(ctx context.Context, projectID, userID string, since time.Time) (time.Time, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var first time.Time
	n := 0
	for _, id := range m.ord {
		if r := m.runs[id]; r.CreatedBy == userID && r.Kind != domain.PlanningKindDiscussion && !r.CreatedAt.Before(since) {
			if n++; n == 1 {
				first = r.CreatedAt
			}
		}
	}
	return first, n, nil
}

func (m *memPlanning) LatestPlannedRun(_ context.Context, taskID string) (domain.PlanningRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.ord) - 1; i >= 0; i-- {
		if r := m.runs[m.ord[i]]; r.TaskID == taskID && r.Kind != domain.PlanningKindDiscussion && r.State == domain.PlanningSucceeded {
			return r, nil
		}
	}
	return domain.PlanningRun{}, domain.ErrNotFound
}

func (r *memRepo) TaskByRequestKey(_ context.Context, projectID, createdBy, key string) (domain.Task, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.tasks {
		if t.ProjectID == projectID && t.CreatedBy == createdBy && t.RequestKey == key && key != "" {
			return t, nil
		}
	}
	return domain.Task{}, domain.ErrNotFound
}

func (r *memRepo) ForgetRequestKey(_ context.Context, taskID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.tasks[taskID]
	t.RequestKey = ""
	r.tasks[taskID] = t
	return nil
}

// ordered applies the task's pin and raise to a queue entry (r.mu held).
func (r *memRepo) ordered(taskID string, e StartEntry) StartEntry {
	if o, ok := r.order[taskID]; ok {
		e.Pinned = o.pinned
		if !o.raised.IsZero() {
			e.Since = o.raised
		}
	}
	return e
}

type memOrder struct{ pinned, raised time.Time }

func (r *memRepo) SetTaskPin(_ context.Context, id string, pinned bool, at time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.order == nil {
		r.order = map[string]memOrder{}
	}
	o := r.order[id]
	if pinned != o.pinned.IsZero() {
		return false, nil
	}
	o.pinned = time.Time{}
	if pinned {
		o.pinned = at
	}
	r.order[id] = o
	return true, nil
}

func (r *memRepo) TaskPinned(_ context.Context, id string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.order[id].pinned.IsZero(), nil
}

func (r *memRepo) SetTaskRaise(_ context.Context, id string, since time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.order == nil {
		r.order = map[string]memOrder{}
	}
	o := r.order[id]
	o.raised = since
	r.order[id] = o
	return nil
}
