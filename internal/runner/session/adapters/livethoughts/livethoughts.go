// Package livethoughts sends the running attempts' thinking over the runner's link (KIN-371): best effort, beside the
// durable event channel and always behind it.
package livethoughts

import (
	"context"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
)

const (
	defaultEvery = time.Second
	// share: sending takes at most about this part of the link's time, so a slow link carries the real events.
	share = 10
)

// Source is session/app.Thoughts.
type Source interface {
	Want(on bool)
	Announce()
	Take() []protocol.Thinking
}

// Link is the link handler.
type Link struct {
	Source Source
	// Busy reports real events waiting for the link: nothing is sent meanwhile. Nil: never.
	Busy  func() bool
	Every time.Duration // default 1 s
}

var _ connapp.LinkHandler = (*Link)(nil)

// Serve sends while the link is up, only with the grant: an older Control Plane closes the link on an unknown type.
func (l *Link) Serve(ctx context.Context, c connapp.Conn) error {
	a, ok := c.(interface{ Authorized() protocol.Authorized })
	granted := ok && protocol.Granted(a.Authorized().Capabilities, protocol.GrantThinking)
	l.Source.Want(granted)
	if !granted {
		return nil
	}
	l.Source.Announce()
	every := l.Every
	if every <= 0 {
		every = defaultEvery
	}
	t := time.NewTimer(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		start := time.Now()
		if l.Busy == nil || !l.Busy() {
			for _, m := range l.Source.Take() {
				if err := c.Send(ctx, protocol.TypeThinking, m); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return err
				}
			}
		}
		t.Reset(max(every, share*time.Since(start)))
	}
}

// Handle takes no messages.
func (l *Link) Handle(context.Context, connapp.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}

// BusySpool reports more than a few events of the spool not acknowledged yet.
func BusySpool(s connapp.Spool) func() bool {
	const few = 16
	return func() bool { st := s.State(); return st.Last-st.Acked > few }
}
