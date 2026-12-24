package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// Defaults.
const (
	DefaultReconcileEvery = 30 * time.Second
	DefaultDrainTimeout   = protocol.DefaultDrainTimeoutSec * time.Second // a runner's DrainTimeoutSec overrides it
	DefaultDrainPoll      = 5 * time.Second
	DefaultLogsTail       = 200
	// ExecTimeout bounds one command in a runner container (config.sh included): a hung one holds the runner.
	ExecTimeout = 5 * time.Minute
	// MaxUnsentActions bounds the action results kept for the Control Plane while it is away.
	MaxUnsentActions = 64
	// IdleConfirmations: a drain ends after this many polls in a row see no job (a job GitHub assigned right
	// before the labels went away shows up in between).
	IdleConfirmations = 2
	// DefaultBootSettle is the stabilization period after a host boot before the first runner starts (KB KIN-A-31
	// §3.9 boot_settle).
	DefaultBootSettle = 120 * time.Second
	// DefaultShutdownGrace bounds the runners' stop on a host shutdown when the unit says nothing: it fits the
	// TimeoutStopSec=30s of units written before KIN-216. A unit install.sh writes with --ci-workloads has
	// TimeoutStopSec=90s and passes a 60 s grace (KINDEV_RUNNER_SHUTDOWN_GRACE), 30 s below it.
	DefaultShutdownGrace = 25 * time.Second
)

// Host is what the manager needs to know about the node for a runner's plan.
type Host struct {
	DindSupported  bool
	HostSocketPath string // host-socket mode
	HostSocketGID  int
	// HostWorkRoot holds the host-socket runners' work directories (<root>/<id>/work).
	HostWorkRoot string
	// AllowHostSocket is the node owner's opt-in to host-socket runners (ai-runner run --allow-host-socket,
	// KIN-225); without it they are not started, and stopped when running (fail closed).
	AllowHostSocket bool
	// DindImageRepos are the repositories a dind sidecar's image may come from (nil: domain.DefaultDindImageRepos).
	DindImageRepos []string
}

// Manager manages the node's runners. Open it, wire Engine.Known to Known, then Run it.
type Manager struct {
	Node   string
	Engine Engine
	Slices Slices
	Store  Store
	CP     ControlPlane
	Host   Host
	// HostFn, when set, is asked instead of Host (the node's Docker facts can arrive after the agent started).
	HostFn func() Host
	// Foreign counts the node's containers Kindevai does not own, reported with every status (nil func or result:
	// unknown), KIN-217.
	Foreign func(ctx context.Context) *int
	// Refusal is why the node runs no workloads now (protocol.Refused*; "" none): checked on every apply, action
	// and reconcile, so a node that loses the strict sandbox stops its runners (fail closed).
	Refusal func(ctx context.Context) string
	// RunProgram is what the runner container execs once registered (nil: ./run.sh); Register builds the
	// registration command (nil: domain.RegisterCmd) and Unregister the removal (nil: domain.UnregisterCmd). Tests
	// replace them; the token is always passed in the environment.
	RunProgram []string
	Register   func(domain.Registration) ([]string, error)
	Unregister []string
	// ShuttingDown reports a host shutdown (systemd is stopping): Run then stops the runners itself, gracefully.
	ShuttingDown func() bool

	ReconcileEvery time.Duration
	DrainTimeout   time.Duration
	DrainPoll      time.Duration
	// ShutdownGrace bounds the stop on a host shutdown (the unit's TimeoutStopSec minus a margin; default
	// DefaultShutdownGrace).
	ShutdownGrace time.Duration
	// BootID returns the host's boot id ("" unknown; nil: no boot detection). A boot id other than the one stored
	// means the host rebooted: the runners are held by the node's on_boot policy and started by the governor after
	// BootSettle (default DefaultBootSettle), one by one.
	BootID     func() string
	BootSettle time.Duration
	Now        func() time.Time
	Sleep      func(ctx context.Context, d time.Duration) error
	Logger     *slog.Logger

	mu        sync.Mutex
	st        State
	locks     map[string]*sync.Mutex
	cancels   map[string]context.CancelFunc // the running operation of each runner
	closing   bool
	unsent    []protocol.WorkloadActionResult
	decisions []protocol.GovernorDecision
	budgetGen int64
	settle    time.Time            // the end of the stabilization period after a host boot (zero: not booting)
	disk      map[string]time.Time // runner id → its last dind disk check (KIN-217)
	changed   chan struct{}
	kick      chan struct{}
	ops       sync.WaitGroup
	opCtx     context.Context
	stopOps   context.CancelFunc
}

// Open loads the state the agent kept: it works without the Control Plane from here on. An action that was
// accepted but not finished when the agent stopped is failed (interrupted); the Control Plane may send a new one.
func (m *Manager) Open() error {
	st, ok, err := m.Store.Load()
	if err != nil {
		return fmt.Errorf("loading the workloads state: %w", err)
	}
	if !ok {
		st = State{Version: StateVersion}
	}
	if st.Runners == nil {
		st.Runners = map[string]*Runner{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st, m.locks, m.cancels = st, map[string]*sync.Mutex{}, map[string]context.CancelFunc{}
	m.changed, m.kick = make(chan struct{}, 1), make(chan struct{}, 1)
	m.opCtx, m.stopOps = context.WithCancel(context.Background())
	for _, a := range m.st.Actions {
		if a.Pending {
			a.Pending, a.Result, a.Code = false, protocol.ActionFailed, "interrupted"
			a.Detail = "the agent restarted before the action finished"
			m.st.putAction(a)
			m.queue(a.WorkloadActionResult)
		}
	}
	m.bootLocked()
	if m.st.SettleUntil > 0 { // an agent restarted during the stabilization period keeps its end
		m.settle = time.UnixMilli(m.st.SettleUntil)
	}
	return m.saveLocked()
}

// bootLocked recognises a host boot and holds the runners as the node's on_boot policy says (KB KIN-A-30 §12,
// KIN-A-31 §3.9). The containers did not start by themselves (restart policy no); the governor starts the held
// ones after the stabilization period, one at a time and only when the resources allow (manual off stays off):
//   - respect_policy (default): every runner that was not held comes back; holds (the governor's, the
//     schedule's, manual) stand.
//   - resume: every runner not off by hand comes back, whatever held it before the reboot.
//   - stay_off: every runner not off by hand stays off until started by hand.
//
// The first boot id an agent sees (an upgrade from an agent without it) is only recorded: runners keep running.
func (m *Manager) bootLocked() {
	if m.BootID == nil {
		return
	}
	cur := m.BootID()
	if cur == "" || cur == m.st.BootID {
		return
	}
	prev := m.st.BootID
	m.st.BootID = cur
	if prev == "" || m.st.Spec == nil {
		return
	}
	settle := m.BootSettle
	if settle <= 0 {
		settle = DefaultBootSettle
	}
	m.settle = m.now().Add(settle)
	m.st.SettleUntil = m.settle.UnixMilli()
	onBoot := m.st.Spec.OnBoot
	n := 0
	for _, r := range m.st.Runners {
		if !runnable(r) || r.Hold == HoldManual {
			continue
		}
		switch {
		case onBoot == protocol.OnBootStayOff:
			r.Hold = HoldBootOff
		case onBoot == protocol.OnBootResume:
			r.Hold = HoldBoot
		case r.Hold == "":
			r.Hold = HoldBoot
		default:
			continue
		}
		r.Drained = false
		n++
	}
	m.log().Info("workloads: the host booted", "onBoot", onBoot, "held", n, "settleUntil", m.settle)
}

// Known reports whether id is a runner of this node (the Docker adapter's ownership registry).
func (m *Manager) Known(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.st.Runners[id]
	return ok
}

// Generation is the applied generation (0: none).
func (m *Manager) Generation() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Spec == nil {
		return 0
	}
	return m.st.Spec.Generation
}

// Changed is signalled when the status changed (adapters/link sends it).
func (m *Manager) Changed() <-chan struct{} { return m.changed }

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) sleep(ctx context.Context, d time.Duration) error {
	if m.Sleep != nil {
		return m.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (m *Manager) log() *slog.Logger {
	if m.Logger != nil {
		return m.Logger
	}
	return slog.New(slog.DiscardHandler)
}

func (m *Manager) refusal(ctx context.Context) string {
	if m.Refusal == nil {
		return ""
	}
	return m.Refusal(ctx)
}

func (m *Manager) notify() {
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

func (m *Manager) reconcileSoon() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// saveLocked writes the state (m.mu held).
func (m *Manager) saveLocked() error {
	m.st.Version = StateVersion
	if err := m.Store.Save(m.st.clone()); err != nil {
		return fmt.Errorf("saving the workloads state: %w", err)
	}
	return nil
}

// Command handles workloads.apply and workloads.action from the command channel. It returns quickly: an action
// runs in the background and reports its result in the status. An error leaves the command unacknowledged (only
// a failure to persist it), so the Control Plane re-sends it.
func (m *Manager) Command(ctx context.Context, c protocol.Command) error {
	switch c.Kind {
	case protocol.CommandWorkloadsApply:
		var a protocol.WorkloadsApply
		if err := json.Unmarshal(c.Body, &a); err != nil || a.Validate() != nil {
			m.log().Warn("workloads.apply refused: invalid", "command", c.ID)
			return nil
		}
		return m.Apply(ctx, a)
	case protocol.CommandWorkloadsAction:
		var a protocol.WorkloadsAction
		if err := json.Unmarshal(c.Body, &a); err != nil || a.Validate() != nil {
			m.log().Warn("workloads.action refused: invalid", "command", c.ID)
			return nil
		}
		return m.Action(ctx, a)
	}
	return nil
}

// Apply takes a desired state. Only a generation newer than the applied one counts; an older or equal one (a
// re-delivery, or a stale command overtaken by a newer one) is ignored.
func (m *Manager) Apply(ctx context.Context, a protocol.WorkloadsApply) error {
	if r := m.refusal(ctx); r != "" {
		m.log().Warn("workloads.apply ignored: this node refuses workloads", "refused", r, "generation", a.Generation)
		m.notify()
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	applied := int64(0)
	if m.st.Spec != nil {
		applied = m.st.Spec.Generation
	}
	if !a.Newer(applied) {
		m.log().Info("workloads.apply ignored: not newer", "generation", a.Generation, "applied", applied)
		return nil
	}
	prev := m.st.clone()
	now := m.now().UnixMilli()
	seen := map[string]bool{}
	for _, spec := range a.Runners {
		seen[spec.ID] = true
		r, ok := m.st.Runners[spec.ID]
		if !ok {
			m.st.Runners[spec.ID] = &Runner{Spec: spec, Actual: domain.Provisioning, ChangedAt: now}
			continue
		}
		if !specEqualButSchedule(r.Spec, spec) {
			// A new spec for the runner is the Control Plane's answer to whatever held or failed it.
			r.Failures, r.RetryAt, r.Removed = 0, 0, false
			if r.Hold == HoldManual {
				r.Hold = ""
			}
		}
		r.Spec = spec
	}
	for id, r := range m.st.Runners {
		if !seen[id] { // dropped from the desired state: removed
			r.Spec.Desired = protocol.DesiredRemoved
		}
	}
	m.st.Spec = &a
	if err := m.saveLocked(); err != nil {
		m.st = prev
		return err
	}
	m.log().Info("workloads.apply", "generation", a.Generation, "runners", len(a.Runners))
	m.notify()
	m.reconcileSoon()
	return nil
}

// specEqualButSchedule: a new schedule alone is not a new spec (it lifts no manual hold, KIN-216: manual > schedule).
func specEqualButSchedule(a, b protocol.WorkloadRunner) bool {
	a.Schedule, b.Schedule = nil, nil
	return specEqual(a, b)
}

func specEqual(a, b protocol.WorkloadRunner) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Action takes one operation. A repeated action id is not performed again: its recorded result is reported again.
func (m *Manager) Action(ctx context.Context, a protocol.WorkloadsAction) error {
	refused := m.refusal(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return errClosing // not acknowledged: the Control Plane sends it again to the next agent
	}
	if rec, ok := m.st.action(a.ActionID); ok {
		if !rec.Pending {
			m.queue(rec.WorkloadActionResult)
			m.notify()
		}
		return nil
	}
	rec := ActionRecord{WorkloadActionResult: protocol.WorkloadActionResult{ActionID: a.ActionID, RunnerID: a.RunnerID},
		At: m.now().UnixMilli(), Pending: true}
	_, known := m.st.Runners[a.RunnerID]
	switch {
	case a.ExpiresAt > 0 && m.now().After(time.UnixMilli(a.ExpiresAt).Add(ActionClockSkew)):
		m.log().Warn("workloads.action refused: expired", "action", a.ActionID, "op", a.Op, "runner", a.RunnerID)
		rec.Pending, rec.Result, rec.Code = false, protocol.ActionRejected, protocol.ActionCodeExpired
	case refused != "":
		rec.Pending, rec.Result, rec.Code = false, protocol.ActionRejected, refused
	case !known:
		rec.Pending, rec.Result, rec.Code = false, protocol.ActionRejected, protocol.TokenCodeUnknownRunner
	}
	m.st.putAction(rec)
	if err := m.saveLocked(); err != nil {
		m.st.dropAction(rec.ActionID) // a re-sent command is handled as new
		return err
	}
	if !rec.Pending {
		m.queue(rec.WorkloadActionResult)
		m.notify()
		return nil
	}
	m.ops.Add(1) // under m.mu and before closing: never concurrent with Run's ops.Wait
	go func() {
		defer m.ops.Done()
		m.runAction(a)
	}()
	return nil
}

var errClosing = errors.New("the workload manager is shutting down")

// ActionClockSkew: see protocol.ActionClockSkew.
const ActionClockSkew = protocol.ActionClockSkew

// queue keeps an action result for the next status: one per action id, at most MaxUnsentActions (oldest dropped).
func (m *Manager) queue(r protocol.WorkloadActionResult) {
	m.unsent = slices.DeleteFunc(m.unsent, func(x protocol.WorkloadActionResult) bool { return x.ActionID == r.ActionID })
	m.unsent = append(m.unsent, r)
	if n := len(m.unsent) - MaxUnsentActions; n > 0 {
		m.unsent = slices.Delete(m.unsent, 0, n)
	}
}

func (m *Manager) runAction(a protocol.WorkloadsAction) {
	// force_stop and remove interrupt whatever holds the runner (a long drain, a hung command); others wait.
	interrupt := a.Op == protocol.OpForceStop || a.Op == protocol.OpRemove
	ctx, done, ok := m.acquire(a.RunnerID, interrupt)
	var err error
	if ok {
		err = m.perform(ctx, a)
		done()
	} else {
		err = errClosing
	}
	res := protocol.WorkloadActionResult{ActionID: a.ActionID, RunnerID: a.RunnerID, Result: protocol.ActionDone}
	if err != nil {
		res.Result, res.Code, res.Detail = protocol.ActionFailed, failCode(err), detail(err.Error())
		if errors.Is(err, errRejected) {
			res.Result = protocol.ActionRejected
		}
		m.log().Warn("workloads action failed", "action", a.ActionID, "runner", a.RunnerID, "op", a.Op, "err", err)
	} else {
		m.log().Info("workloads action done", "action", a.ActionID, "runner", a.RunnerID, "op", a.Op)
	}
	m.mu.Lock()
	m.st.putAction(ActionRecord{WorkloadActionResult: res, At: m.now().UnixMilli()})
	if err := m.saveLocked(); err != nil {
		m.log().Error("workloads state not saved", "err", err)
	}
	m.queue(res)
	m.mu.Unlock()
	m.notify()
}

var errRejected = errors.New("rejected")

func failCode(err error) string {
	if c := code(err); c != "" {
		return c
	}
	if errors.Is(err, errRejected) {
		return "invalid_state"
	}
	return "error"
}

// acquire takes the runner's operation lock and gives the operation a context of its own; with interrupt it cancels
// the operation holding the lock first. ok false: the manager is stopping.
func (m *Manager) acquire(id string, interrupt bool) (ctx context.Context, done func(), ok bool) {
	l := m.runnerLock(id)
	for !l.TryLock() {
		if interrupt {
			m.mu.Lock()
			if c := m.cancels[id]; c != nil {
				c()
			}
			m.mu.Unlock()
		}
		t := time.NewTimer(20 * time.Millisecond)
		select {
		case <-m.opCtx.Done():
			t.Stop()
			return nil, nil, false
		case <-t.C:
		}
	}
	ctx, end := m.begin(id)
	return ctx, func() { end(); l.Unlock() }, true
}

// begin registers a cancellable context for the operation that holds id's lock.
func (m *Manager) begin(id string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(m.opCtx)
	m.mu.Lock()
	m.cancels[id] = cancel
	m.mu.Unlock()
	return ctx, func() {
		m.mu.Lock()
		delete(m.cancels, id)
		m.mu.Unlock()
		cancel()
	}
}

func (m *Manager) runnerLock(id string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.locks[id]
	if !ok {
		l = &sync.Mutex{}
		m.locks[id] = l
	}
	return l
}

// get returns a copy of the runner (ok false: unknown).
func (m *Manager) get(id string) (Runner, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.st.Runners[id]
	if !ok {
		return Runner{}, false
	}
	c := *r
	c.Labels = slices.Clone(r.Labels)
	return c, true
}

// update changes the runner and saves the state.
func (m *Manager) update(id string, f func(r *Runner)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.st.Runners[id]
	if !ok {
		return
	}
	f(r)
	if err := m.saveLocked(); err != nil {
		m.log().Error("workloads state not saved", "err", err)
	}
	m.notify()
}

// move applies ev with reason/detail. An event that is invalid in the current state is a bug: it is logged and the
// state is set anyway, so the report follows what the agent observed.
func (m *Manager) move(id string, ev domain.Event, reason, why string) {
	m.update(id, func(r *Runner) {
		to, err := domain.Next(r.Actual, ev)
		if err != nil {
			m.log().Warn("workloads: unexpected transition", "runner", id, "err", err)
			to = forced(ev, r.Actual)
		}
		if to != r.Actual || r.Reason != reason || r.Detail != detail(why) {
			r.ChangedAt = m.now().UnixMilli()
		}
		r.Actual, r.Reason, r.Detail = to, reason, detail(why)
	})
}

// forced is the state an event leads to whatever the state was (the observation wins).
func forced(ev domain.Event, cur domain.State) domain.State {
	for _, s := range domain.States {
		if to, err := domain.Next(s, ev); err == nil && s != domain.Removing {
			return to
		}
	}
	return cur
}

// detail bounds a reason detail: no control characters, valid UTF-8, at most protocol.MaxReasonDetailLen bytes.
func detail(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	for len(s) > protocol.MaxReasonDetailLen {
		_, n := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-n]
	}
	return s
}

// decide records an agent decision for the Control Plane's event log.
func (m *Manager) decide(runnerID, action, reason, why string) {
	var b [8]byte
	_, _ = rand.Read(b[:])
	m.Record(protocol.GovernorDecision{ID: "agent-" + hex.EncodeToString(b[:]), At: m.now().UnixMilli(),
		RunnerID: runnerID, Action: action, Reason: reason, Detail: why})
}

// Status is the current runner.workloads.status with the unsent action results and decisions (at most the
// protocol's bounds); Sent drops what a delivered status carried.
func (m *Manager) Status(ctx context.Context) (protocol.WorkloadsStatus, Sent) {
	refused := m.refusal(ctx)
	var foreign *int
	if m.Foreign != nil {
		foreign = m.Foreign(ctx)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := protocol.WorkloadsStatus{Refused: refused, Runners: []protocol.WorkloadRunnerStatus{}, ForeignContainers: foreign}
	if m.st.Spec != nil {
		s.Generation = m.st.Spec.Generation
	}
	for _, id := range slices.Sorted(maps.Keys(m.st.Runners)) {
		if len(s.Runners) == protocol.MaxWorkloadRunners {
			break
		}
		r := m.st.Runners[id]
		actual := string(r.Actual)
		if r.Actual == domain.Removing {
			actual = protocol.ActualStopping
		}
		s.Runners = append(s.Runners, protocol.WorkloadRunnerStatus{ID: id, Actual: actual, Reason: r.Reason,
			ReasonDetail: r.Detail, ChangedAt: r.ChangedAt, GitHubRunnerID: r.GitHubRunnerID})
	}
	s.Actions = slices.Clone(m.unsent[:min(len(m.unsent), protocol.MaxStatusActions)])
	s.Decisions = slices.Clone(m.decisions[:min(len(m.decisions), protocol.MaxStatusDecisions)])
	return s, Sent{actions: len(s.Actions), decisions: len(s.Decisions)}
}

// Sent is what a delivered status carried.
type Sent struct{ actions, decisions int }

// Delivered drops the action results and decisions a status carried once it was sent.
func (m *Manager) Delivered(s Sent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unsent = m.unsent[min(s.actions, len(m.unsent)):]
	m.decisions = m.decisions[min(s.decisions, len(m.decisions)):]
	if len(m.unsent) > 0 || len(m.decisions) > 0 {
		select {
		case m.changed <- struct{}{}:
		default:
		}
	}
}

// Run reconciles at once and every ReconcileEvery (and right after an apply) until ctx ends; then, on a host
// shutdown, it stops the runners gracefully. Running operations end with ctx.
func (m *Manager) Run(ctx context.Context) error {
	every := m.ReconcileEvery
	if every <= 0 {
		every = DefaultReconcileEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		m.Reconcile(ctx)
		select {
		case <-ctx.Done():
			// Operations end with the agent; runners keep running and the next agent adopts them. Only a host
			// shutdown stops them here (gracefully, bounded), before Docker kills them.
			m.mu.Lock()
			m.closing = true // no new action starts once ops.Wait begins
			m.mu.Unlock()
			m.stopOps()
			m.ops.Wait()
			if m.ShuttingDown != nil && m.ShuttingDown() {
				m.shutdown()
			}
			return nil
		case <-t.C:
		case <-m.kick:
		}
	}
}

// Reconcile runs one pass: every runner not busy with an operation gets a step in the background.
func (m *Manager) Reconcile(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	m.applyBudget(ctx)
	m.mu.Lock()
	ids := slices.Sorted(maps.Keys(m.st.Runners))
	m.mu.Unlock()
	for _, id := range ids {
		l := m.runnerLock(id)
		if !l.TryLock() {
			continue // an operation runs; the next pass looks again
		}
		m.ops.Add(1)
		go func() {
			defer m.ops.Done()
			defer l.Unlock()
			ctx, done := m.begin(id)
			defer done()
			_ = m.step(ctx, id) // a failure is in the runner's state; the next pass retries
			m.tidyDisk(ctx, id)
		}()
	}
}

func (m *Manager) applyBudget(ctx context.Context) {
	m.mu.Lock()
	spec := m.st.Spec
	done := spec == nil || m.budgetGen == spec.Generation
	m.mu.Unlock()
	if done || m.refusal(ctx) != "" {
		return
	}
	var cpu, mem int64
	if spec.Budget != nil {
		cpu, mem = spec.Budget.CPUMillis, spec.Budget.MemoryBytes
	}
	if err := m.Slices.Budget(ctx, cpu, mem); err != nil {
		m.log().Warn("workloads: CI budget not applied", "err", err)
		return
	}
	m.mu.Lock()
	m.budgetGen = spec.Generation
	m.mu.Unlock()
}

// Wait blocks until the background operations ended (tests).
func (m *Manager) Wait() { m.ops.Wait() }
