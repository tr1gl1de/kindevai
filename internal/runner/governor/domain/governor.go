package domain

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// State is what the governor needs to know of a runner's actual state.
type State string

// States.
const (
	StateIdle    State = "idle"    // the listener runs without a job (starting and drained count too)
	StateBusy    State = "busy"    // a job runs: stopping it means a graceful drain
	StateStopped State = "stopped" // not running (suspended, disabled, provisioning, failed, …)
)

// Runner is one managed GitHub Actions runner as the governor sees it. The governor never sees anything else on
// the node — third-party applications, the agent's AI sessions, the agent itself — so it can never stop them.
type Runner struct {
	ID       string
	Priority int    // 0..100; lower is suspended first and resumed last
	Policy   Policy // effective: the runner's override, or the node's policy
	// CPUMillis and MemoryBytes are the runner's limits: what a suspend frees at most, what a start may take.
	CPUMillis, MemoryBytes int64
	State                  State
	// Hold is why the agent keeps the runner stopped ("" none). Only a GovernorReason hold is the governor's.
	Hold string
	// Manual: the Owner stopped it (manual off in the spec, a stop action, desired not enabled). Never resumed.
	Manual bool
	// ScheduleOff: its schedule keeps it off now (KIN-216); the governor does not resume it.
	ScheduleOff bool
	Since       time.Time // when its state last changed (an older suspension resumes first)
}

func (r Runner) running() bool { return r.State == StateIdle || r.State == StateBusy }

func (r Runner) governed() bool { return GovernorReason(r.Hold) }

// Budget is the node's CI budget (0: no limit on that resource).
type Budget struct{ CPUMillis, MemoryBytes int64 }

// Input is one evaluation: the time, the latest metrics (nil: none yet) and the runners.
type Input struct {
	Now     time.Time
	Metrics *Metrics
	// MaxAge: older metrics are not trusted (no start, no stop).
	MaxAge  time.Duration
	Runners []Runner
	Budget  Budget
	// SettleUntil is when the stabilization period after a host boot ends: no boot-held runner starts before.
	SettleUntil time.Time
}

// Action is what a decision does.
type Action string

// Actions; the values are the wire decision actions (protocol.Decision*).
const (
	ActSuspend   Action = "suspend"    // an idle runner is stopped
	ActDrain     Action = "drain"      // a busy runner gets no new job and stops after its job
	ActForceStop Action = "force_stop" // a busy runner is killed (critical state, policy allows it)
	ActResume    Action = "resume"     // a suspended runner starts again
	ActStart     Action = "start"      // a runner held by its schedule or a boot starts (KIN-216)
	ActSkip      Action = "skip"       // considered and not taken (noted once until the situation changes)
)

// Decision is one decision with everything the decision log keeps (KB KIN-A-30 §16).
type Decision struct {
	Action   Action
	RunnerID string // "": the node
	Reason   string
	// Detail is the short why (wire-sized); Threshold the rule that fired.
	Detail, Threshold string
	Policy            Policy
	Critical          bool
	Metrics           *Metrics
	// Lifts is the hold a resume lifts (the reason the runner was suspended for).
	Lifts string
}

// Governor decides. It keeps the sustained windows, the time of its last operation and start, and which notes it
// already made; it is not safe for concurrent use (one loop drives it).
type Governor struct {
	over      map[string]time.Time // runner → since when its policy's suspend condition holds
	clear     map[string]time.Time // runner → since when its policy's recovery condition holds
	lastOp    time.Time
	lastStart time.Time
	noted     map[string]string // note key → class: a repeated situation is noted once
	// offWindow: runners already seen outside their schedule in this off period. The schedule stops a runner once
	// when its off period begins; a manual start inside it lasts until the next window ends.
	offWindow map[string]bool
}

// New returns a governor with no history: after an agent restart the windows start again, so nothing is resumed
// before the recovery window held once more.
func New() *Governor {
	return &Governor{over: map[string]time.Time{}, clear: map[string]time.Time{}, noted: map[string]string{},
		offWindow: map[string]bool{}}
}

// Forget makes the schedule look at the runner afresh (its schedule stop could not be carried out).
func (g *Governor) Forget(id string) { delete(g.offWindow, id) }

// scheduleStops holds every runner whose off period just began, unless something stronger keeps it off already
// (manual off, resource protection): priority manual > resources > schedule > recovery > desired (KB KIN-A-30 §13).
// Stopping needs no metrics; a busy runner is drained (its job finishes).
func (g *Governor) scheduleStops(in Input) []Decision {
	var out []Decision
	for _, r := range in.Runners {
		if !r.ScheduleOff {
			delete(g.offWindow, r.ID)
			continue
		}
		if g.offWindow[r.ID] {
			continue
		}
		g.offWindow[r.ID] = true
		if r.Manual || r.Hold != "" && r.Hold != HoldBoot {
			continue
		}
		d := Decision{Action: ActSuspend, RunnerID: r.ID, Reason: ReasonSchedule, Detail: "outside its schedule",
			Threshold: "schedule window closed", Policy: r.Policy, Metrics: in.Metrics, Lifts: r.Hold}
		if r.State == StateBusy {
			d.Action, d.Detail = ActDrain, "outside its schedule: stops after the running job"
		}
		out = append(out, d)
	}
	return out
}

// pressure is a suspend condition that holds.
type pressure struct {
	reason, detail, threshold string
	critical                  bool
}

// check evaluates the suspend conditions of p on m (worst first). A metric that is unknown is no evidence.
func check(p Policy, m *Metrics) (pressure, bool) {
	s := p.Suspend
	if mem := m.Memory; mem != nil && mem.Total > 0 {
		if c := p.MemoryCriticalBytes(mem.Total); c > 0 && mem.Available < c {
			return pressure{ReasonMemoryPressure, fmt.Sprintf("critical: mem avail %s < %s", Bytes(mem.Available), Bytes(c)),
				fmt.Sprintf("critical: available memory below max(%g%% of total, %s) = %s",
					p.Critical.MemoryBelowPercent, Bytes(p.Critical.MemoryBelowBytes), Bytes(c)), true}, true
		}
		if t := p.MemorySuspendBytes(mem.Total); t > 0 && mem.Available < t {
			return pressure{ReasonMemoryPressure, fmt.Sprintf("mem avail %s (%.1f%%) < %s", Bytes(mem.Available),
				mem.AvailablePercent(), Bytes(t)), fmt.Sprintf("available memory below max(%g%% of total, %s) = %s for %s",
				s.MemoryBelowPercent, Bytes(s.MemoryBelowBytes), Bytes(t), s.Sustained), false}, true
		}
	}
	if v := m.PSIMemorySomeAvg60; v != nil && s.PSIMemorySomeAvg60 > 0 && *v > s.PSIMemorySomeAvg60 {
		return pressure{ReasonMemoryPressure, fmt.Sprintf("psi memory some avg60 %.1f > %g", *v, s.PSIMemorySomeAvg60),
			fmt.Sprintf("memory pressure (PSI some avg60) above %g for %s", s.PSIMemorySomeAvg60, s.Sustained), false}, true
	}
	if v := m.CPUPercent; v != nil && s.CPUAbovePercent > 0 && *v > s.CPUAbovePercent {
		return pressure{ReasonCPUPressure, fmt.Sprintf("cpu %.1f%% > %g%%", *v, s.CPUAbovePercent),
			fmt.Sprintf("CPU use above %g%% for %s", s.CPUAbovePercent, s.Sustained), false}, true
	}
	if v := m.PSIIOFullAvg60; v != nil && s.PSIIOFullAvg60 > 0 && *v > s.PSIIOFullAvg60 {
		return pressure{ReasonIOPressure, fmt.Sprintf("psi io full avg60 %.1f > %g", *v, s.PSIIOFullAvg60),
			fmt.Sprintf("I/O pressure (PSI full avg60) above %g for %s", s.PSIIOFullAvg60, s.Sustained), false}, true
	}
	if v := m.DiskFreeBytes; v != nil && p.DiskMinFreeBytes > 0 && *v < p.DiskMinFreeBytes {
		return pressure{ReasonDiskPressure, fmt.Sprintf("disk free %s < %s", Bytes(*v), Bytes(p.DiskMinFreeBytes)),
			fmt.Sprintf("free disk space below %s for %s", Bytes(p.DiskMinFreeBytes), s.Sustained), false}, true
	}
	return pressure{}, false
}

// recovered reports whether the recovery conditions of p hold on m; unknown names a metric the decision needs but
// the node does not report. CPU, memory and disk space are required when the policy checks them; PSI is an optional
// source (a kernel without PSI or with psi=0) and only counts when known.
func recovered(p Policy, m *Metrics) (ok bool, unknown string) {
	ok = true
	if t := p.CPURecoveryPercent(); t > 0 {
		switch {
		case m.CPUPercent == nil:
			return false, "cpu"
		case *m.CPUPercent >= t:
			ok = false
		}
	}
	if p.Suspend.MemoryBelowPercent > 0 || p.Suspend.MemoryBelowBytes > 0 || p.Recovery.MemoryAbovePercent > 0 {
		switch mem := m.Memory; {
		case mem == nil || mem.Total <= 0:
			return false, "memory"
		case mem.Available <= p.MemoryRecoveryBytes(mem.Total):
			ok = false
		}
	}
	if v, t := m.PSIMemorySomeAvg60, p.Suspend.PSIMemorySomeAvg60; v != nil && t > 0 && *v >= t*PSIRecoveryFactor {
		ok = false
	}
	if v, t := m.PSIIOFullAvg60, p.Suspend.PSIIOFullAvg60; v != nil && t > 0 && *v >= t*PSIRecoveryFactor {
		ok = false
	}
	if t := p.DiskRecoveryBytes(); t > 0 {
		switch v := m.DiskFreeBytes; {
		case v == nil:
			return false, "disk"
		case *v < t:
			ok = false
		}
	}
	return ok, ""
}

// Evaluate decides at in.Now: at most one suspend or resume (the node is re-evaluated before the next one), plus
// notes of what it could not do, each once until the situation changes.
func (g *Governor) Evaluate(in Input) []Decision {
	now, m := in.Now, in.Metrics
	fresh := m.Fresh(now, in.MaxAge)
	notes := &noteSet{g: g, seen: map[string]bool{}}
	defer notes.forget()

	// Windows: per runner, under its own policy; unknown or stale metrics start them again.
	live := map[string]bool{}
	cond := map[string]pressure{}
	overloaded := false
	for _, r := range in.Runners {
		live[r.ID] = true
		p, isOver := pressure{}, false
		rec, unknown := false, ""
		if fresh && r.Policy.Enabled {
			p, isOver = check(r.Policy, m)
			rec, unknown = recovered(r.Policy, m)
		}
		if isOver {
			cond[r.ID] = p
			overloaded = true
			if _, ok := g.over[r.ID]; !ok {
				g.over[r.ID] = now
			}
		} else {
			delete(g.over, r.ID)
		}
		if rec && unknown == "" {
			if _, ok := g.clear[r.ID]; !ok {
				g.clear[r.ID] = now
			}
		} else {
			delete(g.clear, r.ID)
		}
	}
	maps.DeleteFunc(g.over, func(id string, _ time.Time) bool { return !live[id] })
	maps.DeleteFunc(g.clear, func(id string, _ time.Time) bool { return !live[id] })
	maps.DeleteFunc(g.offWindow, func(id string, _ bool) bool { return !live[id] })
	if len(in.Runners) == 0 {
		return nil
	}
	out := g.scheduleStops(in)
	if !fresh {
		why := "no metrics yet"
		if m != nil {
			why = "metrics stale since " + m.At.UTC().Format(time.RFC3339)
		}
		return append(out, notes.add(nil, "node:metrics", ReasonUnknownMetrics, Decision{Action: ActSkip,
			Reason: ReasonUnknownMetrics, Detail: why + ": no automatic start or stop", Metrics: m})...)
	}

	if d, ok := g.suspend(in, cond, notes); ok {
		return append(append(out, notes.out...), d)
	}
	if overloaded {
		return append(out, notes.out...)
	}
	if d, ok := g.resume(in, notes); ok {
		return append(append(out, notes.out...), d)
	}
	return append(out, notes.out...)
}

func (g *Governor) suspend(in Input, cond map[string]pressure, notes *noteSet) (Decision, bool) {
	now := in.Now
	var cands []Runner
	sustainedActive := ""
	draining := false // a runner the governor suspended still runs (its job finishes): its memory is not free yet
	for _, r := range in.Runners {
		if r.governed() && r.running() {
			draining = true
		}
		p, ok := cond[r.ID]
		if !ok || !p.critical && now.Sub(g.over[r.ID]) < r.Policy.Suspend.Sustained {
			continue
		}
		// In a critical state a job already draining under the governor's hold may be killed after all.
		upgrade := p.critical && r.Policy.Critical.ForceStop && r.governed() && r.State == StateBusy
		if !r.running() || r.Hold != "" && !upgrade {
			continue
		}
		sustainedActive = p.reason
		if r.Manual || !r.Policy.AutoSuspend {
			continue
		}
		cands = append(cands, r)
	}
	if len(cands) == 0 {
		if sustainedActive != "" && !draining {
			notes.add(nil, "node:overload", sustainedActive, Decision{Action: ActSkip, Reason: sustainedActive,
				Detail: "overloaded, but no runner may be suspended", Metrics: in.Metrics})
		}
		return Decision{}, false
	}
	slices.SortFunc(cands, func(a, b Runner) int {
		return cmp.Or(
			cmp.Compare(boolInt(a.State == StateBusy), boolInt(b.State == StateBusy)), // idle first
			cmp.Compare(a.Priority, b.Priority),                                       // lower priority first
			cmp.Compare(b.MemoryBytes, a.MemoryBytes),                                 // frees more first
			cmp.Compare(b.CPUMillis, a.CPUMillis),
			cmp.Compare(a.ID, b.ID))
	})
	c := cands[0]
	p := cond[c.ID]
	if !p.critical && (draining || now.Sub(g.lastOp) < c.Policy.Cooldown) {
		// Re-evaluated after the cooldown, with the effect of the last step measured — and only once the runners
		// it suspended have really stopped (a drained job keeps its memory until it ends).
		return Decision{}, false
	}
	d := Decision{Action: ActSuspend, RunnerID: c.ID, Reason: p.reason, Detail: p.detail, Threshold: p.threshold,
		Policy: c.Policy, Critical: p.critical, Metrics: in.Metrics}
	if c.State == StateBusy {
		d.Action = ActDrain
		if p.critical && c.Policy.Critical.ForceStop {
			d.Action = ActForceStop
		}
	}
	g.lastOp = now
	delete(g.clear, c.ID)
	return d, true
}

func (g *Governor) resume(in Input, notes *noteSet) (Decision, bool) {
	now := in.Now
	notes.resumeEvaluated = true
	var cands []Runner
	for _, r := range in.Runners {
		if r.Manual || r.ScheduleOff || !r.governed() && r.Hold != HoldSchedule && r.Hold != HoldBoot {
			continue // manual off, outside its schedule, someone else's hold: never the governor's to start (§13)
		}
		p := r.Policy
		if !r.governed() { // a schedule window opened, or the host booted
			if in.Now.Before(in.SettleUntil) { // nothing starts before a boot settled, a schedule start neither
				notes.add(nil, "node:boot", "settle", Decision{Action: ActSkip, Reason: ReasonHostShutdown,
					Detail: "host booted: settling until " + in.SettleUntil.UTC().Format(time.RFC3339), Metrics: in.Metrics})
				continue
			}
			if p.Enabled {
				ok, unknown := recovered(p, in.Metrics)
				if unknown != "" {
					notes.add(&r, r.ID+resumeKey, ReasonUnknownMetrics, Decision{Action: ActSkip, RunnerID: r.ID,
						Reason: ReasonUnknownMetrics, Detail: unknown + " unknown: no automatic start", Policy: p,
						Metrics: in.Metrics})
					continue
				}
				if !ok {
					notes.add(&r, r.ID+resumeKey, "resources", Decision{Action: ActSkip, RunnerID: r.ID,
						Reason: startReason(r.Hold), Detail: "resources above the recovery thresholds: not started yet",
						Policy: p, Metrics: in.Metrics})
					continue
				}
			}
			cands = append(cands, r)
			continue
		}
		switch {
		case !p.AutoResume:
			notes.add(&r, r.ID+resumeKey, "auto_resume", Decision{Action: ActSkip, RunnerID: r.ID, Reason: r.Hold,
				Detail: "auto-resume is off: stays suspended until started by hand", Policy: p, Metrics: in.Metrics})
			continue
		case !p.Enabled:
			// The governor is off for this runner: its holds are released (still one at a time).
		default:
			if _, unknown := recovered(p, in.Metrics); unknown != "" {
				notes.add(&r, r.ID+resumeKey, ReasonUnknownMetrics, Decision{Action: ActSkip, RunnerID: r.ID,
					Reason: ReasonUnknownMetrics, Detail: unknown + " unknown: no automatic start", Policy: p,
					Metrics: in.Metrics})
				continue
			}
			since, ok := g.clear[r.ID]
			if !ok || now.Sub(since) < p.Recovery.Sustained {
				continue
			}
		}
		cands = append(cands, r)
	}
	slices.SortFunc(cands, func(a, b Runner) int {
		return cmp.Or(cmp.Compare(b.Priority, a.Priority), a.Since.Compare(b.Since), cmp.Compare(a.ID, b.ID))
	})
	for k, c := range cands {
		if now.Sub(g.lastStart) < c.Policy.Recovery.StartupInterval || now.Sub(g.lastOp) < c.Policy.Cooldown {
			for _, rest := range cands[k:] { // not looked at now: what was noted of them still stands
				notes.seen[rest.ID+resumeKey] = true
			}
			return Decision{}, false // one at a time: the load settles before the next start
		}
		if why := overBudget(in, c); why != "" {
			reason := c.Hold
			if !c.governed() {
				reason = startReason(c.Hold)
			}
			notes.add(&c, c.ID+resumeKey, "budget", Decision{Action: ActSkip, RunnerID: c.ID, Reason: reason,
				Detail: why, Policy: c.Policy, Metrics: in.Metrics})
			continue
		}
		g.lastStart, g.lastOp = now, now
		if !c.governed() {
			threshold := fmt.Sprintf("resources: cpu below %g%%, available memory above %s",
				c.Policy.CPURecoveryPercent(), Bytes(memRecovery(c.Policy, in.Metrics)))
			detail := "schedule window open"
			if c.Hold == HoldBoot {
				detail = "host booted; settled"
			}
			if !c.Policy.Enabled {
				threshold = "governor disabled for this runner"
			}
			return Decision{Action: ActStart, RunnerID: c.ID, Reason: startReason(c.Hold), Detail: detail,
				Threshold: threshold, Policy: c.Policy, Metrics: in.Metrics, Lifts: c.Hold}, true
		}
		threshold := fmt.Sprintf("recovery: cpu below %g%%, available memory above %s for %s",
			c.Policy.CPURecoveryPercent(), Bytes(memRecovery(c.Policy, in.Metrics)), c.Policy.Recovery.Sustained)
		detail := fmt.Sprintf("was %s; recovered for %s", c.Hold, now.Sub(g.clear[c.ID]).Round(time.Second))
		if !c.Policy.Enabled {
			threshold, detail = "governor disabled for this runner", "was "+c.Hold+"; governor disabled"
		}
		return Decision{Action: ActResume, RunnerID: c.ID, Reason: ReasonRecovered, Detail: detail,
			Threshold: threshold, Policy: c.Policy, Metrics: in.Metrics, Lifts: c.Hold}, true
	}
	return Decision{}, false
}

// startReason is the wire reason of a start that lifts hold.
func startReason(hold string) string {
	if hold == HoldBoot {
		return ReasonHostShutdown
	}
	return ReasonSchedule
}

func memRecovery(p Policy, m *Metrics) int64 {
	if m == nil || m.Memory == nil {
		return 0
	}
	return p.MemoryRecoveryBytes(m.Memory.Total)
}

// overBudget explains why starting c would exceed the node's CI budget ("" it fits). A runner alone on the node
// always fits: a budget smaller than one runner must not keep every runner down.
func overBudget(in Input, c Runner) string {
	var cpu, mem int64
	n := 0
	for _, r := range in.Runners {
		if r.ID != c.ID && r.running() && r.Hold == "" {
			cpu, mem, n = cpu+r.CPUMillis, mem+r.MemoryBytes, n+1
		}
	}
	if n == 0 {
		return ""
	}
	b := in.Budget
	if b.MemoryBytes > 0 && mem+c.MemoryBytes > b.MemoryBytes {
		return fmt.Sprintf("CI budget: memory %s + %s > %s", Bytes(mem), Bytes(c.MemoryBytes), Bytes(b.MemoryBytes))
	}
	if b.CPUMillis > 0 && cpu+c.CPUMillis > b.CPUMillis {
		return fmt.Sprintf("CI budget: cpu %dm + %dm > %dm", cpu, c.CPUMillis, b.CPUMillis)
	}
	return ""
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// noteSet collects the evaluation's notes: a note whose key and class were already noted is dropped; a key not
// seen in this evaluation is forgotten, so the situation is noted again when it comes back.
type noteSet struct {
	g    *Governor
	seen map[string]bool
	out  []Decision
	// resumeEvaluated: the resume notes were looked at in this evaluation (otherwise they stand as they are).
	resumeEvaluated bool
}

// resumeKey suffixes a runner's resume note key.
const resumeKey = ":resume"

func (n *noteSet) add(r *Runner, key, class string, d Decision) []Decision {
	n.seen[key] = true
	if n.g.noted[key] == class {
		return n.out
	}
	n.g.noted[key] = class
	if r != nil && d.Policy.Source == "" {
		d.Policy = r.Policy
	}
	n.out = append(n.out, d)
	return n.out
}

func (n *noteSet) forget() {
	maps.DeleteFunc(n.g.noted, func(k, _ string) bool {
		return !n.seen[k] && (n.resumeEvaluated || !strings.HasSuffix(k, resumeKey))
	})
}
