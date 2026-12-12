package link

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
)

type sent struct {
	typ     string
	payload any
}

type fakeConn struct {
	auth protocol.Authorized
	out  chan sent
}

func newConn(grants ...string) *fakeConn {
	return &fakeConn{auth: protocol.Authorized{Capabilities: grants}, out: make(chan sent, 16)}
}

func (f *fakeConn) Wait(ctx context.Context) error                            { <-ctx.Done(); return nil }
func (f *fakeConn) SetHandler(func(context.Context, protocol.Envelope) error) {}
func (f *fakeConn) Authorized() protocol.Authorized                           { return f.auth }
func (f *fakeConn) Send(_ context.Context, typ string, p any) error {
	f.out <- sent{typ, p}
	return nil
}

func (f *fakeConn) next(t *testing.T) sent {
	t.Helper()
	select {
	case s := <-f.out:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("nothing sent")
	}
	return sent{}
}

type fakeStatus struct {
	mu        sync.Mutex
	changed   chan struct{}
	delivered int
}

func (f *fakeStatus) Status(context.Context) (protocol.WorkloadsStatus, app.Sent) {
	return protocol.WorkloadsStatus{Generation: 3, Runners: []protocol.WorkloadRunnerStatus{}}, app.Sent{}
}
func (f *fakeStatus) Delivered(app.Sent) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered++
}
func (f *fakeStatus) Changed() <-chan struct{} { return f.changed }

func serve(t *testing.T, l *Link, c *fakeConn) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { _ = l.Serve(ctx, c); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestNoStatusWithoutTheGrant(t *testing.T) {
	t.Parallel()
	l := &Link{Status: &fakeStatus{changed: make(chan struct{})}}
	c := newConn(protocol.GrantMetrics)
	if err := l.Serve(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if len(c.out) != 0 {
		t.Fatal("sent workloads messages without the grant")
	}
	if _, err := l.Token(t.Context(), "r1", protocol.TokenRegistration); !errors.Is(err, app.ErrUnavailable) {
		t.Fatalf("token without a link: %v", err)
	}
}

func TestStatusOnLinkAndOnChange(t *testing.T) {
	t.Parallel()
	st := &fakeStatus{changed: make(chan struct{}, 1)}
	l := &Link{Status: st}
	c := newConn(protocol.GrantWorkloads)
	serve(t, l, c)
	if s := c.next(t); s.typ != protocol.TypeWorkloadsStatus || s.payload.(protocol.WorkloadsStatus).Generation != 3 {
		t.Fatalf("first = %+v", s)
	}
	st.changed <- struct{}{}
	if s := c.next(t); s.typ != protocol.TypeWorkloadsStatus {
		t.Fatalf("on change = %+v", s)
	}
}

// answer waits for the request on c and answers it through Handle.
func answer(t *testing.T, l *Link, c *fakeConn, reply func(id string) (string, any)) {
	t.Helper()
	go func() {
		for s := range c.out {
			var id string
			switch p := s.payload.(type) {
			case protocol.WorkloadsTokenRequest:
				id = p.RequestID
			case protocol.WorkloadsLabelsRequest:
				id = p.RequestID
			default:
				continue
			}
			typ, body := reply(id)
			b, _ := json.Marshal(body)
			if _, err := l.Handle(context.Background(), c, protocol.Envelope{Type: typ, Payload: b}); err != nil {
				t.Errorf("handle: %v", err)
			}
			return
		}
	}()
}

func TestTokenRequestAndAnswer(t *testing.T) {
	t.Parallel()
	l := &Link{Status: &fakeStatus{changed: make(chan struct{})}}
	c := newConn(protocol.GrantWorkloads)
	serve(t, l, c)
	c.next(t) // status
	answer(t, l, c, func(id string) (string, any) {
		return protocol.TypeWorkloadsToken, protocol.WorkloadsToken{RequestID: id, Token: "AAA", ExpiresAt: 9}
	})
	tok, err := l.Token(t.Context(), "r1", protocol.TokenRegistration)
	if err != nil || tok.Token != "AAA" {
		t.Fatalf("token = %v %v", tok, err)
	}
	answer(t, l, c, func(id string) (string, any) {
		return protocol.TypeWorkloadsLabelsResult, protocol.WorkloadsLabelsResult{RequestID: id, Code: protocol.LabelsCodeRunnerNotFound}
	})
	err = l.Labels(t.Context(), "r1", protocol.LabelsRemove)
	if ce, ok := errors.AsType[*app.CodeError](err); !ok || ce.Code != protocol.LabelsCodeRunnerNotFound {
		t.Fatalf("labels err = %v", err)
	}
}

func TestLateAndInvalidAnswers(t *testing.T) {
	t.Parallel()
	l := &Link{Status: &fakeStatus{changed: make(chan struct{})}, Timeout: 20 * time.Millisecond}
	c := newConn(protocol.GrantWorkloads)
	serve(t, l, c)
	c.next(t)
	if _, err := l.Token(t.Context(), "r1", protocol.TokenRegistration); !errors.Is(err, app.ErrUnavailable) {
		t.Fatalf("no answer: %v", err)
	}
	late, _ := json.Marshal(protocol.WorkloadsToken{RequestID: "old", Token: "x", ExpiresAt: 1})
	if ok, err := l.Handle(t.Context(), c, protocol.Envelope{Type: protocol.TypeWorkloadsToken, Payload: late}); !ok || err != nil {
		t.Fatalf("late answer: %v %v", ok, err)
	}
	bad, _ := json.Marshal(protocol.WorkloadsLabelsResult{RequestID: "x", OK: true, Code: "nope"})
	if _, err := l.Handle(t.Context(), c, protocol.Envelope{Type: protocol.TypeWorkloadsLabelsResult, Payload: bad}); err == nil {
		t.Fatal("invalid answer accepted")
	}
	if ok, _ := l.Handle(t.Context(), c, protocol.Envelope{Type: "runner.other"}); ok {
		t.Fatal("took a foreign type")
	}
}
