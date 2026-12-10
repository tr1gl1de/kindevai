package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type memMetrics struct {
	latest map[string]NodeMetricsSnapshot
	fail   error
}

func (m *memMetrics) SaveNodeMetrics(_ context.Context, s NodeMetricsSnapshot) error {
	if m.fail != nil {
		return m.fail
	}
	if prev, ok := m.latest[s.RunnerID]; ok && s.Hardware == nil {
		s.Hardware = prev.Hardware
	}
	m.latest[s.RunnerID] = s
	return nil
}

func (m *memMetrics) NodeMetrics(_ context.Context, runnerID string) (*NodeMetricsSnapshot, error) {
	s, ok := m.latest[runnerID]
	if !ok {
		return nil, nil
	}
	return &s, nil
}

type metricsFixture struct {
	n    *NodeMetrics
	repo *memMetrics
	now  *time.Time
}

func newMetricsFixture(t *testing.T) metricsFixture {
	t.Helper()
	runners := newMemRepo()
	if err := runners.CreateRunner(t.Context(), domain.Runner{ID: "r1"}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	repo := &memMetrics{latest: map[string]NodeMetricsSnapshot{}}
	return metricsFixture{n: &NodeMetrics{Repo: repo, Runners: runners, Now: func() time.Time { return now }}, repo: repo, now: &now}
}

var metricsOwner = auth.Principal{UserID: "u1", Owner: true}

func sampleMetrics(cpu float64, hw *protocol.Hardware) protocol.Metrics {
	return protocol.Metrics{IntervalSec: 15, AgeSeconds: 5, CPU: &protocol.CPUMetrics{UsagePercent: cpu, Cores: 4},
		Hardware: hw}
}

func TestRecordKeepsTheLatestSnapshotAndHardware(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	ctx := t.Context()
	hw := &protocol.Hardware{CPUModel: "EPYC", Cores: 4, Threads: 8, MemoryBytes: 1 << 34, CgroupV2: true}
	if err := f.n.Record(ctx, "r1", sampleMetrics(10, hw)); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Minute)
	if err := f.n.Record(ctx, "r1", sampleMetrics(20, nil)); err != nil { // hardware rides only when it changed
		t.Fatal(err)
	}
	v, err := f.n.View(ctx, metricsOwner, "r1")
	if err != nil {
		t.Fatal(err)
	}
	l := v.Latest
	if l == nil || l.Metrics.CPU.UsagePercent != 20 || l.Hardware == nil || l.Hardware.CPUModel != "EPYC" ||
		!l.ReceivedAt.Equal(*f.now) || !l.SampledAt.Equal(f.now.Add(-5*time.Second)) || l.Metrics.Hardware != nil {
		t.Fatalf("latest %+v", l)
	}
	if len(v.History) != 2 || v.History[0].Metrics.CPU.UsagePercent != 10 || v.History[1].Metrics.CPU.UsagePercent != 20 {
		t.Fatalf("history %+v", v.History)
	}
	if v.Stale(f.n.Now()) {
		t.Fatal("a sample received just now is fresh")
	}
	*f.now = f.now.Add(2*protocol.MetricsIntervalSeconds*time.Second + time.Second)
	if !v.Stale(f.now.Add(0)) {
		t.Fatal("no sample for two intervals: stale")
	}
}

func TestRecordDropsMessagesFasterThanTheGap(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	for i := range 5 {
		if err := f.n.Record(t.Context(), "r1", sampleMetrics(float64(i), nil)); err != nil {
			t.Fatal(err)
		}
		*f.now = f.now.Add(time.Second)
	}
	v, _ := f.n.View(t.Context(), metricsOwner, "r1")
	if len(v.History) != 1 || v.Latest.Metrics.CPU.UsagePercent != 0 {
		t.Fatalf("a runner flooding runner.metrics must not amplify writes: %+v", v.History)
	}
}

func TestHistoryIsBounded(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	for i := range MetricsHistory + 10 {
		if err := f.n.Record(t.Context(), "r1", sampleMetrics(float64(i%100), nil)); err != nil {
			t.Fatal(err)
		}
		*f.now = f.now.Add(time.Minute)
	}
	v, _ := f.n.View(t.Context(), metricsOwner, "r1")
	if len(v.History) != MetricsHistory || v.History[0].Metrics.CPU.UsagePercent != 10 {
		t.Fatalf("history %d, first %v", len(v.History), v.History[0].Metrics.CPU.UsagePercent)
	}
}

// After a restart the ring is empty; the stored snapshot is still served.
func TestViewAfterRestartServesTheStoredSnapshot(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	if err := f.n.Record(t.Context(), "r1", sampleMetrics(42, nil)); err != nil {
		t.Fatal(err)
	}
	restarted := &NodeMetrics{Repo: f.repo, Runners: f.n.Runners, Now: f.n.Now}
	v, err := restarted.View(t.Context(), metricsOwner, "r1")
	if err != nil || v.Latest == nil || v.Latest.Metrics.CPU.UsagePercent != 42 || len(v.History) != 0 {
		t.Fatalf("got %+v %v", v, err)
	}
}

func TestViewIsOwnerOnlyAndNeedsTheRunner(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	if _, err := f.n.View(t.Context(), auth.Principal{UserID: "m"}, "r1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := f.n.View(t.Context(), metricsOwner, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown runner: %v", err)
	}
	v, err := f.n.View(t.Context(), metricsOwner, "r1")
	if err != nil || v.Latest != nil || v.History == nil {
		t.Fatalf("never reported: %+v %v", v, err)
	}
}

// A failed store is returned (the gateway logs it) and the sample is not kept in memory either, so a retry is not
// dropped by the gap.
func TestRecordStoreFailure(t *testing.T) {
	t.Parallel()
	f := newMetricsFixture(t)
	f.repo.fail = errors.New("disk full")
	if err := f.n.Record(t.Context(), "r1", sampleMetrics(1, nil)); err == nil {
		t.Fatal("want the store error")
	}
	f.repo.fail = nil
	if err := f.n.Record(t.Context(), "r1", sampleMetrics(2, nil)); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.n.View(t.Context(), metricsOwner, "r1"); len(v.History) != 1 || v.Latest.Metrics.CPU.UsagePercent != 2 {
		t.Fatalf("got %+v", v)
	}
}
