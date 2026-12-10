package domain

import (
	"strings"
	"testing"
	"time"
)

const gib = int64(1) << 30

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// defaults is the node policy of KB KIN-A-30 §9.3 with the absolute minimums of KIN-A-31 §3.6.
func defaults() Policy {
	return Policy{Enabled: true, CheckInterval: 15 * time.Second, Cooldown: time.Minute, AutoSuspend: true,
		AutoResume: true, Source: SourceNode,
		Suspend: Suspend{CPUAbovePercent: 85, MemoryBelowPercent: 20, MemoryBelowBytes: gib, PSIMemorySomeAvg60: 20,
			PSIIOFullAvg60: 30, Sustained: 120 * time.Second},
		Critical: Critical{MemoryBelowPercent: 5, MemoryBelowBytes: 256 << 20},
		Recovery: Recovery{CPUBelowPercent: 50, MemoryAbovePercent: 30, Sustained: 300 * time.Second,
			StartupInterval: 60 * time.Second},
		DiskMinFreeBytes: 10 * gib}
}

func f(v float64) *float64 { return &v }
func i(v int64) *int64     { return &v }

// node is a 16 GiB node with the given CPU use and available memory, PSI low, plenty of disk.
func node(at time.Time, cpu float64, avail int64) *Metrics {
	return &Metrics{At: at, CPUPercent: f(cpu), Memory: &Memory{Total: 16 * gib, Available: avail},
		PSICPUSomeAvg60: f(1), PSIMemorySomeAvg60: f(0), PSIIOFullAvg60: f(0), DiskFreeBytes: i(100 * gib)}
}

func calm(at time.Time) *Metrics     { return node(at, 10, 12*gib) }
func overCPU(at time.Time) *Metrics  { return node(at, 95, 12*gib) }
func lowMem(at time.Time) *Metrics   { return node(at, 10, 2*gib) }
func middle(at time.Time) *Metrics   { return node(at, 70, 4*gib) } // between suspend and recovery thresholds
func critical(at time.Time) *Metrics { return node(at, 10, 300<<20) }

func runner(id string, prio int, st State) Runner {
	return Runner{ID: id, Priority: prio, Policy: defaults(), CPUMillis: 2000, MemoryBytes: 2 * gib, State: st,
		Since: t0.Add(-time.Hour)}
}

func held(id string, prio int, reason string) Runner {
	r := runner(id, prio, StateStopped)
	r.Hold = reason
	return r
}

type sim struct {
	t   *testing.T
	g   *Governor
	now time.Time
	rs  []Runner
	b   Budget
	// settle is when a boot's stabilization period ends (KIN-216; zero: no boot).
	settle time.Time
}

func newSim(t *testing.T, rs ...Runner) *sim {
	return &sim{t: t, g: New(), now: t0, rs: rs}
}

// at evaluates at now+d with metrics m (a func of the time; nil: none) and applies what was decided to the runners.
func (s *sim) at(d time.Duration, m func(time.Time) *Metrics) []Decision {
	s.now = t0.Add(d)
	var mm *Metrics
	if m != nil {
		mm = m(s.now)
	}
	ds := s.g.Evaluate(Input{Now: s.now, Metrics: mm, MaxAge: 30 * time.Second, Runners: s.rs, Budget: s.b, SettleUntil: s.settle})
	for _, x := range ds {
		for k := range s.rs {
			if s.rs[k].ID != x.RunnerID {
				continue
			}
			switch x.Action {
			case ActSuspend, ActDrain, ActForceStop:
				s.rs[k].Hold, s.rs[k].State, s.rs[k].Since = x.Reason, StateStopped, s.now
			case ActResume, ActStart:
				s.rs[k].Hold, s.rs[k].State, s.rs[k].Since = "", StateIdle, s.now
			}
		}
	}
	return ds
}

func acts(ds []Decision) string {
	var out []string
	for _, d := range ds {
		out = append(out, string(d.Action)+":"+d.RunnerID+":"+d.Reason)
	}
	return strings.Join(out, ",")
}

func want(t *testing.T, ds []Decision, w string) {
	t.Helper()
	if got := acts(ds); got != w {
		t.Fatalf("decisions = %q, want %q (%+v)", got, w, ds)
	}
}

func TestMemoryThresholdsUseTheAbsoluteMinimumOnSmallNodes(t *testing.T) {
	t.Parallel()
	p := defaults()
	cases := []struct {
		name                       string
		total                      int64
		suspend, critical, recover int64
	}{
		{"16 GiB: percentages", 16 * gib, 16 * gib / 5, 16 * gib / 20, 16 * gib * 3 / 10},
		{"2 GiB: absolute minimums", 2 * gib, gib, 256 << 20, gib + 256<<20},
		{"64 GiB: margin capped", 64 * gib, 64 * gib / 5, 64 * gib / 20, 64 * gib * 3 / 10},
	}
	for _, c := range cases {
		if got := p.MemorySuspendBytes(c.total); got != c.suspend {
			t.Errorf("%s: suspend = %s, want %s", c.name, Bytes(got), Bytes(c.suspend))
		}
		if got := p.MemoryCriticalBytes(c.total); got != c.critical {
			t.Errorf("%s: critical = %s, want %s", c.name, Bytes(got), Bytes(c.critical))
		}
		if got := p.MemoryRecoveryBytes(c.total); got != c.recover {
			t.Errorf("%s: recovery = %s, want %s", c.name, Bytes(got), Bytes(c.recover))
		}
		if p.MemoryRecoveryBytes(c.total) <= p.MemorySuspendBytes(c.total) {
			t.Errorf("%s: no hysteresis", c.name)
		}
	}
	// Recovery percent below the suspend threshold: the margin over the suspend threshold wins.
	p.Recovery.MemoryAbovePercent = 0
	if got := p.MemoryRecoveryBytes(16 * gib); got != 16*gib/5+512<<20 {
		t.Errorf("recovery without percent = %s", Bytes(got))
	}
}

func TestThresholdsEachSuspendWithTheirReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		m      func(time.Time) *Metrics
		reason string
	}{
		{"cpu", overCPU, ReasonCPUPressure},
		{"memory available", lowMem, ReasonMemoryPressure},
		{"memory psi", func(at time.Time) *Metrics { m := calm(at); m.PSIMemorySomeAvg60 = f(25); return m },
			ReasonMemoryPressure},
		{"io psi", func(at time.Time) *Metrics { m := calm(at); m.PSIIOFullAvg60 = f(40); return m }, ReasonIOPressure},
		{"disk", func(at time.Time) *Metrics { m := calm(at); m.DiskFreeBytes = i(5 * gib); return m },
			ReasonDiskPressure},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := newSim(t, runner("a", 50, StateIdle))
			want(t, s.at(0, c.m), "")
			ds := s.at(2*time.Minute, c.m)
			want(t, ds, "suspend:a:"+c.reason)
			d := ds[0]
			if d.Detail == "" || d.Threshold == "" || d.Metrics == nil || d.Policy.Source != SourceNode {
				t.Fatalf("decision lacks its record: %+v", d)
			}
		})
	}
}

func TestSuspendNeedsTheSustainedWindow(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 50, StateIdle))
	want(t, s.at(0, overCPU), "")
	want(t, s.at(time.Minute, overCPU), "")
	want(t, s.at(90*time.Second, calm), "") // the spike ended: the window starts again
	want(t, s.at(2*time.Minute, overCPU), "")
	want(t, s.at(3*time.Minute, overCPU), "")
	want(t, s.at(4*time.Minute, overCPU), "suspend:a:cpu_pressure")
}

func TestSuspendOrderIdleFirstThenLowerPriorityThenLargerLimits(t *testing.T) {
	t.Parallel()
	small := runner("small", 10, StateIdle)
	small.MemoryBytes = gib
	big := runner("big", 10, StateIdle)
	big.MemoryBytes = 8 * gib
	s := newSim(t, runner("busylow", 0, StateBusy), runner("high", 90, StateIdle), small, big)
	s.at(0, lowMem)
	var order []string
	for k := 0; k < 4; k++ {
		ds := s.at(2*time.Minute+time.Duration(k)*time.Minute, lowMem)
		if len(ds) != 1 {
			t.Fatalf("step %d: %+v", k, ds)
		}
		order = append(order, string(ds[0].Action)+":"+ds[0].RunnerID)
	}
	if got := strings.Join(order, ","); got != "suspend:big,suspend:small,suspend:high,drain:busylow" {
		t.Fatalf("order = %s", got)
	}
}

func TestCooldownSeparatesOperationsAndTheNodeIsReEvaluatedBetweenSteps(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 10, StateIdle), runner("b", 20, StateIdle))
	s.at(0, overCPU)
	want(t, s.at(2*time.Minute, overCPU), "suspend:a:cpu_pressure")
	want(t, s.at(2*time.Minute+30*time.Second, overCPU), "") // cooldown
	// The load went down after the first suspend: the second runner keeps running.
	want(t, s.at(3*time.Minute+30*time.Second, middle), "")
	want(t, s.at(10*time.Minute, middle), "")
	if s.rs[1].Hold != "" {
		t.Fatal("b suspended although the node recovered after a")
	}
}

func TestBusyRunnersAreDrainedAndKilledOnlyInCriticalStateWithForceStop(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 50, StateBusy))
	s.at(0, lowMem)
	want(t, s.at(2*time.Minute, lowMem), "drain:a:memory_pressure")

	// Critical: acts at once (no window, no cooldown), but without force_stop it still drains.
	s = newSim(t, runner("a", 50, StateBusy), runner("b", 50, StateBusy))
	ds := s.at(0, critical)
	want(t, ds, "drain:a:memory_pressure")
	if !ds[0].Critical {
		t.Fatal("not marked critical")
	}
	want(t, s.at(15*time.Second, critical), "drain:b:memory_pressure")

	forced := runner("a", 50, StateBusy)
	forced.Policy.Critical.ForceStop = true
	s = newSim(t, forced)
	want(t, s.at(0, critical), "force_stop:a:memory_pressure")

	// force_stop allowed, but the state is only a sustained overload: drained, never killed.
	s = newSim(t, forced)
	s.at(0, lowMem)
	want(t, s.at(2*time.Minute, lowMem), "drain:a:memory_pressure")
}

func TestOnlyRunnersTheGovernorMayStopAreCandidates(t *testing.T) {
	t.Parallel()
	manual := runner("manual", 0, StateIdle)
	manual.Manual = true
	noAuto := runner("noauto", 0, StateIdle)
	noAuto.Policy.AutoSuspend = false
	off := runner("off", 0, StateIdle)
	off.Policy.Enabled = false
	already := runner("held", 0, StateStopped)
	already.Hold = ReasonCPUPressure
	stopped := runner("stopped", 0, StateStopped)
	s := newSim(t, manual, noAuto, off, already, stopped)
	s.at(0, overCPU)
	ds := s.at(2*time.Minute, overCPU)
	want(t, ds, "skip::cpu_pressure") // overloaded, nothing it may stop: noted once for the node
	if !strings.Contains(ds[0].Detail, "no runner") {
		t.Fatalf("detail = %q", ds[0].Detail)
	}
	want(t, s.at(3*time.Minute, overCPU), "")
	want(t, s.at(10*time.Minute, overCPU), "")
}

func TestNothingIsTouchedWithoutManagedRunners(t *testing.T) {
	t.Parallel()
	s := newSim(t) // third-party load on a node with no runner: the governor has nothing to stop and stops nothing
	for k := 0; k < 20; k++ {
		want(t, s.at(time.Duration(k)*time.Minute, critical), "")
	}
}

func TestUnknownMetricsNeverSuspendNorResume(t *testing.T) {
	t.Parallel()
	noCPU := func(at time.Time) *Metrics { m := overCPU(at); m.CPUPercent = nil; return m }
	s := newSim(t, runner("a", 50, StateIdle), held("b", 50, ReasonCPUPressure))
	ds := s.at(0, noCPU)
	want(t, ds, "skip:b:unknown_metrics") // memory known and fine, CPU unknown: no start
	want(t, s.at(10*time.Minute, noCPU), "")
	if s.rs[0].Hold != "" || s.rs[1].Hold == "" {
		t.Fatal("acted on unknown CPU")
	}

	// No sample at all, or a stale one: one node note, nothing else.
	s = newSim(t, runner("a", 50, StateIdle), held("b", 50, ReasonCPUPressure))
	want(t, s.at(0, nil), "skip::unknown_metrics")
	want(t, s.at(time.Minute, nil), "")
	stale := func(at time.Time) *Metrics { return calm(at.Add(-time.Minute)) }
	want(t, s.at(20*time.Minute, stale), "")
	if s.rs[1].Hold == "" {
		t.Fatal("resumed without fresh metrics")
	}
	// Fresh again: the recovery window starts only now.
	want(t, s.at(21*time.Minute, calm), "")
	want(t, s.at(25*time.Minute, calm), "")
	want(t, s.at(26*time.Minute, calm), "resume:b:recovered")
}

func TestMissingPSIDoesNotBlockRecoveryButMissingMemoryOrDiskDoes(t *testing.T) {
	t.Parallel()
	noPSI := func(at time.Time) *Metrics {
		m := calm(at)
		m.PSICPUSomeAvg60, m.PSIMemorySomeAvg60, m.PSIIOFullAvg60 = nil, nil, nil
		return m
	}
	s := newSim(t, held("a", 50, ReasonMemoryPressure))
	s.at(0, noPSI)
	want(t, s.at(5*time.Minute, noPSI), "resume:a:recovered")

	for name, drop := range map[string]func(*Metrics){
		"memory": func(m *Metrics) { m.Memory = nil },
		"disk":   func(m *Metrics) { m.DiskFreeBytes = nil },
	} {
		m := func(at time.Time) *Metrics { x := calm(at); drop(x); return x }
		s = newSim(t, held("a", 50, ReasonMemoryPressure))
		ds := s.at(0, m)
		want(t, ds, "skip:a:unknown_metrics")
		if !strings.HasPrefix(ds[0].Detail, name) {
			t.Fatalf("%s: detail = %q", name, ds[0].Detail)
		}
		want(t, s.at(10*time.Minute, m), "")
	}
	// Disk not checked by the policy: an unknown disk does not matter.
	a := held("a", 50, ReasonMemoryPressure)
	a.Policy.DiskMinFreeBytes = 0
	s = newSim(t, a)
	noDisk := func(at time.Time) *Metrics { x := calm(at); x.DiskFreeBytes = nil; return x }
	s.at(0, noDisk)
	want(t, s.at(5*time.Minute, noDisk), "resume:a:recovered")
}

func TestDiskHasHysteresis(t *testing.T) {
	t.Parallel()
	edge := func(at time.Time) *Metrics { m := calm(at); m.DiskFreeBytes = i(11 * gib); return m } // 10 ≤ 11 < 12
	s := newSim(t, held("a", 50, ReasonDiskPressure), runner("b", 50, StateIdle))
	for k := 0; k < 30; k++ {
		want(t, s.at(time.Duration(k)*time.Minute, edge), "")
	}
	if got := defaults().DiskRecoveryBytes(); got != 12*gib {
		t.Fatalf("disk recovery = %s", Bytes(got))
	}
	p := defaults()
	p.DiskMinFreeBytes = 100 * gib
	if got := p.DiskRecoveryBytes(); got != 102*gib {
		t.Fatalf("disk margin not capped: %s", Bytes(got))
	}
}

func TestNoFurtherSuspendWhileADrainedJobStillRuns(t *testing.T) {
	t.Parallel()
	draining := runner("a", 10, StateBusy)
	draining.Hold = ReasonMemoryPressure // drained by the governor, its job still running
	g := New()
	rs := []Runner{draining, runner("b", 20, StateBusy), runner("c", 30, StateIdle)}
	for k := 0; k < 20; k++ {
		now := t0.Add(time.Duration(k) * time.Minute)
		if ds := g.Evaluate(Input{Now: now, Metrics: lowMem(now), MaxAge: time.Minute, Runners: rs}); len(ds) != 0 {
			t.Fatalf("%dm: %+v", k, ds)
		}
	}
	// The job ended and a stopped: the next runner goes.
	rs[0].State = StateStopped
	now := t0.Add(20 * time.Minute)
	want(t, g.Evaluate(Input{Now: now, Metrics: lowMem(now), MaxAge: time.Minute, Runners: rs}), "suspend:c:memory_pressure")
}

func TestCriticalForceStopsAJobAlreadyDraining(t *testing.T) {
	t.Parallel()
	draining := runner("a", 10, StateBusy)
	draining.Hold = ReasonMemoryPressure
	draining.Policy.Critical.ForceStop = true
	g := New()
	ds := g.Evaluate(Input{Now: t0, Metrics: critical(t0), MaxAge: time.Minute, Runners: []Runner{draining}})
	want(t, ds, "force_stop:a:memory_pressure")
	// Without force_stop it keeps draining: nothing else to do, nothing noted while the drain runs.
	draining.Policy.Critical.ForceStop = false
	g = New()
	want(t, g.Evaluate(Input{Now: t0, Metrics: critical(t0), MaxAge: time.Minute, Runners: []Runner{draining}}), "")
}

func TestRecoveryOneAtATimeWithStartupIntervalHighestPriorityFirst(t *testing.T) {
	t.Parallel()
	older := held("older", 50, ReasonCPUPressure)
	older.Since = t0.Add(-2 * time.Hour)
	s := newSim(t, held("low", 10, ReasonCPUPressure), held("top", 90, ReasonMemoryPressure), older,
		held("newer", 50, ReasonCPUPressure))
	want(t, s.at(0, calm), "")
	want(t, s.at(4*time.Minute, calm), "") // recovery window 300 s
	var got []string
	for k := 0; k <= 12; k++ { // every 15 s for 3 min
		for _, d := range s.at(5*time.Minute+time.Duration(k)*15*time.Second, calm) {
			got = append(got, d.RunnerID+"@"+s.now.Sub(t0).String())
			if d.Action != ActResume || d.Reason != ReasonRecovered || !strings.Contains(d.Detail, "pressure") || !GovernorReason(d.Lifts) {
				t.Fatalf("decision = %+v", d)
			}
		}
	}
	if w := "top@5m0s,older@6m0s,newer@7m0s,low@8m0s"; strings.Join(got, ",") != w {
		t.Fatalf("starts = %v, want %s", got, w)
	}
}

func TestHysteresisKeepsRunnersSuspendedBetweenTheThresholds(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 50, StateIdle))
	s.at(0, lowMem)
	want(t, s.at(2*time.Minute, lowMem), "suspend:a:memory_pressure")
	// Memory back above the suspend threshold (3.2 GiB) but below recovery (4.8 GiB): neither way.
	for k := 3; k < 30; k++ {
		want(t, s.at(time.Duration(k)*time.Minute, middle), "")
	}
	want(t, s.at(31*time.Minute, calm), "")
	want(t, s.at(36*time.Minute, calm), "resume:a:recovered")
}

func TestNoRecoveryWhileTheNodeIsStillOverloaded(t *testing.T) {
	t.Parallel()
	// b's override tolerates more CPU, a is held: with the node over a's threshold, a stays down.
	b := runner("b", 50, StateStopped)
	b.Policy.Suspend.CPUAbovePercent = 99
	s := newSim(t, held("a", 50, ReasonCPUPressure), b)
	for k := 0; k < 20; k++ {
		want(t, s.at(time.Duration(k)*time.Minute, overCPU), "")
	}
}

func TestRunnerOverridePolicyIsUsedForThatRunner(t *testing.T) {
	t.Parallel()
	strict := runner("strict", 90, StateIdle)
	strict.Policy.Suspend.CPUAbovePercent, strict.Policy.Recovery.CPUBelowPercent = 60, 40
	strict.Policy.Source = SourceRunner
	s := newSim(t, runner("normal", 10, StateIdle), strict)
	s.at(0, middle)
	ds := s.at(2*time.Minute, middle)
	want(t, ds, "suspend:strict:cpu_pressure")
	if ds[0].Policy.Source != SourceRunner || !strings.Contains(ds[0].Threshold, "60") {
		t.Fatalf("decision = %+v", ds[0])
	}
}

func TestManualOffIsNeverResumed(t *testing.T) {
	t.Parallel()
	manualSpec := held("spec", 50, ReasonCPUPressure)
	manualSpec.Manual = true // the Owner stopped it while it was suspended
	manualHold := held("hold", 50, "manual")
	sched := held("sched", 50, ReasonCPUPressure)
	sched.ScheduleOff = true
	other := held("other", 50, "host_shutdown")
	s := newSim(t, manualSpec, manualHold, sched, other)
	for k := 0; k < 60; k++ {
		want(t, s.at(time.Duration(k)*time.Minute, calm), "")
	}
}

func TestAutoResumeOffKeepsTheRunnerSuspended(t *testing.T) {
	t.Parallel()
	a := held("a", 50, ReasonCPUPressure)
	a.Policy.AutoResume = false
	s := newSim(t, a)
	ds := s.at(0, calm)
	want(t, ds, "skip:a:cpu_pressure")
	if !strings.Contains(ds[0].Detail, "auto-resume") {
		t.Fatalf("detail = %q", ds[0].Detail)
	}
	for k := 1; k < 60; k++ { // noted once, not on every check
		want(t, s.at(time.Duration(k)*time.Minute, calm), "")
	}
}

func TestBudgetBlocksResumeBeyondTheCIBudget(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 50, StateIdle), held("b", 50, ReasonCPUPressure))
	s.b = Budget{MemoryBytes: 3 * gib} // a holds 2 GiB, b needs 2 more
	s.at(0, calm)
	ds := s.at(5*time.Minute, calm)
	want(t, ds, "skip:b:cpu_pressure")
	if !strings.Contains(ds[0].Detail, "budget") {
		t.Fatalf("detail = %q", ds[0].Detail)
	}
	want(t, s.at(6*time.Minute, calm), "")
	// Alone on the node a runner always fits.
	s = newSim(t, held("b", 50, ReasonCPUPressure))
	s.b = Budget{MemoryBytes: gib, CPUMillis: 500}
	s.at(0, calm)
	want(t, s.at(5*time.Minute, calm), "resume:b:recovered")
}

func TestDisabledPolicyReleasesGovernorHoldsOneByOne(t *testing.T) {
	t.Parallel()
	a, b := held("a", 50, ReasonCPUPressure), held("b", 40, ReasonCPUPressure)
	a.Policy.Enabled, b.Policy.Enabled = false, false
	s := newSim(t, a, b)
	want(t, s.at(0, overCPU), "resume:a:recovered")
	want(t, s.at(30*time.Second, overCPU), "")
	want(t, s.at(time.Minute, overCPU), "resume:b:recovered")
}

func TestSuspendResumeCycleDoesNotFlap(t *testing.T) {
	t.Parallel()
	// Load that alternates every check between overloaded and calm never acts either way.
	s := newSim(t, runner("a", 50, StateIdle), held("b", 50, ReasonCPUPressure))
	for k := 0; k < 120; k++ {
		m := calm
		if k%2 == 0 {
			m = overCPU
		}
		want(t, s.at(time.Duration(k)*15*time.Second, m), "")
	}
}

func TestGoneRunnersAreForgotten(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("a", 50, StateIdle))
	s.at(0, overCPU)
	s.rs = nil
	s.at(time.Minute, overCPU)
	if len(s.g.over) != 0 || len(s.g.clear) != 0 {
		t.Fatalf("state of gone runners kept: %v %v", s.g.over, s.g.clear)
	}
}

func TestSnapshotAndBytes(t *testing.T) {
	t.Parallel()
	if got := calm(t0).Snapshot(); !strings.Contains(got, "cpu 10.0%") || !strings.Contains(got, "12.0 GiB/16.0 GiB") {
		t.Fatalf("snapshot = %q", got)
	}
	var none *Metrics
	if none.Snapshot() != "no metrics" || none.Fresh(t0, time.Minute) {
		t.Fatal("nil metrics")
	}
	if Bytes(512) != "512 B" || Bytes(1536<<20) != "1.5 GiB" {
		t.Fatal(Bytes(1536 << 20))
	}
	if !GovernorReason(ReasonIOPressure) || GovernorReason("manual") || GovernorReason("schedule") {
		t.Fatal("GovernorReason")
	}
	if !strings.Contains(defaults().Describe(), "node policy") {
		t.Fatal(defaults().Describe())
	}
}

func TestNotesStandWhileResumeIsNotEvaluated(t *testing.T) {
	t.Parallel()
	a := held("a", 50, ReasonCPUPressure)
	a.Policy.AutoResume = false
	s := newSim(t, a, runner("b", 50, StateIdle))
	want(t, s.at(0, calm), "skip:a:cpu_pressure")
	// Overload: resume is not evaluated; b is suspended; a's note is not repeated afterwards.
	s.at(time.Minute, overCPU)
	want(t, s.at(3*time.Minute, overCPU), "suspend:b:cpu_pressure")
	for k := 4; k < 30; k++ {
		for _, d := range s.at(time.Duration(k)*time.Minute, calm) {
			if d.RunnerID == "a" {
				t.Fatalf("a noted again at %dm: %+v", k, d)
			}
		}
	}
}
