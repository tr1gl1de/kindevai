package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/domain"
	hm "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
	wapp "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	wdomain "github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

const gib = int64(1) << 30

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func policy() protocol.ResourcePolicy {
	return protocol.ResourcePolicy{Enabled: true, CheckIntervalSec: 15, CooldownSec: 60, AutoSuspend: true,
		AutoResume: true,
		Suspend: protocol.SuspendThresholds{CPUAbovePercent: 85, MemoryAvailableBelowPercent: 20,
			MinAvailableMemoryBytes: gib, SustainedSec: 120},
		Critical: protocol.CriticalThresholds{MemoryAvailableBelowPercent: 5, MinAvailableMemoryBytes: 256 << 20},
		Recovery: protocol.RecoveryThresholds{CPUBelowPercent: 50, MemoryAvailableAbovePercent: 30, SustainedSec: 300,
			StartupIntervalSec: 60},
		Disk: protocol.DiskThresholds{MinFreeBytes: 10 * gib}}
}

type fakeMetrics struct {
	mu sync.Mutex
	s  *hm.Sample
}

func (f *fakeMetrics) Latest() (hm.Sample, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.s == nil {
		return hm.Sample{}, false
	}
	return *f.s, true
}

func (f *fakeMetrics) set(at time.Time, cpu float64, avail int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.s = &hm.Sample{At: at, CPUPercent: &cpu, Memory: &hm.Memory{Total: 16 * gib, Available: avail},
		Filesystems: []hm.Filesystem{{Mount: "/", Total: 200 * gib, Available: 100 * gib},
			{Mount: "/var/lib/docker", Total: 50 * gib, Available: 40 * gib}}}
}

type fakeWorkloads struct {
	mu        sync.Mutex
	g         wapp.Governed
	ok        bool
	calls     []string
	failNext  error
	decisions []protocol.GovernorDecision
}

func (f *fakeWorkloads) Governed() (wapp.Governed, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.g, f.ok
}

func (f *fakeWorkloads) Suspend(id, reason string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "suspend "+id+" "+reason+map[bool]string{true: " force", false: ""}[force])
	if err := f.failNext; err != nil {
		f.failNext = nil
		return err
	}
	for k := range f.g.Runners {
		if f.g.Runners[k].Spec.ID == id {
			f.g.Runners[k].Hold, f.g.Runners[k].Actual = reason, wdomain.Suspended
		}
	}
	return nil
}

func (f *fakeWorkloads) Resume(id, reason string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "resume "+id+" "+reason)
	for k := range f.g.Runners {
		if f.g.Runners[k].Spec.ID == id {
			f.g.Runners[k].Hold, f.g.Runners[k].Actual = "", wdomain.Idle
		}
	}
	return nil
}

func (f *fakeWorkloads) Record(d protocol.GovernorDecision) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decisions = append(f.decisions, d)
}

type memJournal struct {
	mu      sync.Mutex
	entries []Entry
}

func (j *memJournal) Append(_ context.Context, e Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, e)
	return nil
}

func spec(id string, prio int) protocol.WorkloadRunner {
	return protocol.WorkloadRunner{ID: id, Desired: protocol.DesiredEnabled, Priority: prio,
		Resources: protocol.WorkloadResources{CPUMillis: 2000, MemoryBytes: 2 * gib}}
}

type harness struct {
	g   *Governor
	m   *fakeMetrics
	w   *fakeWorkloads
	j   *memJournal
	now time.Time
}

func newHarness(runners ...wapp.GovernedRunner) *harness {
	h := &harness{m: &fakeMetrics{}, w: &fakeWorkloads{ok: true, g: wapp.Governed{Policy: policy(), Runners: runners}},
		j: &memJournal{}, now: t0}
	h.g = &Governor{Node: "node1", Metrics: h.m, Workloads: h.w, Journal: h.j, DiskPath: "/var/lib/docker/volumes",
		Now: func() time.Time { return h.now }}
	return h
}

func (h *harness) tick(t *testing.T, d time.Duration, cpu float64, avail int64) {
	t.Helper()
	h.now = t0.Add(d)
	h.m.set(h.now, cpu, avail)
	h.g.Tick(t.Context())
}

func idle(id string, prio int) wapp.GovernedRunner {
	return wapp.GovernedRunner{Spec: spec(id, prio), Actual: wdomain.Idle}
}

func TestOverloadSuspendsThroughTheManagerAndRecordsTheDecision(t *testing.T) {
	t.Parallel()
	h := newHarness(idle("r1", 10), idle("r2", 90))
	h.tick(t, 0, 95, 12*gib)
	h.tick(t, 2*time.Minute, 95, 12*gib)
	if !slices.Equal(h.w.calls, []string{"suspend r1 cpu_pressure"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
	if len(h.w.decisions) != 1 {
		t.Fatalf("decisions = %+v", h.w.decisions)
	}
	d := h.w.decisions[0]
	st := protocol.WorkloadsStatus{Runners: []protocol.WorkloadRunnerStatus{}, Decisions: h.w.decisions}
	if err := st.Validate(); err != nil || !strings.HasPrefix(d.ID, "gov-") || d.RunnerID != "r1" ||
		d.Action != protocol.DecisionSuspend || d.Reason != protocol.ReasonCPUPressure || d.At != h.now.UnixMilli() {
		t.Fatalf("decision %+v invalid: %v", d, err)
	}
	if len(h.j.entries) != 1 {
		t.Fatalf("journal = %+v", h.j.entries)
	}
	e := h.j.entries[0]
	if e.ID != d.ID || e.Node != "node1" || e.RunnerID != "r1" || e.Reason != protocol.ReasonCPUPressure ||
		!e.At.Equal(h.now) || e.Outcome != OutcomeApplied || !strings.Contains(e.Threshold, "85%") ||
		!strings.Contains(e.Metrics, "cpu 95.0%") || !strings.Contains(e.Metrics, "disk free 40.0 GiB") ||
		!strings.Contains(e.Policy, "node policy") {
		t.Fatalf("journal entry = %+v", e)
	}
}

func TestRunnerOverridePolicyAndForceStop(t *testing.T) {
	t.Parallel()
	p := policy()
	p.Critical.ForceStop = true
	busy := wapp.GovernedRunner{Spec: spec("r1", 50), Actual: wdomain.Busy}
	busy.Spec.Policy = &p
	h := newHarness(busy, idle("r2", 50))
	h.w.g.Runners[1].Spec.Priority = 99
	h.w.g.Runners[1].Spec.ManualOff = true // off by hand: never a candidate
	h.tick(t, 0, 10, 200<<20)              // critical memory
	if !slices.Equal(h.w.calls, []string{"suspend r1 memory_pressure force"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
	if e := h.j.entries[0]; !e.Critical || e.Action != protocol.DecisionForceStop || !strings.Contains(e.Policy, "runner policy") {
		t.Fatalf("entry = %+v", e)
	}
}

func TestFailedOperationIsJournaledButNotReported(t *testing.T) {
	t.Parallel()
	h := newHarness(idle("r1", 10))
	h.w.failNext = wapp.ErrNotGoverned
	h.tick(t, 0, 95, 12*gib)
	h.tick(t, 2*time.Minute, 95, 12*gib)
	if len(h.w.decisions) != 0 {
		t.Fatalf("a failed suspend was reported: %+v", h.w.decisions)
	}
	if len(h.j.entries) != 1 || !strings.HasPrefix(h.j.entries[0].Outcome, "failed") {
		t.Fatalf("journal = %+v", h.j.entries)
	}
}

func TestRecoveryResumesAndNoMetricsNoStart(t *testing.T) {
	t.Parallel()
	r := wapp.GovernedRunner{Spec: spec("r1", 50), Actual: wdomain.Suspended, Hold: protocol.ReasonCPUPressure}
	h := newHarness(r)
	h.g.Tick(t.Context()) // no sample yet
	if len(h.w.calls) != 0 || len(h.w.decisions) != 1 || h.w.decisions[0].Reason != protocol.ReasonUnknownMetrics ||
		h.w.decisions[0].Action != protocol.DecisionSkip || h.w.decisions[0].RunnerID != "" {
		t.Fatalf("calls %v decisions %+v", h.w.calls, h.w.decisions)
	}
	h.g.Tick(t.Context())
	if len(h.w.decisions) != 1 {
		t.Fatalf("note repeated: %+v", h.w.decisions)
	}
	h.tick(t, 0, 10, 12*gib)
	h.tick(t, 5*time.Minute, 10, 12*gib)
	if !slices.Equal(h.w.calls, []string{"resume r1 cpu_pressure"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
	if d := h.w.decisions[len(h.w.decisions)-1]; d.Action != protocol.DecisionResume || d.Reason != protocol.ReasonRecovered {
		t.Fatalf("decision = %+v", d)
	}
}

func TestNothingBeforeTheFirstDesiredState(t *testing.T) {
	t.Parallel()
	h := newHarness()
	h.w.ok = false
	h.tick(t, 0, 99, 100<<20)
	if len(h.w.calls)+len(h.w.decisions)+len(h.j.entries) != 0 {
		t.Fatal("acted without a desired state")
	}
	if got := h.g.interval(); got != DefaultInterval {
		t.Fatalf("interval = %s", got)
	}
}

func TestIntervalAndFreshnessFollowThePolicy(t *testing.T) {
	t.Parallel()
	h := newHarness(idle("r1", 10))
	p := policy()
	p.CheckIntervalSec = 60
	h.w.g.Policy = p
	if got := h.g.interval(); got != time.Minute {
		t.Fatalf("interval = %s", got)
	}
	if got := h.g.maxAge(p); got != 2*time.Minute {
		t.Fatalf("max age = %s", got)
	}
	p.CheckIntervalSec = 1 // faster than sampling: freshness still allows two sampling periods
	if got := h.g.maxAge(p); got != 2*DefaultSampleEvery {
		t.Fatalf("max age = %s", got)
	}
}

func TestDiskFreeIsTheWorkloadsFilesystem(t *testing.T) {
	t.Parallel()
	fs := []hm.Filesystem{{Mount: "/", Available: 1}, {Mount: "/var", Available: 2}, {Mount: "/var/lib/dock", Available: 3},
		{Mount: "/var/lib/docker", Available: 4}}
	cases := map[string]int64{"/var/lib/docker": 4, "/var/lib/docker/volumes": 4, "/var/lib/dockerx": 2, "/home": 1}
	for path, w := range cases {
		got := diskFree(fs, path)
		if got == nil || *got != w {
			t.Errorf("%s: %v, want %d", path, got, w)
		}
	}
	if diskFree(fs[1:], "/home") != nil {
		t.Error("no mount for the path: unknown")
	}
}

func TestMetricsConversionKeepsUnknowns(t *testing.T) {
	t.Parallel()
	cpu := 42.0
	s := hm.Sample{At: t0, CPUPercent: &cpu, Pressure: &hm.Pressure{Memory: &hm.PSI{SomeAvg60: 3}},
		Workloads: &hm.Slice{CPUPercent: 7, MemoryBytes: 5}}
	m := toMetrics(s, "/")
	if m.Memory != nil || m.PSIIOFullAvg60 != nil || m.PSICPUSomeAvg60 != nil || m.DiskFreeBytes != nil || m.AICPUPercent != nil {
		t.Fatalf("unknowns became values: %+v", m)
	}
	if *m.CPUPercent != 42 || *m.PSIMemorySomeAvg60 != 3 || *m.WorkloadsCPUPercent != 7 || *m.WorkloadsMemoryBytes != 5 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestEffectivePolicy(t *testing.T) {
	t.Parallel()
	p := policy()
	d := toPolicy(p, domain.SourceNode)
	if !d.Enabled || d.Suspend.Sustained != 2*time.Minute || d.Suspend.MemoryBelowBytes != gib ||
		d.Recovery.StartupInterval != time.Minute || d.Cooldown != time.Minute || d.DiskMinFreeBytes != 10*gib {
		t.Fatalf("policy = %+v", d)
	}
}

func TestRunStopsWithTheContext(t *testing.T) {
	t.Parallel()
	h := newHarness(idle("r1", 10))
	h.g.Now = nil
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.g.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestScheduleOfTheRunnerOverridesTheNodesAndStartsGoThroughTheGovernor(t *testing.T) {
	t.Parallel()
	// t0 is Thursday 12:00 UTC = 13:00 in Berlin.
	nodeWindow := &protocol.Schedule{Timezone: "Europe/Berlin",
		Windows: []protocol.ScheduleWindow{{Days: []string{"thu"}, Start: "13:30", Stop: "18:00"}}}
	always := idle("own", 50)
	always.Spec.Schedule = &protocol.Schedule{Timezone: "UTC",
		Windows: []protocol.ScheduleWindow{{Days: protocol.Weekdays, Start: "00:00", Stop: "23:59"}}}
	h := newHarness(idle("node", 50), always)
	h.w.g.Schedule = nodeWindow
	h.tick(t, 0, 10, 12*gib)
	if !slices.Equal(h.w.calls, []string{"suspend node schedule"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
	d := h.w.decisions[0]
	if d.Action != protocol.DecisionSuspend || d.Reason != protocol.ReasonSchedule || d.RunnerID != "node" {
		t.Fatalf("decision = %+v", d)
	}
	// 13:30 Berlin: the window opens; overloaded, the start waits; calm, it starts through Resume(schedule).
	h.tick(t, 30*time.Minute, 95, 12*gib)
	if len(h.w.calls) != 1 {
		t.Fatalf("started under overload: %v", h.w.calls)
	}
	h.tick(t, 31*time.Minute, 10, 12*gib)
	if !slices.Equal(h.w.calls, []string{"suspend node schedule", "resume node schedule"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
	if d := h.w.decisions[len(h.w.decisions)-1]; d.Action != protocol.DecisionStart || d.Reason != protocol.ReasonSchedule {
		t.Fatalf("decision = %+v", d)
	}
}

func TestFailedScheduleStopIsRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(idle("r1", 50))
	h.w.g.Schedule = &protocol.Schedule{Timezone: "UTC"} // never
	h.w.failNext = errors.New("disk full")
	h.tick(t, 0, 10, 12*gib)
	h.tick(t, 15*time.Second, 10, 12*gib)
	if !slices.Equal(h.w.calls, []string{"suspend r1 schedule", "suspend r1 schedule"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
}

func TestBootSettleComesFromTheManager(t *testing.T) {
	t.Parallel()
	h := newHarness(wapp.GovernedRunner{Spec: spec("r1", 50), Actual: wdomain.Suspended, Hold: domain.HoldBoot})
	h.w.g.SettleUntil = t0.Add(2 * time.Minute)
	h.tick(t, time.Minute, 10, 12*gib)
	if len(h.w.calls) != 0 {
		t.Fatalf("started before settling: %v", h.w.calls)
	}
	h.tick(t, 2*time.Minute, 10, 12*gib)
	if !slices.Equal(h.w.calls, []string{"resume r1 boot"}) {
		t.Fatalf("calls = %v", h.w.calls)
	}
}
