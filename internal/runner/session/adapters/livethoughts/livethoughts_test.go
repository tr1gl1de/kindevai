package livethoughts

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
)

type conn struct {
	connapp.Conn
	grants []string
	sent   chan string
}

func (c *conn) Authorized() protocol.Authorized { return protocol.Authorized{Capabilities: c.grants} }
func (c *conn) Send(_ context.Context, typ string, _ any) error {
	c.sent <- typ
	return nil
}

type source struct {
	want  atomic.Bool
	taken atomic.Int64
}

func (s *source) Want(on bool) { s.want.Store(on) }
func (s *source) Announce()    {}
func (s *source) Take() []protocol.Thinking {
	s.taken.Add(1)
	return []protocol.Thinking{{Step: "s", Fence: 1}}
}

// AC 3: an older Control Plane grants nothing: nothing is sent and the CLIs are not asked.
func TestWithoutTheGrantNothingIsSent(t *testing.T) {
	t.Parallel()
	s := &source{}
	s.want.Store(true)
	l := &Link{Source: s, Every: time.Millisecond}
	if err := l.Serve(t.Context(), &conn{grants: []string{protocol.GrantMetrics}}); err != nil || s.want.Load() || s.taken.Load() != 0 {
		t.Fatalf("err %v, wanted %v, taken %d", err, s.want.Load(), s.taken.Load())
	}
}

func TestSendsOnlyWhileNoEventsWait(t *testing.T) {
	t.Parallel()
	s := &source{}
	var busy atomic.Bool
	busy.Store(true)
	checked := make(chan struct{}, 100)
	l := &Link{Source: s, Every: time.Millisecond, Busy: func() bool {
		select {
		case checked <- struct{}{}:
		default:
		}
		return busy.Load()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	c := &conn{grants: []string{protocol.GrantThinking}, sent: make(chan string)}
	done := make(chan error, 1)
	go func() { done <- l.Serve(ctx, c) }()
	for range 3 {
		<-checked
	}
	if !s.want.Load() || s.taken.Load() != 0 {
		t.Fatalf("wanted %v, taken %d while events wait", s.want.Load(), s.taken.Load())
	}
	busy.Store(false)
	if typ := <-c.sent; typ != protocol.TypeThinking {
		t.Fatalf("sent %s", typ)
	}
	cancel()
	for {
		select {
		case <-c.sent:
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			return
		}
	}
}
