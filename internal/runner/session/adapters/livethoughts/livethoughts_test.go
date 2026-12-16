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
	want, answers atomic.Bool
	taken         atomic.Int64
	answered      atomic.Int64
}

func (s *source) Want(on bool)        { s.want.Store(on) }
func (s *source) WantAnswers(on bool) { s.answers.Store(on) }
func (s *source) TakeAnswers() []protocol.Answer {
	s.answered.Add(1)
	return []protocol.Answer{{Step: "chat-1", Fence: 1}}
}
func (s *source) Announce() {}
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

// KIN-420: answers have their own grant: with it alone answers are sent and thinking is not taken; with thinking alone
// no answer is.
func TestAnswersAndThinkingHaveTheirOwnGrants(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		grant             string
		thinking, answers bool
		typ               string
	}{
		{protocol.GrantAnswer, false, true, protocol.TypeAnswer},
		{protocol.GrantThinking, true, false, protocol.TypeThinking},
	} {
		s := &source{}
		ctx, cancel := context.WithCancel(t.Context())
		cn := &conn{grants: []string{c.grant}, sent: make(chan string, 64)}
		done := make(chan error, 1)
		go func() { done <- (&Link{Source: s, Every: time.Millisecond}).Serve(ctx, cn) }()
		for range 3 {
			if typ := <-cn.sent; typ != c.typ {
				t.Fatalf("%s: sent %s", c.grant, typ)
			}
		}
		cancel()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if s.want.Load() != c.thinking || s.answers.Load() != c.answers || (s.taken.Load() > 0) != c.thinking ||
			(s.answered.Load() > 0) != c.answers {
			t.Fatalf("%s: want %v/%v, taken %d/%d", c.grant, s.want.Load(), s.answers.Load(), s.taken.Load(), s.answered.Load())
		}
	}
}
