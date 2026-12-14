// Package link connects the workload manager (KIN-213) to the Control Plane link: it sends runner.workloads.status
// after every change and every minute, answers workloads.action logs, and pairs workloads.token.request and
// workloads.labels.request with their answers by request id. All of it only on a link whose runner.authorized
// granted "workloads" (a Control Plane without it closes the connection on these types).
package link

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
)

// Defaults.
const (
	DefaultEvery   = time.Minute
	DefaultTimeout = 30 * time.Second
)

// Statuses is the manager's side (app.Manager).
type Statuses interface {
	Status(ctx context.Context) (protocol.WorkloadsStatus, app.Sent)
	Delivered(app.Sent)
	Changed() <-chan struct{}
}

type authorized interface {
	Authorized() protocol.Authorized
}

// Link is a connapp.LinkHandler and the manager's app.ControlPlane.
type Link struct {
	Status  Statuses
	Every   time.Duration // periodic status (default DefaultEvery)
	Timeout time.Duration // a request's answer (default DefaultTimeout)

	mu      sync.Mutex
	conn    connapp.Conn
	waiting map[string]chan json.RawMessage
}

var (
	_ connapp.LinkHandler = (*Link)(nil)
	_ app.ControlPlane    = (*Link)(nil)
)

// Serve sends the status while the link is up.
func (l *Link) Serve(ctx context.Context, c connapp.Conn) error {
	a, ok := c.(authorized)
	if !ok || !protocol.Granted(a.Authorized().Capabilities, protocol.GrantWorkloads) {
		return nil
	}
	l.mu.Lock()
	l.conn = c
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		if l.conn == c {
			l.conn = nil
		}
		l.mu.Unlock()
	}()
	every := l.Every
	if every <= 0 {
		every = DefaultEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s, sent := l.Status.Status(ctx)
		if err := s.Validate(); err != nil {
			return fmt.Errorf("workloads status: %w", err) // a bug: never send what the Control Plane must refuse
		}
		if err := c.Send(ctx, protocol.TypeWorkloadsStatus, s); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		l.Status.Delivered(sent)
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		case <-l.Status.Changed():
		}
	}
}

// Handle takes workloads.token and workloads.labels.result. An answer nobody waits for (late, after a timeout or a
// reconnect) is dropped; an invalid one is a protocol error.
func (l *Link) Handle(_ context.Context, _ connapp.Conn, env protocol.Envelope) (bool, error) {
	var id string
	switch env.Type {
	case protocol.TypeWorkloadsToken:
		var t protocol.WorkloadsToken
		if err := json.Unmarshal(env.Payload, &t); err != nil || t.Validate() != nil {
			return true, fmt.Errorf("invalid %s", env.Type)
		}
		id = t.RequestID
	case protocol.TypeWorkloadsLabelsResult:
		var r protocol.WorkloadsLabelsResult
		if err := json.Unmarshal(env.Payload, &r); err != nil || r.Validate() != nil {
			return true, fmt.Errorf("invalid %s", env.Type)
		}
		id = r.RequestID
	default:
		return false, nil
	}
	l.mu.Lock()
	ch, ok := l.waiting[id]
	delete(l.waiting, id)
	l.mu.Unlock()
	if ok {
		ch <- env.Payload // buffered: never blocks
	}
	return true, nil
}

func newID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// request sends typ with a fresh request id and waits for the answer.
func (l *Link) request(ctx context.Context, typ string, payload func(id string) any) (json.RawMessage, error) {
	id := newID()
	ch := make(chan json.RawMessage, 1)
	l.mu.Lock()
	c := l.conn
	if c != nil {
		if l.waiting == nil {
			l.waiting = map[string]chan json.RawMessage{}
		}
		l.waiting[id] = ch
	}
	l.mu.Unlock()
	if c == nil {
		return nil, app.ErrUnavailable
	}
	defer func() {
		l.mu.Lock()
		delete(l.waiting, id)
		l.mu.Unlock()
	}()
	timeout := l.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := c.Send(ctx, typ, payload(id)); err != nil {
		return nil, fmt.Errorf("%w: %w", app.ErrUnavailable, err)
	}
	select {
	case p := <-ch:
		return p, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: no answer to %s", app.ErrUnavailable, typ)
	}
}

// Token implements app.ControlPlane.
func (l *Link) Token(ctx context.Context, runnerID, kind string) (protocol.WorkloadsToken, error) {
	p, err := l.request(ctx, protocol.TypeWorkloadsTokenRequest, func(id string) any {
		return protocol.WorkloadsTokenRequest{RequestID: id, RunnerID: runnerID, Kind: kind}
	})
	if err != nil {
		return protocol.WorkloadsToken{}, err
	}
	var t protocol.WorkloadsToken
	if err := json.Unmarshal(p, &t); err != nil {
		return protocol.WorkloadsToken{}, err
	}
	if t.Token == "" {
		return protocol.WorkloadsToken{}, &app.CodeError{Code: t.Code}
	}
	return t, nil
}

// Labels implements app.ControlPlane.
func (l *Link) Labels(ctx context.Context, runnerID, op string) error {
	p, err := l.request(ctx, protocol.TypeWorkloadsLabelsRequest, func(id string) any {
		return protocol.WorkloadsLabelsRequest{RequestID: id, RunnerID: runnerID, Op: op}
	})
	if err != nil {
		return err
	}
	var r protocol.WorkloadsLabelsResult
	if err := json.Unmarshal(p, &r); err != nil {
		return err
	}
	if !r.OK {
		return &app.CodeError{Code: r.Code}
	}
	return nil
}

// Logs implements app.ControlPlane.
func (l *Link) Logs(ctx context.Context, lg protocol.WorkloadsLogs) error {
	if err := lg.Validate(); err != nil {
		return err
	}
	l.mu.Lock()
	c := l.conn
	l.mu.Unlock()
	if c == nil {
		return app.ErrUnavailable
	}
	return c.Send(ctx, protocol.TypeWorkloadsLogs, lg)
}
