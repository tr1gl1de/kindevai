package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
)

// recSender records the message types sent and, when sent is set, signals each one there in order.
type recSender struct {
	mu    sync.Mutex
	types []string
	fail  error
	sent  chan string
}

// waitLimit bounds every wait in these tests, so a regression fails instead of hanging until the go test timeout.
const waitLimit = 10 * time.Second

func newRecSender() *recSender { return &recSender{sent: make(chan string, 64)} }

func (s *recSender) Send(ctx context.Context, typ string, _ any) error {
	s.mu.Lock()
	if s.fail != nil {
		s.mu.Unlock()
		return s.fail
	}
	s.types = append(s.types, typ)
	s.mu.Unlock()
	if s.sent != nil {
		select {
		case s.sent <- typ:
		case <-ctx.Done():
		}
	}
	return nil
}

// next returns the next message type sent.
func (s *recSender) next(t *testing.T) string {
	t.Helper()
	select {
	case typ := <-s.sent:
		return typ
	case <-time.After(waitLimit):
		t.Fatal("nothing sent")
		return ""
	}
}

// await skips sent messages until one of type typ.
func (s *recSender) await(t *testing.T, typ string) {
	t.Helper()
	for s.next(t) != typ {
	}
}

func (s *recSender) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.types...)
}

// fakeTicks stands in for the Reporter's tickers (KIN-200): one channel per period, ticked by hand, so a test
// decides exactly when the next heartbeat or storage report is due instead of racing a real ticker.
type fakeTicks struct {
	mu sync.Mutex
	c  map[time.Duration]chan time.Time
}

func newFakeTicks() *fakeTicks { return &fakeTicks{c: map[time.Duration]chan time.Time{}} }

func (f *fakeTicks) ch(d time.Duration) chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.c[d] == nil {
		f.c[d] = make(chan time.Time)
	}
	return f.c[d]
}

func (f *fakeTicks) tick(d time.Duration) (<-chan time.Time, func()) { return f.ch(d), func() {} }

// fire delivers one tick of period d and returns once the Reporter took it.
func (f *fakeTicks) fire(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case f.ch(d) <- time.Time{}:
	case <-time.After(waitLimit):
		t.Fatalf("nobody waits for a %v tick", d)
	}
}

func (s *recSender) count(typ string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, t := range s.types {
		if t == typ {
			n++
		}
	}
	return n
}

type fakeProbe struct{ storageCalls atomic.Int64 }

func (p *fakeProbe) Capabilities(context.Context) protocol.Capabilities {
	return protocol.Capabilities{OS: "linux", Arch: "amd64"}
}

func (p *fakeProbe) Storage(context.Context) protocol.Storage {
	p.storageCalls.Add(1)
	return protocol.Storage{Volumes: []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces, TotalBytes: 10}}}
}

// KIN-200: the test used to cancel once it had seen 3 heartbeats and a storage report, without waiting for the
// capabilities report; under CPU load the link closed first and the capabilities report was (rightly) dropped.
// The capabilities probe is now held until the heartbeats ticked, so the whole sequence is fixed.
func TestReporterSendsCapabilitiesStorageThenPeriodicHeartbeats(t *testing.T) {
	t.Parallel()
	const hbEvery, stEvery = time.Second, time.Hour
	release := make(chan struct{})
	ticks, s := newFakeTicks(), newRecSender()
	r := &Reporter{Probe: hungProbe{release: release}, HeartbeatEvery: hbEvery, StorageEvery: stEvery, tick: ticks.tick}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Report(ctx, s) }()

	if got := s.next(t); got != protocol.TypeHeartbeat {
		t.Fatalf("first message = %v, want a heartbeat before any probe", got)
	}
	if got := s.next(t); got != protocol.TypeStorage {
		t.Fatalf("second message = %v, want storage while capabilities is still probing", got)
	}
	for range 2 { // probes run apart from heartbeats
		ticks.fire(t, hbEvery)
		if got := s.next(t); got != protocol.TypeHeartbeat {
			t.Fatalf("after a heartbeat tick sent %v", got)
		}
	}
	close(release)
	if got := s.next(t); got != protocol.TypeCapabilities {
		t.Fatalf("after the probe finished sent %v", got)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Report after cancel = %v", err)
	}
	want := []string{protocol.TypeHeartbeat, protocol.TypeStorage, protocol.TypeHeartbeat, protocol.TypeHeartbeat,
		protocol.TypeCapabilities}
	if got := s.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("messages = %v, want %v", got, want)
	}
}

// A hung probe (e.g. a stale /mnt/c) neither delays heartbeats nor blocks stopping.
type hungProbe struct{ release chan struct{} }

func (p hungProbe) Capabilities(context.Context) protocol.Capabilities {
	<-p.release
	return protocol.Capabilities{}
}

func (p hungProbe) Storage(context.Context) protocol.Storage { return protocol.Storage{} }

func TestHungProbeDoesNotStopHeartbeatsOrShutdown(t *testing.T) {
	t.Parallel()
	const hbEvery = time.Second
	release := make(chan struct{})
	defer close(release)
	ticks, s := newFakeTicks(), newRecSender()
	r := &Reporter{Probe: hungProbe{release: release}, HeartbeatEvery: hbEvery, tick: ticks.tick}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Report(ctx, s) }()
	s.await(t, protocol.TypeHeartbeat)
	for range 2 {
		ticks.fire(t, hbEvery) // taken only while the loop still beats behind the hung probe
		s.await(t, protocol.TypeHeartbeat)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("Report did not return while a probe hung")
	}
}

func TestReporterStopsOnSendError(t *testing.T) {
	t.Parallel()
	boom := errors.New("closed")
	r := &Reporter{Probe: &fakeProbe{}}
	if err := r.Report(t.Context(), &recSender{fail: boom}); !errors.Is(err, boom) {
		t.Fatalf("Report = %v", err)
	}
}

type sendingLink struct {
	recSender
	wait chan struct{}
}

func (l *sendingLink) SetHandler(func(context.Context, protocol.Envelope) error) {}

func (l *sendingLink) Wait(ctx context.Context) error {
	select {
	case <-l.wait:
	case <-ctx.Done():
	}
	return errors.New("closed")
}

// linkDialer returns link once, then ends the run.
type linkDialer struct {
	link   *sendingLink
	cancel context.CancelFunc
	used   *bool
}

func (d linkDialer) Dial(ctx context.Context, _ domain.ServerURL, _ func(Challenge) (Answer, error)) (Link, error) {
	if !*d.used {
		*d.used = true
		return d.link, nil
	}
	d.cancel()
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestConnectorRunsTheReporterWhileTheLinkIsUp(t *testing.T) {
	t.Parallel()
	link := &sendingLink{recSender: recSender{sent: make(chan string, 64)}, wait: make(chan struct{})}
	f, ctx := newConnFixture(t)
	f.c.Dialer = linkDialer{link: link, cancel: f.d.cancel, used: new(bool)}
	f.c.Handlers = []LinkHandler{&Reporter{Probe: &fakeProbe{}, HeartbeatEvery: time.Hour, StorageEvery: time.Hour}}
	go func() { // the link goes down once both reports are out
		defer close(link.wait)
		seen := map[string]bool{}
		for !seen[protocol.TypeHeartbeat] || !seen[protocol.TypeCapabilities] {
			select {
			case typ := <-link.sent:
				seen[typ] = true
			case <-time.After(waitLimit):
				return
			}
		}
	}()
	if err := f.c.Run(ctx, f.e, f.id); err != nil {
		t.Fatal(err)
	}
	if link.count(protocol.TypeCapabilities) != 1 || link.count(protocol.TypeHeartbeat) != 1 {
		t.Fatalf("sent %v", link.types)
	}
}

// storageSender records the runner.storage payloads and signals each one on sent.
type storageSender struct {
	mu   sync.Mutex
	got  []protocol.Storage
	sent chan protocol.Storage
}

func newStorageSender() *storageSender { return &storageSender{sent: make(chan protocol.Storage, 64)} }

func (s *storageSender) Send(ctx context.Context, typ string, p any) error {
	if typ != protocol.TypeStorage {
		return nil
	}
	st := p.(protocol.Storage)
	s.mu.Lock()
	s.got = append(s.got, st)
	s.mu.Unlock()
	select {
	case s.sent <- st:
	case <-ctx.Done():
	}
	return nil
}

// next returns the next storage report sent.
func (s *storageSender) next(t *testing.T) protocol.Storage {
	t.Helper()
	select {
	case st := <-s.sent:
		return st
	case <-time.After(waitLimit):
		t.Fatal("no storage report")
		return protocol.Storage{}
	}
}

func (s *storageSender) withConsumers() []protocol.SpaceConsumers {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []protocol.SpaceConsumers
	for _, x := range s.got {
		if x.Consumers != nil {
			out = append(out, *x.Consumers)
		}
	}
	return out
}

func TestReporterSendsSpaceConsumersOnlyWhenAllowedAndNotOnEveryLink(t *testing.T) {
	t.Parallel()
	const stEvery = time.Hour
	link := func(r *Reporter, s *storageSender, until func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.Report(ctx, s) }()
		until()
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}

	// Not allowed: storage reports never carry consumers.
	ticks, off := newFakeTicks(), newStorageSender()
	link(&Reporter{Probe: &fakeProbe{}, StorageEvery: stEvery, tick: ticks.tick}, off, func() {
		off.next(t)
		for range 2 {
			ticks.fire(t, stEvery)
			off.next(t)
		}
	})
	if len(off.withConsumers()) != 0 {
		t.Fatal("consumers sent without permission")
	}

	// Allowed: measured once, sent with the next storage report right after the measurement.
	var mu sync.Mutex
	measured := 0
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, MeterEvery: time.Hour,
		Meter: func(context.Context) protocol.SpaceConsumers {
			mu.Lock()
			defer mu.Unlock()
			measured++
			return protocol.SpaceConsumers{Items: []protocol.SpaceConsumer{{Category: protocol.ConsumerSpool, Bytes: 7}}}
		}}
	on := newStorageSender()
	link(r, on, func() {
		for on.next(t).Consumers == nil {
		}
	})
	if c := on.withConsumers()[0]; c.Items[0].Bytes != 7 {
		t.Fatalf("consumers = %+v", c)
	}
	// A reconnect within MeterEvery does not measure again.
	again := newStorageSender()
	link(r, again, func() { again.next(t) })
	mu.Lock()
	defer mu.Unlock()
	if measured != 1 || len(again.withConsumers()) != 0 {
		t.Fatalf("measured %d times, resent %d", measured, len(again.withConsumers()))
	}
}

// Review finding: a scan cut short by the link going down is not restarted on every reconnect.
func TestInterruptedMeasurementIsRetriedOnlyAfterABackoff(t *testing.T) {
	t.Parallel()
	started := make(chan struct{}, 4)
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, MeterEvery: time.Hour,
		Meter: func(ctx context.Context) protocol.SpaceConsumers {
			started <- struct{}{}
			<-ctx.Done() // a long walk the link outlives
			return protocol.SpaceConsumers{}
		}}
	for i := range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- r.Report(ctx, newStorageSender()) }()
		if i == 0 {
			<-started
		} else {
			select {
			case <-started:
				t.Fatal("measurement restarted right after a reconnect")
			case <-time.After(50 * time.Millisecond):
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// chanSender signals every message type it sends.
type chanSender chan string

func (s chanSender) Send(ctx context.Context, typ string, _ any) error {
	select {
	case s <- typ:
	case <-ctx.Done():
	}
	return nil
}

// KIN-87: a slow capability probe (the strict-egress self-test, a CLI that answers --version slowly) does not delay
// the storage report: the Control Plane learns the runner's volumes at once.
func TestSlowCapabilitiesProbeDoesNotDelayStorage(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	s := make(chanSender)
	r := &Reporter{Probe: hungProbe{release: release}, HeartbeatEvery: time.Hour, StorageEvery: time.Hour}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = r.Report(ctx, s) }()
	for {
		select {
		case typ := <-s:
			if typ == protocol.TypeCapabilities {
				t.Fatal("capabilities sent while the probe hung")
			}
			if typ == protocol.TypeStorage {
				return
			}
		case <-time.After(waitLimit):
			t.Fatal("storage waited for the hung capabilities probe")
		}
	}
}

// dropAfterConsumers delivers storage reports and takes the link down right after the one carrying consumers.
type dropAfterConsumers struct {
	storageSender
	cancel context.CancelFunc
}

func (s *dropAfterConsumers) Send(ctx context.Context, typ string, p any) error {
	err := s.storageSender.Send(ctx, typ, p)
	if st, ok := p.(protocol.Storage); ok && typ == protocol.TypeStorage && st.Consumers != nil {
		s.cancel()
	}
	return err
}

// KIN-200: a measurement delivered just before the link went down was put back and sent again on the next link.
func TestDeliveredConsumersAreNotResentAfterTheLinkDrops(t *testing.T) {
	t.Parallel()
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, MeterEvery: time.Hour,
		Meter: func(context.Context) protocol.SpaceConsumers {
			return protocol.SpaceConsumers{Items: []protocol.SpaceConsumer{{Category: protocol.ConsumerSpool, Bytes: 7}}}
		}}
	ctx, cancel := context.WithCancel(t.Context())
	first := &dropAfterConsumers{storageSender: storageSender{sent: make(chan protocol.Storage, 64)}, cancel: cancel}
	if err := r.Report(ctx, first); err != nil {
		t.Fatal(err)
	}
	if len(first.withConsumers()) != 1 {
		t.Fatalf("first link sent consumers %d times", len(first.withConsumers()))
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	again := newStorageSender()
	done := make(chan error, 1)
	go func() { done <- r.Report(ctx, again) }()
	again.next(t)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := len(again.withConsumers()); n != 0 {
		t.Fatalf("delivered consumers resent %d times on the next link", n)
	}
}

// KIN-257: a self-update outcome that appears while the link is up is reported at once: a signal on Recheck re-sends
// the capabilities (no earlier than RecheckGap after the previous report, the Control Plane's throttle).
func TestReporterResendsCapabilitiesOnRecheck(t *testing.T) {
	t.Parallel()
	recheck := make(chan struct{}, 1)
	s := newRecSender()
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, HeartbeatEvery: time.Hour, tick: newFakeTicks().tick,
		Recheck: recheck, RecheckGap: time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Report(ctx, s) }()
	s.await(t, protocol.TypeCapabilities)
	recheck <- struct{}{}
	s.await(t, protocol.TypeCapabilities)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := s.count(protocol.TypeCapabilities); n != 2 {
		t.Fatalf("capabilities sent %d times", n)
	}
}

// KIN-257: the re-send waits out the gap since the previous capabilities report on the link. The clock is fixed and
// the wait is a fake tick, so the test depends on no wall-clock time (KIN-453).
func TestReporterRecheckRespectsTheGap(t *testing.T) {
	t.Parallel()
	const gap = 300 * time.Millisecond
	recheck := make(chan struct{}, 1)
	s := newRecSender()
	ticks := newFakeTicks()
	at := time.Unix(1_700_000_000, 0)
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, HeartbeatEvery: time.Hour, tick: newFakeTicks().tick, timer: ticks.tick,
		Now: func() time.Time { return at }, Recheck: recheck, RecheckGap: gap}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = r.Report(ctx, s) }()
	s.await(t, protocol.TypeCapabilities)
	recheck <- struct{}{}
	// The Reporter waits for exactly the gap, so it cannot re-send before this tick is delivered.
	ticks.fire(t, gap)
	s.await(t, protocol.TypeCapabilities)
}

// KIN-257 review: a signal left from while the link was down is covered by the capabilities sent on connect; it does
// not cause a second report.
func TestReporterDropsAStaleRecheck(t *testing.T) {
	t.Parallel()
	recheck := make(chan struct{}, 1)
	recheck <- struct{}{}
	s := newRecSender()
	r := &Reporter{Probe: &fakeProbe{}, StorageEvery: time.Hour, HeartbeatEvery: time.Hour, tick: newFakeTicks().tick,
		Recheck: recheck, RecheckGap: time.Millisecond}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = r.Report(ctx, s) }()
	s.await(t, protocol.TypeCapabilities)
	time.Sleep(100 * time.Millisecond) // nothing to wait for: proving the absence of a report
	if n := s.count(protocol.TypeCapabilities); n != 1 {
		t.Fatalf("capabilities sent %d times", n)
	}
}
