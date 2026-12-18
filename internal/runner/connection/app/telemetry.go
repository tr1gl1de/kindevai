package app

import (
	"context"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Sender sends one message on an authorized link (KIN-20 telemetry). It is safe to call concurrently with Wait.
type Sender interface {
	Send(ctx context.Context, typ string, payload any) error
}

// Prober describes this machine: capabilities (OS/arch, CLIs found and their versions) and storage metrics.
type Prober interface {
	Capabilities(ctx context.Context) protocol.Capabilities
	Storage(ctx context.Context) protocol.Storage
}

// Reporter sends the runner's telemetry over an authorized link: a heartbeat at once and every HeartbeatEvery;
// capabilities once and storage at once and every StorageEvery. Probes run apart from the heartbeat and from each
// other, so a slow or hung probe (a stale /mnt/c, a CLI that does not answer --version, the strict-egress
// self-test) never delays heartbeats, the other report or stopping (KIN-87).
type Reporter struct {
	Probe          Prober
	HeartbeatEvery time.Duration // default protocol.HeartbeatIntervalSeconds
	StorageEvery   time.Duration // default protocol.StorageIntervalSeconds
	Now            func() time.Time
	// Meter measures space consumers (KIN-55); nil unless the operator allowed it (--measure-space). It runs at
	// most every MeterEvery (default 6 h) across reconnects, and its result rides on the next runner.storage.
	Meter      func(ctx context.Context) protocol.SpaceConsumers
	MeterEvery time.Duration
	// Usage is the AI CLIs' limit windows and their version (KIN-141): sent on the link's first heartbeat and
	// whenever the version changed. Nil: never sent.
	Usage func() ([]protocol.UsageSnapshot, uint64)
	// Recheck asks for a fresh capabilities report on the link (KIN-257: a self-update outcome appeared); it is sent
	// no earlier than RecheckGap (default DefaultRecheckGap) after the previous one. Nil: capabilities once per link.
	Recheck    <-chan struct{}
	RecheckGap time.Duration

	// tick starts a ticker (default time.NewTicker); tests inject one they drive by hand (KIN-200).
	tick func(d time.Duration) (c <-chan time.Time, stop func())
	// timer starts a one-shot timer (default time.NewTimer); tests inject one they fire by hand (KIN-453).
	timer func(d time.Duration) (c <-chan time.Time, stop func())

	mu      sync.Mutex
	nextAt  time.Time // when the meter may run next; zero: at once
	pending *protocol.SpaceConsumers
}

// MeterRetry is the wait after a measurement cut short by the link going down, so a flapping link does not
// restart a full scan on every reconnect.
const MeterRetry = 30 * time.Minute

// DefaultRecheckGap is the least time between two capabilities reports on a link: the Control Plane drops a report
// sooner than 30 s after the previous one (measured on its side: a margin for the network).
const DefaultRecheckGap = 40 * time.Second

// DefaultMeterEvery is how often space consumers are measured when allowed.
const DefaultMeterEvery = 6 * time.Hour

// Report runs until ctx ends (nil) or a send fails (the link is gone; Wait reports why). It returns promptly on
// cancellation even while a probe is still running.
func (r *Reporter) Report(ctx context.Context, s Sender) error {
	hbEvery, now := r.HeartbeatEvery, r.Now
	if hbEvery <= 0 {
		hbEvery = protocol.HeartbeatIntervalSeconds * time.Second
	}
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var sentUsage uint64 // the usage version this link has
	beat := func() error {
		hb := protocol.Heartbeat{SentAt: now().UTC().Format(time.RFC3339)}
		var version uint64
		if r.Usage != nil {
			var u []protocol.UsageSnapshot
			if u, version = r.Usage(); version != sentUsage {
				hb.Usage = u
			}
		}
		if err := s.Send(ctx, protocol.TypeHeartbeat, hb); err != nil {
			if ctx.Err() == nil {
				return err
			}
			return nil
		}
		sentUsage = version
		return nil
	}
	if err := beat(); err != nil { // liveness first, before any probe
		return err
	}
	probeErr, running := make(chan error, 2), 2
	go func() { probeErr <- r.capabilities(ctx, s) }()
	go func() { probeErr <- r.storage(ctx, s) }()
	hb, stopHB := r.ticker(hbEvery)
	defer stopHB()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-probeErr:
			if err != nil {
				return err
			}
			if running--; running == 0 {
				probeErr = nil // both probes finished (capabilities sent, storage stopped by ctx); keep beating
			}
		case <-hb:
			if err := beat(); err != nil {
				return err
			}
		}
	}
}

// ticker starts the ticker for one periodic report.
func (r *Reporter) ticker(d time.Duration) (<-chan time.Time, func()) {
	if r.tick != nil {
		return r.tick(d)
	}
	t := time.NewTicker(d)
	return t.C, t.Stop
}

var _ LinkHandler = (*Reporter)(nil)

// Serve runs Report on every authorized link (LinkHandler).
func (r *Reporter) Serve(ctx context.Context, c Conn) error { return r.Report(ctx, c) }

// Handle takes no Control Plane messages: telemetry is runner → server only.
func (r *Reporter) Handle(context.Context, Conn, protocol.Envelope) (bool, error) { return false, nil }

// sendProbe runs probe in its own goroutine, so cancellation is never blocked, and sends its result. delivered
// tells whether the Sender took the report, even if the link went down right after (KIN-200).
func sendProbe(ctx context.Context, s Sender, typ string, probe func() any) (delivered bool, err error) {
	res := make(chan any, 1)
	go func() { res <- probe() }()
	select {
	case <-ctx.Done():
		return false, nil
	case payload := <-res:
		if err := s.Send(ctx, typ, payload); err != nil {
			if ctx.Err() == nil {
				return false, err
			}
			return false, nil
		}
		return true, nil
	}
}

// timerFor is the one-shot counterpart of ticker.
func (r *Reporter) timerFor(d time.Duration) (<-chan time.Time, func()) {
	if r.timer != nil {
		return r.timer(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

// capabilities sends the capabilities once per link, and again on every Recheck signal (after the gap).
func (r *Reporter) capabilities(ctx context.Context, s Sender) error {
	select { // a signal from while the link was down: the report below carries that outcome
	case <-r.Recheck:
	default:
	}
	for {
		sent, err := sendProbe(ctx, s, protocol.TypeCapabilities, func() any { return r.Probe.Capabilities(ctx) })
		if err != nil || !sent || r.Recheck == nil {
			return err
		}
		now := r.Now
		if now == nil {
			now = time.Now
		}
		at := now()
		select {
		case <-ctx.Done():
			return nil
		case <-r.Recheck:
		}
		gap := r.RecheckGap
		if gap <= 0 {
			gap = DefaultRecheckGap
		}
		c, stop := r.timerFor(at.Add(gap).Sub(now())) // the rest of the gap
		select {
		case <-ctx.Done():
			stop()
			return nil
		case <-c:
			stop()
		}
	}
}

// storage sends storage at once, every StorageEvery and whenever the meter finished a measurement.
func (r *Reporter) storage(ctx context.Context, s Sender) error {
	stEvery := r.StorageEvery
	if stEvery <= 0 {
		stEvery = protocol.StorageIntervalSeconds * time.Second
	}
	st, stopST := r.ticker(stEvery)
	defer stopST()
	measured := make(chan struct{}, 1)
	if r.Meter != nil {
		go r.meter(ctx, measured)
	}
	for {
		c := r.take()
		delivered, err := sendProbe(ctx, s, protocol.TypeStorage, func() any { s := r.Probe.Storage(ctx); s.Consumers = c; return s })
		if !delivered {
			r.putBack(c) // the next link sends it
		}
		if err != nil || ctx.Err() != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-st:
		case <-measured:
		}
	}
}

// meter measures when due (MeterEvery after the last complete measurement, MeterRetry after an interrupted one)
// and signals measured.
func (r *Reporter) meter(ctx context.Context, measured chan<- struct{}) {
	every := r.MeterEvery
	if every <= 0 {
		every = DefaultMeterEvery
	}
	now := r.Now
	if now == nil {
		now = time.Now
	}
	for {
		r.mu.Lock()
		wait := time.Duration(0)
		if !r.nextAt.IsZero() {
			wait = r.nextAt.Sub(now())
		}
		r.mu.Unlock()
		if wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
		r.mu.Lock()
		r.nextAt = now().Add(MeterRetry)
		r.mu.Unlock()
		c := r.Meter(ctx)
		if ctx.Err() != nil {
			return // cut short by the link going down: retried after MeterRetry
		}
		r.mu.Lock()
		r.nextAt, r.pending = now().Add(every), &c
		r.mu.Unlock()
		select {
		case measured <- struct{}{}:
		default:
		}
	}
}

// take returns the measurement waiting to be sent, if any.
func (r *Reporter) take() *protocol.SpaceConsumers {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.pending
	r.pending = nil
	return c
}

// putBack keeps an undelivered measurement unless a newer one arrived meanwhile.
func (r *Reporter) putBack(c *protocol.SpaceConsumers) {
	if c == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pending == nil {
		r.pending = c
	}
}
