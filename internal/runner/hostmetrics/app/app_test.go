package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
)

var t0 = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

// fakeSource returns a reading whose counters grow by one step per call.
type fakeSource struct {
	mu       sync.Mutex
	now      *time.Time
	reads    int
	hwCalls  int
	hw       domain.Hardware
	noCgroup bool
}

func (f *fakeSource) Read() domain.Raw {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	n := uint64(f.reads)
	r := domain.Raw{At: *f.now, CPU: &domain.CPUTimes{Total: 1000 * n, Idle: 750 * n}, Cores: 2,
		Memory:   &domain.Memory{Total: 1000, Available: 400, SwapTotal: 10, SwapFree: 4},
		Disks:    []domain.Counter{{Name: "sda", A: 1500 * n, B: 0}},
		Pressure: &domain.Pressure{IO: &domain.PSI{SomeAvg60: 3}}}
	if !f.noCgroup {
		r.Workloads = &domain.Cgroup{UsageUsec: 3_000_000 * n, MemoryBytes: 5}
	}
	return r
}

func (f *fakeSource) Hardware() domain.Hardware {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hwCalls++
	return f.hw
}

func newCollector() (*Collector, *fakeSource, *time.Time) {
	now := t0
	src := &fakeSource{now: &now, hw: domain.Hardware{CPUModel: "Test CPU", Cores: 1, Threads: 2, MemoryBytes: 1000,
		Kernel: "6.8.0", CgroupV2: true}}
	return &Collector{Source: src, Now: func() time.Time { return now }}, src, &now
}

func TestCollectorNeedsTwoReadingsAndComputesRates(t *testing.T) {
	t.Parallel()
	c, _, now := newCollector()
	c.Sample()
	if _, ok := c.Latest(); ok {
		t.Fatal("one reading: no sample yet")
	}
	*now = now.Add(15 * time.Second)
	c.Sample()
	s, ok := c.Latest()
	if !ok || s.CPUPercent == nil || *s.CPUPercent != 25 || s.Disks[0].A != 100 || s.Workloads.CPUPercent != 10 {
		t.Fatalf("got %+v", s)
	}
}

func TestCollectorCachesHardware(t *testing.T) {
	t.Parallel()
	c, src, now := newCollector()
	for range 4 {
		c.Sample()
		*now = now.Add(15 * time.Second)
	}
	if src.hwCalls != 1 {
		t.Fatalf("hardware read %d times in a minute, want once", src.hwCalls)
	}
	*now = now.Add(DefaultHardwareEvery)
	c.Sample()
	if src.hwCalls != 2 {
		t.Fatalf("hardware not refreshed after %v: %d reads", DefaultHardwareEvery, src.hwCalls)
	}
}

func TestMetricsAreValidAndKeepUnknownsNil(t *testing.T) {
	t.Parallel()
	c, src, now := newCollector()
	src.noCgroup = true
	c.Sample()
	*now = now.Add(15 * time.Second)
	c.Sample()
	*now = now.Add(4 * time.Second)
	m, at, ok := c.Metrics()
	if !ok || !at.Equal(t0.Add(15*time.Second)) {
		t.Fatalf("got ok=%v at=%v", ok, at)
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	if m.IntervalSec != 15 || m.AgeSeconds != 4 || m.CPU.UsagePercent != 25 || m.Memory.SwapUsedBytes != 6 ||
		m.Hardware == nil || m.Hardware.CPUModel != "Test CPU" {
		t.Fatalf("got %+v", m)
	}
	b, _ := json.Marshal(m)
	for _, unknown := range []string{`"workloads"`, `"ai"`, `"network"`, `"filesystems"`, `"cpu":{"some`, `"memory":{"some`} {
		if strings.Contains(string(b), unknown) {
			t.Fatalf("unknown %s sent: %s", unknown, b)
		}
	}
}

func TestMetricsSanitizeHardwareText(t *testing.T) {
	t.Parallel()
	c, src, now := newCollector()
	src.hw.CPUModel = strings.Repeat("x", 300) + "\x00"
	src.hw.Kernel = strings.Repeat("k", 100)
	c.Sample()
	*now = now.Add(time.Second)
	c.Sample()
	m, _, _ := c.Metrics()
	if err := m.Validate(); err != nil {
		t.Fatalf("invalid: %v (%+v)", err, m.Hardware)
	}
}

func TestRunSamplesUntilCancelled(t *testing.T) {
	t.Parallel()
	c, src, _ := newCollector()
	ticks := make(chan time.Time)
	c.tick = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	ticks <- t0
	ticks <- t0
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.reads < 2 {
		t.Fatalf("reads %d", src.reads)
	}
}

// fakeConn is an authorized link that records what was sent.
type fakeConn struct {
	auth protocol.Authorized
	mu   sync.Mutex
	sent []protocol.Metrics
	got  chan struct{}
}

func (f *fakeConn) Wait(ctx context.Context) error                            { <-ctx.Done(); return nil }
func (f *fakeConn) SetHandler(func(context.Context, protocol.Envelope) error) {}
func (f *fakeConn) Authorized() protocol.Authorized                           { return f.auth }
func (f *fakeConn) Send(_ context.Context, typ string, payload any) error {
	if typ != protocol.TypeMetrics {
		panic(typ)
	}
	f.mu.Lock()
	f.sent = append(f.sent, payload.(protocol.Metrics))
	f.mu.Unlock()
	f.got <- struct{}{}
	return nil
}

type fakeSnapshots struct {
	mu sync.Mutex
	m  protocol.Metrics
	at time.Time
	ok bool
}

func (f *fakeSnapshots) Metrics() (protocol.Metrics, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.m, f.at, f.ok
}

func (f *fakeSnapshots) set(at time.Time, hw protocol.Hardware) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m, f.at, f.ok = protocol.Metrics{IntervalSec: 15, Hardware: &hw}, at, true
}

func TestReporterSendsOnlyWhenGranted(t *testing.T) {
	t.Parallel()
	src := &fakeSnapshots{}
	src.set(t0, protocol.Hardware{Cores: 1})
	ticks := make(chan time.Time)
	r := &Reporter{Source: src, tick: func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }}
	// An older Control Plane closes the link on an unknown type: without the grant nothing is ever sent.
	conn := &fakeConn{auth: protocol.Authorized{Capabilities: []string{}}, got: make(chan struct{}, 8)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx, conn) }()
	cancel()
	if err := <-done; err != nil || len(conn.sent) != 0 {
		t.Fatalf("err %v, sent %d", err, len(conn.sent))
	}
}

func TestReporterSendsNewSamplesWithHardwareOncePerLink(t *testing.T) {
	t.Parallel()
	src := &fakeSnapshots{}
	ticks := make(chan time.Time)
	r := &Reporter{Source: src, tick: func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }}
	conn := &fakeConn{auth: protocol.Authorized{Capabilities: []string{protocol.GrantMetrics}}, got: make(chan struct{}, 8)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx, conn) }()

	ticks <- t0 // no sample yet: nothing to send
	src.set(t0, protocol.Hardware{Cores: 1})
	ticks <- t0
	<-conn.got
	ticks <- t0 // the same sample: not sent again
	src.set(t0.Add(15*time.Second), protocol.Hardware{Cores: 1})
	ticks <- t0
	<-conn.got
	src.set(t0.Add(30*time.Second), protocol.Hardware{Cores: 2}) // hardware changed: sent again
	ticks <- t0
	<-conn.got
	cancel()
	<-done
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.sent) != 3 || conn.sent[0].Hardware == nil || conn.sent[1].Hardware != nil ||
		conn.sent[2].Hardware == nil || conn.sent[2].Hardware.Cores != 2 {
		t.Fatalf("sent %+v", conn.sent)
	}
}

type fixedSource struct {
	raws []domain.Raw
	i    int
}

func (f *fixedSource) Read() domain.Raw          { f.i++; return f.raws[min(f.i, len(f.raws))-1] }
func (f *fixedSource) Hardware() domain.Hardware { return domain.Hardware{} }

// A sample the Control Plane would refuse (it closes the link on an invalid runner.metrics, the runner reconnects and
// would send it again) is never offered for sending; the governor still sees it.
func TestMetricsSkipASampleTheContractRefuses(t *testing.T) {
	t.Parallel()
	huge := []domain.Filesystem{{Mount: "/tank", Total: 1 << 51, Available: 1}}
	c := &Collector{Source: &fixedSource{raws: []domain.Raw{{At: t0}, {At: t0.Add(15 * time.Second), Filesystems: huge}}},
		Now: func() time.Time { return t0.Add(15 * time.Second) }}
	c.Sample()
	c.Sample()
	if _, ok := c.Latest(); !ok {
		t.Fatal("the governor's sample is kept")
	}
	if _, _, ok := c.Metrics(); ok {
		t.Fatal("an invalid sample is offered for sending")
	}
}

// After a suspend (or a paused WSL2 VM) the next reading's rates are averages over the sleep: no sample from it.
func TestCollectorSkipsTheSampleAcrossASuspend(t *testing.T) {
	t.Parallel()
	c, _, now := newCollector()
	c.Sample()
	*now = now.Add(15 * time.Second)
	c.Sample()
	*now = now.Add(MaxSampleGap + time.Second)
	c.Sample()
	if s, _ := c.Latest(); !s.At.Equal(t0.Add(15 * time.Second)) {
		t.Fatalf("latest from across the suspend: %v", s.At)
	}
	*now = now.Add(15 * time.Second)
	c.Sample()
	if s, _ := c.Latest(); s.Interval != 15*time.Second {
		t.Fatalf("sampling did not resume: %+v", s)
	}
}
