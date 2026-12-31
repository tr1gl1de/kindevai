package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerdomain "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Agent queues (KIN-243, RFC KB KIN-A-34 §5): a read-only projection of the scheduler. Queues.Snapshot replays one
// Schedule pass — planning runs, then the steps of running executions and of the READY tasks that would start, each in
// the scheduler's start order (inStartOrder, KIN-251) — on in-memory copies of the aggregates with the scheduler's own routing (route, PickRoute, ClaimStep), so the queue
// order and the runner each step would get are the scheduler's. Nothing is saved and no runner command is queued.

// QueueRepository reads the scheduler's inputs in a fixed number of queries (no query per task or step).
type QueueRepository interface {
	// QueueState returns the active planning runs, the running executions and the READY tasks, each list in the
	// order Schedule visits it, plus the tasks held for an approval or CI.
	QueueState(ctx context.Context) (QueueState, error)
	// WorkSamples returns, per phase and CLI, the agent time of the last perKey succeeded attempts with a complete
	// work period that ended at or after since, newest first.
	WorkSamples(ctx context.Context, perKey int, since time.Time) (map[QueueKey][]time.Duration, error)
}

// QueueKey is a phase (domain.QueuePhase*) and an AI CLI: what an ETA sample is for.
type QueueKey struct {
	Phase string
	Agent string
}

// QueueState is what Schedule would look at now.
type QueueState struct {
	Planning   []QueuedPlanning  // PREPARING, QUEUED and RUNNING runs, oldest first (ActivePlanningRuns order)
	Executions []QueuedExecution // running executions, oldest first (ExecutionQueue order)
	Ready      []QueuedTask      // READY tasks, oldest first (ReadyQueue order)
	// Held are the tasks waiting for the Owner's plan approval (AWAITING_APPROVAL) or BLOCKED for an approval or CI
	// (without their plan revision).
	Held []QueuedTask
}

// QueuedPlanning is an active planning run with its task.
type QueuedPlanning struct {
	Run      domain.PlanningRun
	Task     domain.Task
	Priority trackerdomain.Priority // StartEntry.Priority
}

// QueuedExecution is a running execution with its task and plan revision.
type QueuedExecution struct {
	Execution domain.Execution
	Task      domain.Task
	Revision  domain.PlanRevision
	Priority  trackerdomain.Priority // StartEntry.Priority
}

// QueuedTask is a READY task with its current plan revision.
type QueuedTask struct {
	Task     domain.Task
	Revision domain.PlanRevision
	Priority trackerdomain.Priority // StartEntry.Priority
}

// RunnerAvailability is how a runner shows in the queues.
type RunnerAvailability string

const (
	RunnerOnline   RunnerAvailability = "online"
	RunnerOffline  RunnerAvailability = "offline" // approved, but no live session or its heartbeats stopped
	RunnerDisabled RunnerAvailability = "disabled"
	RunnerPending  RunnerAvailability = "pending"
	RunnerRevoked  RunnerAvailability = "revoked"
)

// QueueRunner is a runner as the queues show it.
type QueueRunner struct {
	ID           string
	Name         string
	Availability RunnerAvailability
	ProjectIDs   []string // the projects it is granted
	MaxParallel  int      // its effective parallel-step limit; 0 = none
	Tools        []string // the tools it reported (KIN-405; nil: none yet)
	OS           string   // its reported GOOS ("": not reported), so an install hint fits its system
	WSL          bool
}

// RunnerDirectory is the runners context's API as the queues need it: every runner with its availability.
type RunnerDirectory interface {
	QueueRunners(ctx context.Context) ([]QueueRunner, error)
}

// QueueWait says why a queued item does not start now.
type QueueWait string

const (
	WaitNone                 QueueWait = ""
	WaitNoCompatibleRunner   QueueWait = "no_compatible_runner"   // no online runner of the project has the step's capabilities (or CLI)
	WaitRunnersBusy          QueueWait = "runners_busy"           // every runner that could take it is at its parallel-step limit
	WaitRunnerOffline        QueueWait = "runner_offline"         // the project's runners are all offline
	WaitRunnerDisabled       QueueWait = "runner_disabled"        // the project's runners are disabled (none online)
	WaitPinnedRunnerBusy     QueueWait = "pinned_runner_busy"     // the runner holding its work branch is at its limit
	WaitPinnedRunnerOffline  QueueWait = "pinned_runner_offline"  // the runner holding its work branch is offline
	WaitPinnedRunnerDisabled QueueWait = "pinned_runner_disabled" // … or disabled / revoked
	WaitRunnerLost           QueueWait = "runner_lost"            // the outcome of its attempt is unknown until the runner reconciles
	WaitExecutionLimit       QueueWait = "execution_limit"        // its task runs as many steps as its plan allows
	WaitNoAgent              QueueWait = "no_agent"               // no AI CLI is enabled for its role
	WaitCLILimit             QueueWait = "cli_limit"              // the CLI's usage limit
	WaitNetwork              QueueWait = "network"                // a network retry is due later
	WaitForApproval          QueueWait = "approval"               // the Owner's approval (plan, scope or merge)
	WaitForCI                QueueWait = "ci"                     // CI of the task's pull request
	WaitForDecision          QueueWait = "decision"               // the owner's answer to the agent's question (KIN-480)
	WaitPlanningContext      QueueWait = "planning_context"       // the planner's issue context is being fetched
	WaitPaused               QueueWait = "paused"                 // maintenance mode: nothing starts
	WaitTaskOverlap          QueueWait = "task_overlap"           // a READY task touches what an earlier or running task touches (KIN-536)
	WaitMigrationLane        QueueWait = "migration_lane"         // another task adds migrations: one at a time
	WaitTaskSlots            QueueWait = "task_slots"             // every runner slot of the project is taken
)

// Queue item kinds and statuses.
const (
	QueueItemPlanning = "planning" // a planner run or a plan chat answer
	QueueItemStep     = "step"     // a step of a running execution
	QueueItemTask     = "task"     // a step of a READY task's execution that is not created yet
	QueueItemHeld     = "held"     // a task held for an approval or CI (not in the start order)

	QueueRunning = "running" // a runner works on it
	QueueNext    = "next"    // the next scheduler pass gives it to RunnerID
	QueueWaiting = "waiting" // see Wait
)

// MaxQueueItems bounds the queued and held items of one snapshot.
const MaxQueueItems = 500

// ETA is an estimate from the median agent time of the phase and CLI (never a promise).
type ETA struct {
	StartIn  time.Duration // until a runner takes it (0: running or next)
	FinishIn time.Duration // until it ends (0 when overdue)
	Median   time.Duration
	Samples  int
}

// QueueItem is one piece of agent work: running, or waiting to start.
type QueueItem struct {
	ID        string // step id, planning run id, "<task id>/<step key>" for a READY task, or the task id when held
	Kind      string
	TaskID    string
	TaskTitle string
	ProjectID string
	Issue     domain.IssueRef        // the task's card or YouTrack issue (zero: a manual task)
	Priority  trackerdomain.Priority // the card's; "" without a card (queued as normal)
	Pinned    bool                   // a person pinned the task to the head of the start order (KIN-538)
	Paused    bool                   // a person paused the task (KIN-533): it keeps its place and gets nothing
	// CanStop and CanWork (KIN-544) are what the caller may do with the task, as TaskDetail says: pause and resume it
	// (the managers, and its creator); interrupt it (whoever may work with it).
	CanStop   bool
	CanWork   bool
	StepKey   string
	StepTitle string
	Phase     string // domain.QueuePhase*
	Agent     string // the CLI it runs (running), would run (next) or the first CLI routing permits ("" unknown)
	Status    string
	// Position is the place in the start order, 1-based; 0 for running and held items.
	Position        int
	RunnerID        string // running: the holder; next: the runner the scheduler would pick
	PinnedRunner    string
	EligibleRunners []string // the runners that could take it now ignoring their load
	Wait            QueueWait
	WaitDetail      string
	Since           time.Time  // queued (or held) since
	StartedAt       *time.Time // running
	Elapsed         time.Duration
	ETA             *ETA // nil: fewer than domain.MinETASamples samples, or the wait has no bound

}

// RunnerQueue is one runner's work.
type RunnerQueue struct {
	Runner  QueueRunner
	Busy    int         // running items on it: every project's for the Owner, the visible ones for a member
	Running []QueueItem // visible to the caller
	Queued  []QueueItem // queued items it could take (eligible or pinned), in start order
}

// AgentQueue is one AI CLI's work.
type AgentQueue struct {
	Agent   string
	Running []QueueItem
	Queued  []QueueItem
}

// AgentQueues is GET /api/agent-queues.
type AgentQueues struct {
	GeneratedAt time.Time
	Paused      bool
	Runners     []RunnerQueue
	Agents      []AgentQueue
	Running     []QueueItem
	Queue       []QueueItem // queued items in start order, then held ones
	Truncated   bool
}

// Queues is the agent queues read model.
type Queues struct {
	Service *Service
	Repo    QueueRepository
	Runners RunnerDirectory
	// SampleTTL is how long ETA samples are reused (DefaultSampleTTL when zero): they change slowly.
	SampleTTL time.Duration

	mu        sync.Mutex
	samples   map[QueueKey][]time.Duration
	sampledAt time.Time
}

// DefaultSampleTTL caches the ETA samples.
const DefaultSampleTTL = time.Minute

// Snapshot returns the queues p may see: the Owner every project's, a member those of their projects. The scheduler
// is replayed over every project (other projects' work takes runner slots too), then filtered.
func (q *Queues) Snapshot(ctx context.Context, p auth.Principal) (AgentQueues, error) {
	s := q.Service
	visible, err := s.visible(ctx, p)
	if err != nil {
		return AgentQueues{}, err
	}
	sees := func(projectID string) bool {
		if p.Owner {
			return true
		}
		_, ok := visible[projectID]
		return ok
	}
	st, err := q.Repo.QueueState(ctx)
	if err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
	}
	runners, err := q.Runners.QueueRunners(ctx)
	if err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: runners: %w", err)
	}
	samples, err := q.workSamples(ctx)
	if err != nil {
		return AgentQueues{}, err
	}
	paused := false
	if s.Pause != nil {
		if paused, err = s.Pause.SchedulingPaused(ctx); err != nil {
			return AgentQueues{}, err
		}
	}
	r := &replay{s: s, now: s.now(), runners: runners, byID: map[string]QueueRunner{}, cands: map[string][]Candidate{},
		routes: map[string]map[[2]string]AgentRoute{}}
	for _, x := range runners {
		r.byID[x.ID] = x
	}
	if r.held, err = s.heldSlots(ctx); err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
	}
	if r.held == nil {
		r.held = map[string]int{}
	}
	if r.failures, err = s.Repo.RecentFailures(ctx, r.now.Add(-domain.FailureWindow)); err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
	}
	if err := r.run(ctx, st); err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
	}
	if paused {
		for i := range r.queued {
			if it := &r.queued[i]; it.Status == QueueNext {
				it.Status, it.RunnerID, it.Wait, it.WaitDetail = QueueWaiting, "", WaitPaused, "maintenance mode: no work starts"
			}
		}
	}
	pausedTasks, err := s.Repo.PausedTasks(ctx) // KIN-544: the queue page offers Resume for these
	if err != nil {
		return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
	}
	creators := map[string]string{}
	for _, x := range st.Planning {
		creators[x.Task.ID] = x.Task.CreatedBy
	}
	for _, x := range st.Executions {
		creators[x.Task.ID] = x.Task.CreatedBy
	}
	for _, x := range append(slices.Clone(st.Ready), st.Held...) {
		creators[x.Task.ID] = x.Task.CreatedBy
	}
	starters := map[string]bool{} // per project: whether the caller may start agents; asked once, not per row
	mayStart := func(projectID string) (bool, error) {
		if v, ok := starters[projectID]; ok {
			return v, nil
		}
		who, err := s.Access.Starter(ctx, projectID, p.UserID)
		starters[projectID] = who.MayStart
		return who.MayStart, err
	}
	for _, list := range [][]QueueItem{r.running, r.queued} {
		for i := range list {
			it := &list[i]
			it.Paused = pausedTasks[it.TaskID]
			role := visible[it.ProjectID]
			creator := creators[it.TaskID]
			it.CanStop = isManager(p, role) || (creator != "" && creator == p.UserID)
			// As workRefusal: the managers work; a member works on the task they created while they may start agents.
			it.CanWork = isManager(p, role)
			if !it.CanWork && creator != "" && creator == p.UserID {
				ok, err := mayStart(it.ProjectID)
				if err != nil {
					return AgentQueues{}, fmt.Errorf("agent queues: %w", err)
				}
				it.CanWork = ok
			}
		}
	}
	r.estimate(samples)
	return r.view(sees, paused, p.Owner), nil
}

// workSamples returns the cached ETA samples, read again once they are SampleTTL old.
func (q *Queues) workSamples(ctx context.Context) (map[QueueKey][]time.Duration, error) {
	ttl := q.SampleTTL
	if ttl <= 0 {
		ttl = DefaultSampleTTL
	}
	now := q.Service.now()
	q.mu.Lock()
	cached, at := q.samples, q.sampledAt
	q.mu.Unlock()
	if cached != nil && now.Sub(at) < ttl && !now.Before(at) {
		return cached, nil
	}
	// Read outside the lock: requests do not queue behind the read (two may read at once after expiry).
	s, err := q.Repo.WorkSamples(ctx, domain.ETASampleWindow, now.Add(-domain.ETASampleAge))
	if err != nil {
		return nil, fmt.Errorf("agent queues: samples: %w", err)
	}
	if s == nil {
		s = map[QueueKey][]time.Duration{}
	}
	q.mu.Lock()
	q.samples, q.sampledAt = s, now
	q.mu.Unlock()
	return s, nil
}

// replay is one simulated scheduler pass.
type replay struct {
	s        *Service
	now      time.Time
	runners  []QueueRunner
	byID     map[string]QueueRunner
	held     map[string]int // steps each runner holds, plus this replay's claims
	failures map[string]int
	cands    map[string][]Candidate              // project → candidates with their recent failures
	routes   map[string]map[[2]string]AgentRoute // project → route cache (as Schedule's, per pass)
	limits   *domain.DiscussionLimits            // read once, for plan chat turns

	running []QueueItem
	queued  []QueueItem // in start order, then held
}

func (r *replay) candidates(ctx context.Context, projectID string) ([]Candidate, error) {
	if c, ok := r.cands[projectID]; ok {
		return c, nil
	}
	cs, err := r.s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("runner candidates: %w", err)
	}
	install, err := r.s.sdkInstallAllowed(ctx, projectID)
	if err != nil {
		return nil, err
	}
	cs = slices.Clone(installable(cs, install)) // as Schedule counts them
	for i := range cs {
		cs[i].RecentFailures = r.failures[cs[i].ID]
	}
	r.cands[projectID] = cs
	return cs, nil
}

func (r *replay) routeCache(projectID string) map[[2]string]AgentRoute {
	m, ok := r.routes[projectID]
	if !ok {
		m = map[[2]string]AgentRoute{}
		r.routes[projectID] = m
	}
	return m
}

func (r *replay) run(ctx context.Context, st QueueState) error {
	for _, p := range inStartOrder(st.Planning, func(p QueuedPlanning) StartEntry {
		return orderOf(p.Task, StartEntry{ID: p.Run.ID, Priority: p.Priority, Since: p.Run.CreatedAt})
	}) {
		if err := r.planning(ctx, p); err != nil {
			return err
		}
	}
	// Schedule starts the READY tasks first, so their new executions are ordered together with the running ones.
	type work struct {
		QueuedExecution
		kind string
		hold *startHold // a READY task the scheduler leaves for later (KIN-536): queued, claims nothing
	}
	var works []work
	for _, x := range st.Executions {
		x.Execution = x.Execution.Clone()
		works = append(works, work{QueuedExecution: x, kind: QueueItemStep})
	}
	readyInOrder := inStartOrder(st.Ready, func(x QueuedTask) StartEntry {
		return orderOf(x.Task, StartEntry{ID: x.Task.ID, Priority: x.Priority, Since: x.Task.CreatedAt})
	})
	holds, err := r.startHolds(ctx, readyInOrder, st.Executions) // KIN-536: the READY tasks the scheduler leaves for later
	if err != nil {
		return err
	}
	for _, x := range readyInOrder {
		n := 0
		e := domain.NewExecution("ready/"+x.Task.ID, x.Revision, func() string {
			n++
			return fmt.Sprintf("%s#%d", x.Task.ID, n)
		}, r.now)
		t := x.Task
		t.State = domain.TaskRunning // StartExecution's transition
		w := work{QueuedExecution: QueuedExecution{Execution: e, Task: t, Revision: x.Revision, Priority: x.Priority}, kind: QueueItemTask}
		if h, wait := holds[x.Task.ID]; wait {
			w.hold = &h
			w.Task = x.Task // not simulated as started
		}
		works = append(works, w)
	}
	for _, w := range inStartOrder(works, func(w work) StartEntry {
		return orderOf(w.Task, StartEntry{ID: w.Execution.ID, Priority: w.Priority, Since: w.Execution.CreatedAt})
	}) {
		if w.hold != nil {
			t := w.Task
			r.queue(QueueItem{ID: t.ID, Kind: QueueItemTask, TaskID: t.ID, TaskTitle: t.Title, ProjectID: t.ProjectID,
				Issue: t.Issue(), Priority: w.Priority, Status: QueueWaiting, Wait: w.hold.Wait, WaitDetail: w.hold.Detail,
				Since: t.CreatedAt})
			continue
		}
		if err := r.execution(ctx, w.QueuedExecution, w.kind); err != nil {
			return err
		}
	}
	for _, x := range st.Held {
		t := x.Task
		it := QueueItem{ID: t.ID, Kind: QueueItemHeld, TaskID: t.ID, TaskTitle: t.Title, ProjectID: t.ProjectID,
			Issue: t.Issue(), Priority: x.Priority, Pinned: t.Pinned, Status: QueueWaiting, Wait: WaitForApproval, WaitDetail: t.Reason.Detail, Since: t.UpdatedAt}
		if !t.BlockedAt.IsZero() {
			it.Since = t.BlockedAt
		}
		if t.State == domain.TaskBlocked && t.BlockReason == domain.WaitCI {
			it.Wait = WaitForCI
		}
		r.queued = append(r.queued, it)
	}
	return nil
}

// startHolds replays the scheduler's choice of READY tasks to start (waves.go): the ones it leaves, with why.
func (r *replay) startHolds(ctx context.Context, ready []QueuedTask, running []QueuedExecution) (map[string]startHold, error) {
	if r.s.StartAllReady {
		return nil, nil
	}
	var items []startItem
	for i, x := range ready {
		if x.Task.Paused {
			continue
		}
		rev := x.Revision
		items = append(items, startItem{Task: x.Task, Wave: r.s.waveTask(ctx, x.Task, &rev, rankBase+i, i)})
	}
	if len(items) == 0 {
		return nil, nil
	}
	inFlight := map[string][]startItem{}
	for i, x := range running {
		rev := x.Revision
		inFlight[x.Task.ProjectID] = append(inFlight[x.Task.ProjectID], startItem{Task: x.Task,
			Wave:             r.s.waveTask(ctx, x.Task, &rev, rankBase+len(ready)+i, 0),
			BlockedForRunner: x.Task.State == domain.TaskBlocked && routedWait(x.Task.BlockReason)})
	}
	free := map[string]int{}
	for _, it := range items {
		p := it.Task.ProjectID
		if _, ok := free[p]; ok {
			continue
		}
		cands, err := r.candidates(ctx, p)
		if err != nil {
			return nil, err
		}
		free[p] = freeSlots(cands, r.held, r.s.slotCeiling(),
			slices.ContainsFunc(inFlight[p], func(x startItem) bool { return x.BlockedForRunner }))
	}
	_, holds := decideStarts(items, inFlight, free)
	return holds, nil
}

// planning replays schedulePlanningRun's routing (planner runs take no step slot).
func (r *replay) planning(ctx context.Context, p QueuedPlanning) error {
	run, t := p.Run, p.Task
	if t.State.Terminal() {
		return nil
	}
	discussion := run.Kind == domain.PlanningKindDiscussion
	if discussion && run.State != domain.PlanningRunning {
		// scheduleDiscussionRun fails a turn past its answer timeout or whose plan can no longer change: it never
		// starts, so it is not queued.
		if discussable(t) != nil {
			return nil
		}
		if r.s.Discussion != nil {
			lim, err := r.discussionLimits(ctx)
			if err != nil {
				return err
			}
			if r.now.Sub(run.CreatedAt) >= lim.AnswerTimeout {
				return nil
			}
		}
	}
	it := QueueItem{ID: run.ID, Kind: QueueItemPlanning, TaskID: t.ID, TaskTitle: t.Title, ProjectID: t.ProjectID,
		Issue: t.Issue(), Priority: p.Priority, Pinned: t.Pinned, Phase: domain.QueuePhasePlan, Agent: run.Agent, Since: run.CreatedAt}
	if run.State == domain.PlanningRunning {
		it.Status, it.RunnerID, it.StartedAt = QueueRunning, run.RunnerID, &run.UpdatedAt
		it.Elapsed = max(0, r.now.Sub(run.UpdatedAt))
		r.running = append(r.running, it)
		return nil
	}
	it.Status = QueueWaiting
	cands, err := r.candidates(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	var route AgentRoute
	if r.s.Agents != nil {
		key := [2]string{RolePlanner, ""}
		rc := r.routeCache(t.ProjectID)
		var ok bool
		if route, ok = rc[key]; !ok {
			if route, err = r.s.Agents.Route(ctx, t.ProjectID, RolePlanner, ""); err != nil {
				return fmt.Errorf("routing the planner: %w", err)
			}
			rc[key] = route
		}
		route = route.prefer(t.Agent)
	}
	it.EligibleRunners = eligible(cands, nil, route.Chain, route.Cooling, "", r.s.Agents != nil)
	if len(route.Chain) > 0 && it.Agent == "" {
		it.Agent = route.Chain[0].Agent
	}
	switch {
	case run.State == domain.PlanningPreparing && !discussion && r.now.Sub(run.CreatedAt) < MaxContextWait:
		it.Wait, it.WaitDetail = WaitPlanningContext, "fetching the issue context for the planner"
	case !run.Due(r.now):
		it.Wait, it.WaitDetail = r.classify(domain.Reason{Code: run.WaitReason, Detail: run.WaitDetail}, t.ProjectID, "")
	case r.s.Agents == nil || len(route.Chain) == 0:
		detail := route.Blocked
		if detail == "" {
			detail = DetailNoAgent
		}
		it.Wait, it.WaitDetail = WaitNoAgent, detail
	default:
		c, choice, ok := r.sessionRunner(cands, route, run)
		var reason domain.Reason
		if !ok {
			c, choice, reason, ok = domain.PickRoute(cands, nil, r.held, route.Chain, route.Cooling, route.NearLimit)
		}
		if ok {
			it.Status, it.RunnerID, it.Agent = QueueNext, c.ID, choice.Agent
		} else {
			it.Wait, it.WaitDetail = r.classify(reason, t.ProjectID, "")
		}
	}
	r.queue(it)
	return nil
}

// sessionRunner is routeDiscussion's preference: a plan chat turn resumes the planner's session on the runner and
// CLI holding it, when routing still permits that CLI, it is not cooling down and the runner can take it.
func (r *replay) sessionRunner(cands []Candidate, route AgentRoute, run domain.PlanningRun) (Candidate, domain.AgentChoice, bool) {
	if run.Kind != domain.PlanningKindDiscussion || run.Session == "" || r.s.Agents == nil {
		return Candidate{}, domain.AgentChoice{}, false
	}
	i := slices.IndexFunc(route.Chain, func(c domain.AgentChoice) bool { return c.Agent == run.SessionAgent })
	if i < 0 {
		return Candidate{}, domain.AgentChoice{}, false
	}
	if route.Cooling != nil {
		if _, cooling := route.Cooling(run.SessionRunner, run.SessionAgent); cooling {
			return Candidate{}, domain.AgentChoice{}, false
		}
	}
	for _, c := range cands {
		if c.ID == run.SessionRunner && c.EligibleForCLI(run.SessionAgent, nil) {
			return c, route.Chain[i], true
		}
	}
	return Candidate{}, domain.AgentChoice{}, false
}

func (r *replay) discussionLimits(ctx context.Context) (domain.DiscussionLimits, error) {
	if r.limits == nil {
		lim, err := r.s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return lim, fmt.Errorf("discussion limits: %w", err)
		}
		r.limits = &lim
	}
	return *r.limits, nil
}

func (r *replay) queue(it QueueItem) {
	it.Position = len(r.queued) + 1
	r.queued = append(r.queued, it)
}

// execution replays scheduleExecution on x's copy of the execution.
func (r *replay) execution(ctx context.Context, x QueuedExecution, kind string) error {
	e, t, rev := x.Execution, x.Task, x.Revision
	caps := map[string]domain.PlanStep{}
	for _, ps := range rev.Plan().Steps {
		caps[ps.Key] = placeable(ps)
	}
	mock := rev.CreatedBy() == MockPlanner
	routed := r.s.Agents != nil && !mock
	blockedForRunner := t.State == domain.TaskBlocked && routedWait(t.BlockReason) && t.BlockedFrom == domain.TaskRunning
	scheduling := t.State == domain.TaskRunning || blockedForRunner
	item := func(st *domain.Step) QueueItem {
		id := st.ID
		if kind == QueueItemTask {
			id = t.ID + "/" + st.Key
		}
		since := e.CreatedAt
		if kind == QueueItemTask {
			since = t.UpdatedAt
		}
		return QueueItem{ID: id, Kind: kind, TaskID: t.ID, TaskTitle: t.Title, ProjectID: t.ProjectID,
			Issue: t.Issue(), Priority: x.Priority, Pinned: t.Pinned, StepKey: st.Key,
			StepTitle: st.Title, Phase: st.QueuePhase(), Agent: st.Agent, PinnedRunner: st.PinnedRunner, Since: since}
	}
	for i := range e.Steps {
		st := &e.Steps[i]
		if !st.Holding() {
			continue
		}
		it := item(st)
		it.Status, it.RunnerID = QueueRunning, st.RunnerID
		if a := lastAttempt(st); a != nil {
			started := a.StartedAt
			if a.WorkStart != nil {
				started = *a.WorkStart
			}
			it.StartedAt, it.Elapsed = &started, max(0, r.now.Sub(started))
		}
		if st.AttemptUnknown() {
			it.Wait, it.WaitDetail = WaitRunnerLost, DetailRunnerLost
		}
		r.running = append(r.running, it)
	}
	var cands []Candidate
	var err error
	full := false
	for i := range e.Steps {
		st := &e.Steps[i]
		if st.State != domain.StepWaiting && st.State != domain.StepReady || st.AttemptUnknown() {
			continue
		}
		it := item(st)
		it.Status = QueueWaiting
		if !scheduling || !schedulable(st, r.now, routed) {
			// Held outside the start order: an approval, a network retry or a CLI limit not due yet.
			it.Kind, it.Since = kind, waitingSince(st, e.CreatedAt)
			it.Wait, it.WaitDetail = r.classify(domain.Reason{Code: st.WaitReason, Detail: st.Reason}, t.ProjectID, st.PinnedRunner)
			if st.State == domain.StepReady { // a task blocked for something else: its own reason
				it.Wait, it.WaitDetail = r.classify(t.Reason, t.ProjectID, st.PinnedRunner)
			}
			r.queued = append(r.queued, it)
			continue
		}
		if cands == nil {
			if cands, err = r.candidates(ctx, t.ProjectID); err != nil {
				return err
			}
		}
		ps := caps[st.Key]
		rc := r.routeCache(t.ProjectID)
		c, choice, reason, ok, err := r.s.route(ctx, routed, rc, &e, t, ps, st, cands, r.held)
		if err != nil {
			return err
		}
		var route AgentRoute
		if routed && st.Phase != domain.PhasePublish {
			key := routeKey(&e, ps, st)
			if route = rc[key]; key[0] != domain.StepRoleReviewer {
				route = route.prefer(t.Agent)
			}
		}
		it.EligibleRunners = eligible(cands, ps.Capabilities, route.Chain, route.Cooling, st.PinnedRunner,
			routed && st.Phase != domain.PhasePublish)
		if it.Agent == "" && len(route.Chain) > 0 {
			it.Agent = route.Chain[0].Agent
		}
		switch {
		case full:
			it.Wait, it.WaitDetail = WaitExecutionLimit, "waiting for a slot: the task runs as many steps as its plan allows"
		case !ok:
			it.Wait, it.WaitDetail = r.classify(reason, t.ProjectID, st.PinnedRunner)
		default:
			if st.State == domain.StepWaiting {
				if err := e.ResumeStep(st.ID, r.now); err != nil {
					return err
				}
			}
			implementer := ps.StepRole() == domain.StepRoleImplementer
			claim := domain.StepClaim{Agent: choice, Review: routed && implementer && choice.Agent != "" &&
				choice.Agent != AgentMock || mock && r.s.MockReviewLoop && implementer}
			_, err := e.ClaimStep(st.ID, c.ID, claim, r.now, r.s.leaseTTL())
			switch {
			case errors.Is(err, domain.ErrParallelismLimit):
				full = true
				it.Wait, it.WaitDetail = WaitExecutionLimit, "waiting for a slot: the task runs as many steps as its plan allows"
			case err != nil:
				return err
			default:
				it.Status, it.RunnerID, it.Agent = QueueNext, c.ID, choice.Agent
				r.held[c.ID]++
			}
		}
		r.queue(it)
	}
	return nil
}

func lastAttempt(st *domain.Step) *domain.Attempt {
	if len(st.Attempts) == 0 {
		return nil
	}
	return &st.Attempts[len(st.Attempts)-1]
}

// waitingSince is when the step began to wait: its last attempt's end, else the execution's start.
func waitingSince(st *domain.Step, started time.Time) time.Time {
	if a := lastAttempt(st); a != nil && a.FinishedAt != nil {
		return *a.FinishedAt
	}
	return started
}

// eligible lists the candidates that could take the work ignoring their load: the pinned runner only, with the
// capabilities, disk space and (routed) a permitted CLI that is not cooling down.
func eligible(cands []Candidate, caps []string, chain []domain.AgentChoice,
	cooling func(runnerID, agent string) (domain.Cooling, bool), pinned string, routed bool) []string {
	out := []string{}
	for _, c := range cands {
		if pinned != "" && c.ID != pinned {
			continue
		}
		ok := c.Eligible(caps)
		if routed {
			_, _, _, ok = domain.PickRoute([]Candidate{c}, caps, nil, chain, cooling, nil)
		}
		if ok {
			out = append(out, c.ID)
		}
	}
	return out
}

// classify turns the scheduler's wait reason into a queue wait, looking at the runners for a runner wait.
func (r *replay) classify(reason domain.Reason, projectID, pinned string) (QueueWait, string) {
	d := reason.Detail
	switch reason.Code {
	case domain.WaitAgent:
		return WaitNoAgent, d
	case domain.WaitCLILimit:
		return WaitCLILimit, d
	case domain.WaitNetwork:
		return WaitNetwork, d
	case domain.WaitApproval:
		return WaitForApproval, d
	case domain.WaitCI:
		return WaitForCI, d
	case domain.WaitDecision:
		return WaitForDecision, d
	case domain.WaitRunner:
	default:
		return WaitNone, d
	}
	if pinned != "" {
		switch x, ok := r.byID[pinned]; {
		case !ok || x.Availability == RunnerDisabled || x.Availability == RunnerRevoked || x.Availability == RunnerPending:
			return WaitPinnedRunnerDisabled, d
		case x.Availability == RunnerOffline:
			return WaitPinnedRunnerOffline, d
		case d == domain.DetailRunnersAtLimit:
			return WaitPinnedRunnerBusy, d
		}
		return WaitNoCompatibleRunner, d
	}
	if d == domain.DetailRunnersAtLimit {
		return WaitRunnersBusy, d
	}
	online, offline, disabled := false, false, false
	for _, x := range r.runners {
		if !slices.Contains(x.ProjectIDs, projectID) {
			continue
		}
		switch x.Availability {
		case RunnerOnline:
			online = true
		case RunnerOffline:
			offline = true
		case RunnerDisabled:
			disabled = true
		}
	}
	switch {
	case online:
		return WaitNoCompatibleRunner, d
	case offline:
		return WaitRunnerOffline, d
	case disabled:
		return WaitRunnerDisabled, d
	}
	return WaitNoCompatibleRunner, d
}

// estimate sets the items' ETAs from the median agent time of their phase and CLI. A running item ends in the
// median minus its elapsed time, a next one starts now; an item waiting for busy runners starts after the work ahead
// of it on its eligible runners frees their slots (median × ⌈k / slots⌉). Other waits have no bound: no ETA.
func (r *replay) estimate(samples map[QueueKey][]time.Duration) {
	median := func(it *QueueItem) (time.Duration, int, bool) {
		s := samples[QueueKey{Phase: it.Phase, Agent: it.Agent}]
		m, ok := domain.MedianDuration(s)
		return m, len(s), ok && it.Agent != ""
	}
	for i := range r.running {
		it := &r.running[i]
		if m, n, ok := median(it); ok && it.Wait == WaitNone {
			it.ETA = &ETA{FinishIn: max(0, m-it.Elapsed), Median: m, Samples: n}
		}
	}
	slots := func(ids []string) int {
		n := 0
		for _, id := range ids {
			n += max(1, r.byID[id].MaxParallel)
		}
		return max(1, n)
	}
	for i := range r.queued {
		it := &r.queued[i]
		m, n, ok := median(it)
		if !ok || it.Position == 0 {
			continue
		}
		switch {
		case it.Status == QueueNext:
			it.ETA = &ETA{FinishIn: m, Median: m, Samples: n}
		case it.Wait == WaitRunnersBusy || it.Wait == WaitPinnedRunnerBusy || it.Wait == WaitExecutionLimit:
			pool := it.EligibleRunners
			if it.PinnedRunner != "" {
				pool = []string{it.PinnedRunner}
			}
			k := 1
			for j := range i {
				if a := &r.queued[j]; a.Status == QueueWaiting && a.Position > 0 && slices.ContainsFunc(a.EligibleRunners,
					func(id string) bool { return slices.Contains(pool, id) }) {
					k++
				}
			}
			start := m * time.Duration((k+slots(pool)-1)/slots(pool))
			it.ETA = &ETA{StartIn: start, FinishIn: start + m, Median: m, Samples: n}
		}
	}
}

// view filters the replay for the caller and groups it by runner and CLI.
// Runner names (host names) and other projects' load are the Owner's: a member sees runner ids, the work of their
// projects and positions among it. ETAs still count the work ahead of an item on its runners, whoever's it is.
func (r *replay) view(sees func(projectID string) bool, paused, owner bool) AgentQueues {
	out := AgentQueues{GeneratedAt: r.now, Paused: paused, Runners: []RunnerQueue{}, Agents: []AgentQueue{},
		Running: []QueueItem{}, Queue: []QueueItem{}}
	busy := map[string]int{}
	for _, it := range r.running {
		busy[it.RunnerID]++
		if !sees(it.ProjectID) {
			continue
		}
		if len(out.Running) == MaxQueueItems {
			out.Truncated = true
			continue
		}
		out.Running = append(out.Running, it)
	}
	position := 0
	for _, it := range r.queued {
		if !sees(it.ProjectID) {
			continue
		}
		if len(out.Queue) == MaxQueueItems {
			out.Truncated = true
			break
		}
		if it.Position > 0 && !owner {
			// A member's positions count only the work they see (no gaps that would count other projects' work).
			position++
			it.Position = position
		}
		out.Queue = append(out.Queue, it)
	}
	for _, x := range r.runners {
		if !slices.ContainsFunc(x.ProjectIDs, sees) && busy[x.ID] == 0 {
			continue
		}
		if !owner {
			x.Name = ""
		}
		q := RunnerQueue{Runner: x, Busy: busy[x.ID], Running: []QueueItem{}, Queued: []QueueItem{}}
		for _, it := range out.Running {
			if it.RunnerID == x.ID {
				q.Running = append(q.Running, it)
			}
		}
		if !owner {
			q.Busy = len(q.Running) // other projects' work stays the Owner's to see
		}
		for _, it := range out.Queue {
			if it.Position > 0 && (it.RunnerID == x.ID || it.PinnedRunner == x.ID || it.PinnedRunner == "" &&
				slices.Contains(it.EligibleRunners, x.ID)) {
				q.Queued = append(q.Queued, it)
			}
		}
		if !slices.ContainsFunc(x.ProjectIDs, sees) && len(q.Running) == 0 {
			continue // a runner of other projects only: the caller sees nothing of it
		}
		out.Runners = append(out.Runners, q)
	}
	agents := map[string]*AgentQueue{}
	agent := func(name string) *AgentQueue {
		if agents[name] == nil {
			agents[name] = &AgentQueue{Agent: name, Running: []QueueItem{}, Queued: []QueueItem{}}
		}
		return agents[name]
	}
	for _, it := range out.Running {
		if it.Agent != "" {
			a := agent(it.Agent)
			a.Running = append(a.Running, it)
		}
	}
	for _, it := range out.Queue {
		if it.Agent != "" && it.Position > 0 {
			a := agent(it.Agent)
			a.Queued = append(a.Queued, it)
		}
	}
	for _, a := range agents {
		out.Agents = append(out.Agents, *a)
	}
	slices.SortFunc(out.Agents, func(a, b AgentQueue) int { return strings.Compare(a.Agent, b.Agent) })
	return out
}

// orderOf applies the task's pin and raise (KIN-538) to a start entry, as the repository's queue reads do.
func orderOf(t domain.Task, e StartEntry) StartEntry {
	e.Pinned = t.PinnedAt
	if !t.RaisedSince.IsZero() {
		e.Since = t.RaisedSince
	}
	return e
}
