// Package app reports the AI CLIs' sign-in status to the Control Plane (KIN-281, KB KIN-A-18): runner.cli.status on
// links whose runner.authorized granted protocol.GrantCLIStatus.
package app

import (
	"context"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
)

// DefaultPoll is how often the Source's fingerprint is compared: it only stats a few files, so a new login shows
// within seconds.
const DefaultPoll = 15 * time.Second

// Source checks the CLIs (session adapters/cliagent LoginStatus).
type Source interface {
	// Fingerprint changes when a CLI or a login appears, changes or goes; it is cheap and starts no process.
	Fingerprint() string
	// Inspect asks every CLI now.
	Inspect(ctx context.Context) protocol.CLIStatus
}

// Reporter sends the status when a link opens, when the fingerprint changed and every Every (a change no file shows,
// and the Control Plane's copy expires). The last status is kept across links, so reconnects start no CLI.
type Reporter struct {
	Source Source
	Poll   time.Duration // default DefaultPoll
	Every  time.Duration // default protocol.CLIStatusIntervalSeconds
	Now    func() time.Time
	// Install is the running or last CLI install, sent with every status, and Changed signals that it is to be sent
	// now (KIN-290). Nil: installing is turned off.
	Install func() *protocol.CLIInstallState
	Changed <-chan struct{}

	tick func(d time.Duration) (c <-chan time.Time, stop func()) // tests drive it by hand

	mu   sync.Mutex
	last *protocol.CLIStatus
	fp   string
	at   time.Time
}

var _ connapp.LinkHandler = (*Reporter)(nil)

// authorized is the link's runner.authorized (adapters/controlplane).
type authorized interface {
	Authorized() protocol.Authorized
}

// Serve reports while the link is up. Without the grant (an older Control Plane closes the link on an unknown type)
// it checks and sends nothing.
func (r *Reporter) Serve(ctx context.Context, c connapp.Conn) error {
	a, ok := c.(authorized)
	if !ok || !protocol.Granted(a.Authorized().Capabilities, protocol.GrantCLIStatus) {
		return nil
	}
	ch, stop := startTicker(r.tick, r.Poll)
	defer stop()
	for send := true; ; {
		st, checked := r.status(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if send || checked {
			if r.Install != nil {
				st.Install = r.Install()
			}
			if err := c.Send(ctx, protocol.TypeCLIStatus, st); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
			send = false
		case <-r.Changed:
			send = true
		}
	}
}

// status is the current status; checked reports that the CLIs were asked now. The fingerprint is taken before
// asking, so a login that lands meanwhile is seen at the next poll.
func (r *Reporter) status(ctx context.Context) (st protocol.CLIStatus, checked bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fp, now := r.Source.Fingerprint(), r.now()
	if r.last != nil && fp == r.fp && now.Sub(r.at) < r.every() {
		return *r.last, false
	}
	st = r.Source.Inspect(ctx)
	if ctx.Err() == nil { // an inspection cut short by the link going down says nothing
		r.last, r.fp, r.at = &st, fp, now
	}
	return st, true
}

// Handle takes no Control Plane messages: runner.cli.status is runner → server only.
func (r *Reporter) Handle(context.Context, connapp.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}

func (r *Reporter) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Reporter) every() time.Duration {
	if r.Every > 0 {
		return r.Every
	}
	return protocol.CLIStatusIntervalSeconds * time.Second
}

// startTicker is a ticker every d (default DefaultPoll), or the test's.
func startTicker(test func(time.Duration) (<-chan time.Time, func()), d time.Duration) (<-chan time.Time, func()) {
	if d <= 0 {
		d = DefaultPoll
	}
	if test != nil {
		return test(d)
	}
	t := time.NewTicker(d)
	return t.C, t.Stop
}
