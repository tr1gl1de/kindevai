// Package app is the Control Plane's broker for the runner terminal (KIN-139, KB KIN-A-29 §3): it relays an
// Owner's terminal session between the browser (adapters/httpapi) and the runner's existing WSS link, signs the
// per-session grant, enforces the limits (1 per runner, 2 per Owner, idle 15 min, max 60 min) and reports every
// session to the audit log and the Alert Center.
//
// Security boundary: the only way to start a session is Broker.Open, and the only caller of Broker.Open is the
// terminal HTTP handler behind the Owner check and a fresh step-up. No workflow, outbox, agent or plan-chat code
// imports this package (isolation_test.go), and runner messages can never open anything: terminal.output and
// terminal.exit only reach sessions already open on the same connection.
package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

// Link is a runner's live, authorized WSS connection (the gateway's session).
type Link struct {
	RunnerID   string
	Connection string // runner.authorized's sessionId; grants are bound to it
	Send       func(ctx context.Context, typ string, payload any) error
}

// Client is the browser end of a session (adapters/httpapi). Its methods bound their own writes. Opened is called
// once, before anything else reaches the client and before the runner is asked to start the shell.
type Client interface {
	Opened(ctx context.Context, s domain.Session, recording bool) error
	Output(ctx context.Context, data []byte) error
	Warn(ctx context.Context, reason string, left time.Duration) error
	Exit(ctx context.Context, reason string, code int)
}

// Recorder starts a session's recording (adapters/recording); nil turns recording off.
type Recorder interface {
	Start(runnerID, sessionID string, cols, rows int, at time.Time) (Recording, error)
}

// Recording receives the session's output (never its input).
type Recording interface {
	Write(at time.Time, data []byte)
	Close() error
}

// Runners answers whether a runner is approved (domain.ErrNotFound when it does not exist).
type Runners interface {
	Approved(ctx context.Context, runnerID string) (bool, error)
}

// Events records a session's start and end (audit, alert): see AuditEvents.
type Events interface {
	Opened(ctx context.Context, s domain.Session, recording bool) error
	Closed(ctx context.Context, s domain.Session, reason string, code int, at time.Time) error
}

// OpenRequest is an Owner's request for a session.
type OpenRequest struct {
	Actor      auth.Principal
	RunnerID   string
	ClientIP   string
	Cols, Rows int
}

// ErrClosed: the session has ended.
var ErrClosed = errors.New("terminal session closed")

// ErrStopping: the Control Plane is shutting down.
var ErrStopping = errors.New("the control plane is stopping")

// Broker relays terminal sessions. Run must be running for the limits to be enforced.
type Broker struct {
	Key      ed25519.PrivateKey
	Runners  Runners
	Events   Events
	Recorder Recorder
	Limits   domain.Limits
	Now      func() time.Time
	NewID    func() string
	Tick     time.Duration // how often limits are checked (default 1s)
	Logger   *slog.Logger

	once     sync.Once
	mu       sync.Mutex
	links    map[string]*link    // by runner id
	sessions map[string]*session // by session id
	caps     map[string]bool     // capabilities.terminal that arrived before its connection's Attach
	stopping bool
	wg       sync.WaitGroup // session writers
}

type link struct {
	Link
	terminal bool // the runner advertised capabilities.terminal on this connection
}

func (b *Broker) init() {
	b.once.Do(func() {
		b.links, b.sessions, b.caps = map[string]*link{}, map[string]*session{}, map[string]bool{}
		if b.Now == nil {
			b.Now = time.Now
		}
		if b.Logger == nil {
			b.Logger = slog.New(slog.DiscardHandler)
		}
		if b.Limits == (domain.Limits{}) {
			b.Limits = domain.DefaultLimits()
		}
		if b.Tick <= 0 {
			b.Tick = time.Second
		}
	})
}

// Attach registers a runner's link for its lifetime (a gateway session feature): it blocks until ctx ends, then
// ends every session that lived on that connection.
func (b *Broker) Attach(ctx context.Context, l Link) {
	b.init()
	b.mu.Lock()
	// The gateway starts Attach and dispatches messages concurrently: a capabilities message may have come first.
	b.links[l.RunnerID] = &link{Link: l, terminal: b.caps[l.Connection]}
	delete(b.caps, l.Connection)
	b.mu.Unlock()
	<-ctx.Done()
	b.mu.Lock()
	if cur := b.links[l.RunnerID]; cur != nil && cur.Connection == l.Connection {
		delete(b.links, l.RunnerID)
	}
	var gone []*session
	for _, s := range b.sessions {
		if s.link.Connection == l.Connection {
			gone = append(gone, s)
		}
	}
	b.mu.Unlock()
	for _, s := range gone {
		s.end(domain.ReasonLinkLost, -1, false)
	}
}

// SetTerminal records the runner's capabilities.terminal for its current connection (KIN-138: informational; the
// runner refuses terminal.open on its own when its flag is off).
func (b *Broker) SetTerminal(runnerID, connection string, on bool) {
	b.init()
	b.mu.Lock()
	defer b.mu.Unlock()
	if l := b.links[runnerID]; l != nil && l.Connection == connection {
		l.terminal = on
		return
	}
	if len(b.caps) < maxPendingCaps { // its Attach has not run yet
		b.caps[connection] = on
	}
}

func (b *Broker) open() []domain.Session {
	out := make([]domain.Session, 0, len(b.sessions))
	for _, s := range b.sessions {
		out = append(out, s.Session)
	}
	return out
}

// maxPendingCaps bounds capabilities waiting for their connection's Attach.
const maxPendingCaps = 1024

// Precheck answers whether actor could open a session on runnerID now: Owner, approved, online, terminal enabled
// and within the limits. The HTTP handler calls it before the step-up, so a refusal does not burn the grant.
func (b *Broker) Precheck(ctx context.Context, actor auth.Principal, runnerID string) error {
	b.init()
	if !actor.Owner {
		return domain.ErrForbidden
	}
	if err := b.approved(ctx, runnerID); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	_, err := b.admit(actor, runnerID)
	return err
}

func (b *Broker) approved(ctx context.Context, runnerID string) error {
	ok, err := b.Runners.Approved(ctx, runnerID)
	switch {
	case errors.Is(err, domain.ErrNotFound) || (err == nil && !ok):
		return domain.ErrNotFound
	case err != nil:
		return fmt.Errorf("loading runner: %w", err)
	}
	return nil
}

// admit is Precheck's in-memory part; b.mu is held.
func (b *Broker) admit(actor auth.Principal, runnerID string) (*link, error) {
	l := b.links[runnerID]
	switch {
	case l == nil:
		return nil, domain.ErrOffline
	case !l.terminal:
		return nil, domain.ErrUnavailable
	}
	return l, domain.Admit(b.open(), runnerID, actor.UserID, b.Limits)
}

// Open starts a session for req and relays it to client until it ends. The caller (the HTTP handler) has checked
// the step-up; Open checks the Owner and the limits again atomically.
func (b *Broker) Open(ctx context.Context, req OpenRequest, client Client) (*Handle, error) {
	b.init()
	if !req.Actor.Owner {
		return nil, domain.ErrForbidden
	}
	if !domain.ValidSize(req.Cols, req.Rows) {
		return nil, domain.ErrInvalidSize
	}
	if err := b.approved(ctx, req.RunnerID); err != nil {
		return nil, err
	}
	now := b.Now()
	b.mu.Lock()
	if b.stopping {
		b.mu.Unlock()
		return nil, ErrStopping
	}
	l, err := b.admit(req.Actor, req.RunnerID)
	if err != nil {
		b.mu.Unlock()
		return nil, err
	}
	id := b.NewID()
	grant, err := protocol.SignTerminalGrant(b.Key, protocol.TerminalGrantFields{RunnerID: req.RunnerID,
		Connection: l.Connection, Session: id, User: req.Actor.Login, ExpiresAt: now.Add(b.Limits.Max).Unix()})
	if err != nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("signing the terminal grant: %w", err)
	}
	s := &session{b: b, Session: domain.Session{ID: id, RunnerID: req.RunnerID, Connection: l.Connection,
		UserID: req.Actor.UserID, Login: req.Actor.Login, ClientIP: req.ClientIP, Cols: req.Cols, Rows: req.Rows,
		OpenedAt: now, LastInput: now}, grant: grant, link: l.Link, client: client,
		wake: make(chan struct{}, 1), done: make(chan struct{}), finished: make(chan struct{})}
	b.sessions[id] = s // reserves the slot
	b.wg.Add(1)        // under b.mu, so Run's Wait cannot miss it
	b.mu.Unlock()
	release := func() {
		b.mu.Lock()
		delete(b.sessions, id)
		b.mu.Unlock()
		b.wg.Done()
	}

	if b.Recorder != nil {
		// Recording was asked for: a session that cannot be recorded is not opened (fail closed).
		rec, err := b.Recorder.Start(req.RunnerID, id, req.Cols, req.Rows, now)
		if err != nil {
			release()
			b.Logger.Error("terminal recording could not start", "runner", req.RunnerID, "session", id, "err", err)
			return nil, fmt.Errorf("%w: %w", domain.ErrRecording, err)
		}
		s.rec = rec
	}
	if err := b.Events.Opened(ctx, s.snapshot(), s.rec != nil); err != nil {
		release()
		if s.rec != nil {
			_ = s.rec.Close()
		}
		return nil, fmt.Errorf("recording the terminal session: %w", err)
	}
	if err := client.Opened(ctx, s.snapshot(), s.rec != nil); err != nil {
		s.end(domain.ReasonClientGone, -1, false)
	}
	go s.run(context.WithoutCancel(ctx)) // the session outlives the request that opened it
	if s.ended() {
		return nil, ErrClosed
	}
	if err := l.Send(ctx, protocol.TypeTerminalOpen, protocol.TerminalOpen{Session: id, Grant: grant,
		Cols: req.Cols, Rows: req.Rows}); err != nil {
		s.end(domain.ReasonFailed, -1, false)
		return nil, fmt.Errorf("sending terminal.open: %w", err)
	}
	b.Logger.Info("terminal session opened", "runner", req.RunnerID, "session", id, "user", req.Actor.Login,
		"client", req.ClientIP)
	return &Handle{s: s}, nil
}

// HandleOutput takes a runner's terminal.output. Output for no session open on that very connection is ignored.
func (b *Broker) HandleOutput(l Link, out protocol.TerminalOutput) {
	b.init()
	s := b.find(l, out.Session)
	if s == nil {
		return
	}
	s.output(out)
}

// HandleExit takes a runner's terminal.exit (the shell ended, or the runner refused the session).
func (b *Broker) HandleExit(l Link, e protocol.TerminalExit) {
	b.init()
	if s := b.find(l, e.Session); s != nil {
		reason := e.Reason
		if !slices.Contains(runnerReasons, reason) {
			reason = domain.ReasonFailed
		}
		s.end(reason, e.Code, false)
	}
}

// runnerReasons are the terminal.exit reasons a runner may report; anything else is logged as failed.
var runnerReasons = []string{protocol.TerminalExited, protocol.TerminalClosed, protocol.TerminalIdle,
	protocol.TerminalMaxDuration, protocol.TerminalDisabled, protocol.TerminalRefused, protocol.TerminalBusy,
	protocol.TerminalFailed}

func (b *Broker) find(l Link, id string) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[id]
	if s == nil || s.RunnerID != l.RunnerID || s.link.Connection != l.Connection {
		return nil
	}
	return s
}

// List returns the sessions open on runnerID (Owner only), oldest first.
func (b *Broker) List(actor auth.Principal, runnerID string) ([]domain.Session, error) {
	b.init()
	if !actor.Owner {
		return nil, domain.ErrForbidden
	}
	b.mu.Lock()
	var out []domain.Session
	for _, s := range b.sessions {
		if s.RunnerID == runnerID {
			out = append(out, s.Session)
		}
	}
	b.mu.Unlock()
	slices.SortFunc(out, func(x, y domain.Session) int {
		if c := x.OpenedAt.Compare(y.OpenedAt); c != 0 {
			return c
		}
		return strings.Compare(x.ID, y.ID)
	})
	return out, nil
}

// Kill ends a session from the runner page (Owner only).
func (b *Broker) Kill(actor auth.Principal, runnerID, id string) error {
	b.init()
	if !actor.Owner {
		return domain.ErrForbidden
	}
	b.mu.Lock()
	s := b.sessions[id]
	b.mu.Unlock()
	if s == nil || s.RunnerID != runnerID {
		return domain.ErrNotFound
	}
	b.Logger.Info("terminal session killed", "runner", runnerID, "session", id, "by", actor.Login)
	s.end(domain.ReasonKilled, -1, true)
	return nil
}

// Run enforces the idle and maximum limits until ctx ends, then ends every session and waits for them.
func (b *Broker) Run(ctx context.Context) {
	b.init()
	t := time.NewTicker(b.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			b.mu.Lock()
			b.stopping = true
			all := make([]*session, 0, len(b.sessions))
			for _, s := range b.sessions {
				all = append(all, s)
			}
			b.mu.Unlock()
			for _, s := range all {
				s.end(domain.ReasonShutdown, -1, true)
			}
			b.wg.Wait()
			return
		case <-t.C:
			b.check()
		}
	}
}

func (b *Broker) check() {
	now := b.Now()
	type warn struct {
		s      *session
		reason string
		left   time.Duration
	}
	var ends []struct {
		s      *session
		reason string
	}
	var warns []warn
	b.mu.Lock()
	for _, s := range b.sessions {
		v := s.Check(now, b.Limits, s.warned)
		switch {
		case v.End != "":
			ends = append(ends, struct {
				s      *session
				reason string
			}{s, v.End})
		case v.Warn:
			s.warned = v.Deadline
			warns = append(warns, warn{s, v.Reason, v.Left})
		}
	}
	b.mu.Unlock()
	for _, e := range ends { // concurrently: one stalled runner socket must not delay the others
		go e.s.end(e.reason, -1, true)
	}
	for _, w := range warns {
		go func() { _ = w.s.client.Warn(context.Background(), w.reason, w.left) }()
	}
}

// Handle is the client's grip on its session.
type Handle struct{ s *session }

// ID is the session id.
func (h *Handle) ID() string { return h.s.ID }

// Session is a snapshot of the session.
func (h *Handle) Session() domain.Session { return h.s.snapshot() }

// Recording reports whether the session's output is recorded.
func (h *Handle) Recording() bool { return h.s.rec != nil }

// Done is closed when the session has ended and its client was told.
func (h *Handle) Done() <-chan struct{} { return h.s.finished }

// Input sends keystrokes to the shell.
func (h *Handle) Input(ctx context.Context, data []byte) error {
	s := h.s
	for len(data) > 0 {
		n := min(len(data), protocol.MaxTerminalInput)
		if s.ended() {
			return ErrClosed
		}
		s.b.mu.Lock()
		s.LastInput = s.b.Now()
		s.BytesIn += int64(n)
		s.b.mu.Unlock()
		if err := s.link.Send(ctx, protocol.TypeTerminalInput, protocol.TerminalInput{Session: s.ID, Grant: s.grant,
			Data: data[:n]}); err != nil {
			s.end(domain.ReasonFailed, -1, false)
			return fmt.Errorf("sending terminal input: %w", err)
		}
		data = data[n:]
	}
	return nil
}

// Resize changes the terminal's size.
func (h *Handle) Resize(ctx context.Context, cols, rows int) error {
	s := h.s
	if !domain.ValidSize(cols, rows) {
		return domain.ErrInvalidSize
	}
	if s.ended() {
		return ErrClosed
	}
	s.b.mu.Lock()
	s.Cols, s.Rows = cols, rows
	s.b.mu.Unlock()
	return s.link.Send(ctx, protocol.TypeTerminalResize, protocol.TerminalResize{Session: s.ID, Grant: s.grant,
		Cols: cols, Rows: rows})
}

// Close ends the session (the client left or asked to close).
func (h *Handle) Close(reason string) { h.s.end(reason, -1, true) }

// session is one open terminal session. domain.Session fields are guarded by b.mu.
type session struct {
	b *Broker
	domain.Session
	grant  protocol.TerminalGrant
	link   Link
	client Client
	rec    Recording
	warned time.Time // guarded by b.mu

	omu      sync.Mutex
	pending  []byte
	received int64 // output bytes received from the runner (the next expected offset)

	once     sync.Once
	reason   string
	code     int
	endedAt  time.Time
	wake     chan struct{}
	done     chan struct{} // closed by end
	finished chan struct{} // closed when the writer is done
}

func (s *session) snapshot() domain.Session {
	s.b.mu.Lock()
	defer s.b.mu.Unlock()
	return s.Session
}

func (s *session) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *session) output(out protocol.TerminalOutput) {
	s.omu.Lock()
	switch {
	case out.Offset != s.received || len(out.Data) > protocol.TerminalChunk:
		s.omu.Unlock()
		s.end(domain.ReasonFailed, -1, true)
		return
	case len(s.pending)+len(out.Data) > protocol.TerminalWindow+protocol.TerminalChunk:
		s.omu.Unlock()
		s.end(domain.ReasonOverflow, -1, true)
		return
	}
	s.pending = append(s.pending, out.Data...)
	s.received += int64(len(out.Data))
	s.omu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// end ends the session once: it frees the slot at once, tells the runner when notify is set (the runner did not
// end it itself), and lets the writer flush, tell the client and record the end.
func (s *session) end(reason string, code int, notify bool) {
	first := false
	s.once.Do(func() {
		first = true
		s.b.mu.Lock()
		if s.b.sessions[s.ID] == s {
			delete(s.b.sessions, s.ID)
		}
		s.b.mu.Unlock()
		s.reason, s.code, s.endedAt = reason, code, s.b.Now()
		close(s.done)
	})
	// Outside the once: a slow runner socket must not block other callers waiting to see the session ended.
	if first && notify {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.link.Send(ctx, protocol.TypeTerminalClose, protocol.TerminalClose{Session: s.ID,
			Grant: s.grant}); err != nil {
			s.b.Logger.Debug("terminal.close not sent", "session", s.ID, "err", err)
		}
	}
}

// run delivers output to the client and acknowledges it to the runner after the client took it, so a slow client
// slows the shell instead of growing a buffer here.
func (s *session) run(ctx context.Context) {
	defer s.b.wg.Done()
	defer close(s.finished)
	var acked int64
	for {
		select {
		case <-s.wake:
		case <-s.done:
		}
		s.omu.Lock()
		data := s.pending
		s.pending = nil
		s.omu.Unlock()
		if len(data) > 0 {
			if err := s.client.Output(ctx, data); err != nil {
				s.end(domain.ReasonClientGone, -1, true)
			} else {
				if s.rec != nil {
					s.rec.Write(s.b.Now(), data)
				}
				s.b.mu.Lock()
				s.BytesOut += int64(len(data))
				s.b.mu.Unlock()
				acked += int64(len(data))
				if !s.ended() {
					if err := s.link.Send(ctx, protocol.TypeTerminalAck, protocol.TerminalAck{Session: s.ID,
						Grant: s.grant, Offset: acked}); err != nil {
						s.end(domain.ReasonFailed, -1, false)
					}
				}
			}
		}
		if s.ended() {
			s.omu.Lock()
			more := len(s.pending) > 0
			s.omu.Unlock()
			if !more || s.reason == domain.ReasonClientGone {
				break
			}
		}
	}
	if s.rec != nil {
		if err := s.rec.Close(); err != nil {
			s.b.Logger.Error("closing terminal recording", "session", s.ID, "err", err)
		}
	}
	snap := s.snapshot()
	actx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.b.Events.Closed(actx, snap, s.reason, s.code, s.endedAt); err != nil {
		s.b.Logger.Error("recording the end of a terminal session", "session", s.ID, "err", err)
	}
	// Last: the client's close handshake may take a while; the audit line must not wait for it.
	s.client.Exit(ctx, s.reason, s.code)
	s.b.Logger.Info("terminal session closed", "runner", s.RunnerID, "session", s.ID, "user", s.Login,
		"reason", s.reason, "bytes_in", snap.BytesIn, "bytes_out", snap.BytesOut)
}
