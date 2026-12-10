// Package app runs the Resource Governor on the node (KIN-215, KB KIN-A-30 §9, KIN-A-31 §3.6): every check interval
// it reads the latest whole-OS sample of the host metrics collector (KIN-209) in-process, lets the domain decide,
// and carries the decision out through the workload manager (KIN-213): a suspend is the governor's hold on the
// runner (drained, then stopped), a resume lifts it. It needs nothing from the Control Plane: the policy is the one
// in the last valid desired state the manager keeps on disk. Every decision goes to the local decision journal with
// its reason, metrics, threshold, policy, runner and node, time and outcome; those carried out and the notes of what
// it could not do (skip, e.g. unknown_metrics) go to the Control Plane with the next runner.workloads.status — a
// failed operation stays in the local journal only.
package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/domain"
	hm "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
	wapp "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	wdomain "github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// Defaults.
const (
	DefaultInterval    = 15 * time.Second // the check interval when no policy says otherwise
	DefaultSampleEvery = 15 * time.Second // the collector's sampling cadence
	// DefaultDiskPath is where the CI workloads' data lives (Docker's data root): its filesystem's free space counts.
	DefaultDiskPath = "/var/lib/docker"
)

// Metrics is the host metrics collector (hostmetrics/app.Collector).
type Metrics interface {
	Latest() (hm.Sample, bool)
}

// Workloads is the workload manager (workloads/app.Manager).
type Workloads interface {
	Governed() (wapp.Governed, bool)
	Suspend(id, reason string, force bool) error
	Resume(id, reason string) error
	Record(d protocol.GovernorDecision)
}

// Journal is the local decision log (adapters/journal).
type Journal interface {
	Append(ctx context.Context, e Entry) error
}

// Entry is one decision in the local log (KB KIN-A-30 §16).
type Entry struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	Node      string    `json:"node"`
	RunnerID  string    `json:"runnerId,omitempty"`
	Action    string    `json:"action"`
	Reason    string    `json:"reason"`
	Detail    string    `json:"detail,omitempty"`
	Threshold string    `json:"threshold,omitempty"`
	Critical  bool      `json:"critical,omitempty"`
	Metrics   string    `json:"metrics"`
	Policy    string    `json:"policy,omitempty"`
	Outcome   string    `json:"outcome"`
}

// Outcomes of a decision.
const (
	OutcomeApplied = "applied" // the manager took it (a suspend drains, then stops)
	OutcomeNoted   = "noted"   // a skip: nothing to carry out
	OutcomeFailed  = "failed"  // prefix; followed by the error
)

// Governor is the loop. Set the ports, then Run it.
type Governor struct {
	Node      string
	Metrics   Metrics
	Workloads Workloads
	Journal   Journal
	// DiskPath is the path whose filesystem's free space is checked (default DefaultDiskPath).
	DiskPath string
	Now      func() time.Time
	Logger   *slog.Logger

	engine *domain.Governor
	zones  map[string]*time.Location
}

func (g *Governor) now() time.Time {
	if g.Now != nil {
		return g.Now()
	}
	return time.Now()
}

func (g *Governor) log() *slog.Logger {
	if g.Logger != nil {
		return g.Logger
	}
	return slog.Default()
}

// Run checks every check interval of the node's policy (read again each time) until ctx ends.
func (g *Governor) Run(ctx context.Context) error {
	t := time.NewTimer(g.interval())
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		g.Tick(ctx)
		t.Reset(g.interval())
	}
}

func (g *Governor) interval() time.Duration {
	v, ok := g.Workloads.Governed()
	if !ok || v.Policy.CheckIntervalSec <= 0 {
		return DefaultInterval
	}
	return time.Duration(v.Policy.CheckIntervalSec) * time.Second
}

// maxAge: a sample older than two check intervals (at least two sampling periods) is not trusted.
func (g *Governor) maxAge(p protocol.ResourcePolicy) time.Duration {
	return 2 * max(time.Duration(p.CheckIntervalSec)*time.Second, DefaultSampleEvery)
}

// Tick is one check: decide on the latest sample and carry the decisions out.
func (g *Governor) Tick(ctx context.Context) {
	v, ok := g.Workloads.Governed()
	if !ok {
		return // no desired state yet: no runner to govern
	}
	if g.engine == nil {
		g.engine = domain.New()
	}
	in := domain.Input{Now: g.now(), MaxAge: g.maxAge(v.Policy)}
	if s, ok := g.Metrics.Latest(); ok {
		in.Metrics = toMetrics(s, g.diskPath())
	}
	if v.Budget != nil {
		in.Budget = domain.Budget{CPUMillis: v.Budget.CPUMillis, MemoryBytes: v.Budget.MemoryBytes}
	}
	in.SettleUntil = v.SettleUntil
	for _, r := range v.Runners {
		if r.Spec.Desired == protocol.DesiredRemoved {
			continue
		}
		dr := toRunner(r, v.Policy)
		sched := v.Schedule
		if r.Spec.Schedule != nil {
			sched = r.Spec.Schedule
		}
		dr.ScheduleOff = !g.schedule(sched).Allows(in.Now)
		in.Runners = append(in.Runners, dr)
	}
	for _, d := range g.engine.Evaluate(in) {
		g.carry(ctx, in.Now, d)
	}
}

// schedule converts a wire schedule (validated on apply; nil: always). A zone the binary cannot load (never with
// the embedded tzdata) counts as UTC.
func (g *Governor) schedule(p *protocol.Schedule) *domain.Schedule {
	if p == nil {
		return nil
	}
	if g.zones == nil {
		g.zones = map[string]*time.Location{}
	}
	loc, ok := g.zones[p.Timezone]
	if !ok {
		var err error
		if loc, err = time.LoadLocation(p.Timezone); err != nil {
			g.log().Warn("governor: unknown schedule time zone, using UTC", "timezone", p.Timezone)
			loc = time.UTC
		}
		g.zones[p.Timezone] = loc
	}
	s := &domain.Schedule{Location: loc}
	for _, w := range p.Windows {
		dw, err := domain.NewWindow(w.Days, w.Start, w.Stop)
		if err != nil {
			g.log().Warn("governor: invalid schedule window skipped", "err", err)
			continue
		}
		s.Windows = append(s.Windows, dw)
	}
	return s
}

func (g *Governor) diskPath() string {
	if g.DiskPath != "" {
		return g.DiskPath
	}
	return DefaultDiskPath
}

// carry performs a decision, journals it and, unless it failed, reports it to the Control Plane.
func (g *Governor) carry(ctx context.Context, at time.Time, d domain.Decision) {
	var err error
	switch d.Action {
	case domain.ActSuspend, domain.ActDrain:
		err = g.Workloads.Suspend(d.RunnerID, d.Reason, false)
	case domain.ActForceStop:
		err = g.Workloads.Suspend(d.RunnerID, d.Reason, true)
	case domain.ActResume, domain.ActStart:
		err = g.Workloads.Resume(d.RunnerID, d.Lifts)
	}
	if err != nil && d.Reason == domain.ReasonSchedule && d.Action != domain.ActStart {
		g.engine.Forget(d.RunnerID) // the schedule stop is tried again at the next check
	}
	e := Entry{ID: newID(), At: at, Node: g.Node, RunnerID: d.RunnerID, Action: string(d.Action), Reason: d.Reason,
		Detail: d.Detail, Threshold: d.Threshold, Critical: d.Critical, Metrics: d.Metrics.Snapshot(),
		Outcome: OutcomeApplied}
	if d.Policy.Source != "" {
		e.Policy = d.Policy.Describe()
	}
	switch {
	case err != nil:
		e.Outcome = OutcomeFailed + ": " + err.Error()
	case d.Action == domain.ActSkip:
		e.Outcome = OutcomeNoted
	}
	if jerr := g.Journal.Append(ctx, e); jerr != nil {
		g.log().Warn("governor: decision not journaled", "decision", e.ID, "err", jerr)
	}
	g.log().Info("governor decision", "decision", e.ID, "runner", e.RunnerID, "action", e.Action, "reason", e.Reason,
		"detail", e.Detail, "outcome", e.Outcome)
	if err != nil {
		return // the runner did not change: nothing for the Control Plane's event log
	}
	g.Workloads.Record(protocol.GovernorDecision{ID: e.ID, At: at.UnixMilli(), RunnerID: d.RunnerID,
		Action: string(d.Action), Reason: d.Reason, Detail: d.Detail})
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "gov-" + hex.EncodeToString(b[:])
}

// toRunner is the governor's view of a runner: its effective policy (override or node), its state, and whether a
// manual stop or someone else's hold keeps it off.
func toRunner(r wapp.GovernedRunner, node protocol.ResourcePolicy) domain.Runner {
	p := toPolicy(node, domain.SourceNode)
	if r.Spec.Policy != nil {
		p = toPolicy(*r.Spec.Policy, domain.SourceRunner)
	}
	st := domain.StateStopped
	switch r.Actual {
	case wdomain.Busy:
		st = domain.StateBusy
	case wdomain.Starting, wdomain.Idle, wdomain.Draining:
		st = domain.StateIdle
	}
	return domain.Runner{ID: r.Spec.ID, Priority: r.Spec.Priority, Policy: p, CPUMillis: r.Spec.Resources.CPUMillis,
		MemoryBytes: r.Spec.Resources.MemoryBytes, State: st, Hold: r.Hold,
		Manual: r.Spec.Desired != protocol.DesiredEnabled || r.Spec.ManualOff || r.Hold == wapp.HoldManual,
		Since:  time.UnixMilli(r.ChangedAt)}
}

func sec(v int) time.Duration { return time.Duration(v) * time.Second }

func toPolicy(p protocol.ResourcePolicy, source string) domain.Policy {
	return domain.Policy{Enabled: p.Enabled, CheckInterval: sec(p.CheckIntervalSec),
		Suspend: domain.Suspend{CPUAbovePercent: p.Suspend.CPUAbovePercent,
			MemoryBelowPercent: p.Suspend.MemoryAvailableBelowPercent, MemoryBelowBytes: p.Suspend.MinAvailableMemoryBytes,
			PSIMemorySomeAvg60: p.Suspend.PSIMemorySomeAvg60, PSIIOFullAvg60: p.Suspend.PSIIOFullAvg60,
			Sustained: sec(p.Suspend.SustainedSec)},
		Critical: domain.Critical{MemoryBelowPercent: p.Critical.MemoryAvailableBelowPercent,
			MemoryBelowBytes: p.Critical.MinAvailableMemoryBytes, ForceStop: p.Critical.ForceStop},
		Recovery: domain.Recovery{CPUBelowPercent: p.Recovery.CPUBelowPercent,
			MemoryAbovePercent: p.Recovery.MemoryAvailableAbovePercent, Sustained: sec(p.Recovery.SustainedSec),
			StartupInterval: sec(p.Recovery.StartupIntervalSec)},
		DiskMinFreeBytes: p.Disk.MinFreeBytes, Cooldown: sec(p.CooldownSec), AutoSuspend: p.AutoSuspend,
		AutoResume: p.AutoResume, Source: source}
}

// toMetrics converts a host metrics sample; what the sample does not know stays unknown.
func toMetrics(s hm.Sample, diskPath string) *domain.Metrics {
	m := &domain.Metrics{At: s.At, CPUPercent: s.CPUPercent, DiskFreeBytes: diskFree(s.Filesystems, diskPath)}
	if s.Memory != nil {
		m.Memory = &domain.Memory{Total: s.Memory.Total, Available: s.Memory.Available, SwapTotal: s.Memory.SwapTotal,
			SwapFree: s.Memory.SwapFree}
	}
	if p := s.Pressure; p != nil {
		if p.CPU != nil {
			m.PSICPUSomeAvg60 = &p.CPU.SomeAvg60
		}
		if p.Memory != nil {
			m.PSIMemorySomeAvg60 = &p.Memory.SomeAvg60
		}
		if p.IO != nil {
			m.PSIIOFullAvg60 = &p.IO.FullAvg60
		}
	}
	if w := s.Workloads; w != nil {
		m.WorkloadsCPUPercent, m.WorkloadsMemoryBytes = &w.CPUPercent, &w.MemoryBytes
	}
	if a := s.AI; a != nil {
		m.AICPUPercent, m.AIMemoryBytes = &a.CPUPercent, &a.MemoryBytes
	}
	return m
}

// diskFree is the available space of the filesystem mounted at the longest prefix of path (nil: none known).
func diskFree(fs []hm.Filesystem, path string) *int64 {
	var best *hm.Filesystem
	for k := range fs {
		f := &fs[k]
		mount := strings.TrimSuffix(f.Mount, "/")
		if path != f.Mount && path != mount && !strings.HasPrefix(path, mount+"/") {
			continue
		}
		if best == nil || len(f.Mount) > len(best.Mount) {
			best = f
		}
	}
	if best == nil {
		return nil
	}
	v := best.Available
	return &v
}
