// Package app runs the runner terminal (KIN-138, KB KIN-A-29 §3): PTY sessions an Owner opens through the Control
// Plane, carried over the runner's outbound WSS. It is reachable only from the WSS link handler below; nothing in
// the executor, agents, egress or workspace contexts imports it, and it imports none of them (isolation test).
//
// Off unless the operator started the runner with --allow-terminal (Handler.Enabled, set only from that flag):
// a disabled handler still takes every terminal.* message, so the link stays up for task traffic, refuses it,
// answers terminal.open with terminal.exit{disabled} and logs the attempt locally.
package app

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/terminal/domain"
)

// Shell is a started shell on a PTY. Read returns the PTY's output; Write sends input.
type Shell interface {
	io.Reader
	io.Writer
	Resize(cols, rows int) error
	// Hangup sends SIGHUP and Kill SIGKILL to every process of the shell's session (its process group at least).
	Hangup() error
	Kill() error
	// Wait blocks until the shell exited and returns its exit status (-1 when killed by a signal).
	Wait() int
	// Close closes the PTY; a blocked Read or Write returns.
	Close() error
}

// Spec is the shell to start.
type Spec struct {
	Path  string   // the shell's binary
	Argv0 string   // "-bash": a login shell
	Env   []string // scrubbed (domain.ShellEnv)
	Dir   string   // the runner user's home
	Cols  int
	Rows  int
}

// Spawner starts shells (adapters/pty).
type Spawner interface {
	Start(spec Spec) (Shell, error)
}

// keyed is the link's view of runner.authorized: the Control Plane's terminal key and the connection id.
type keyed interface {
	Authorized() protocol.Authorized
}

// Handler is the terminal's link handler.
type Handler struct {
	Enabled  bool   // only from `ai-runner run --allow-terminal`
	RunnerID string // grants must name this runner
	Shell    Spec   // Path, Argv0, Env, Dir; the size comes from terminal.open
	Spawner  Spawner
	Limits   domain.Limits
	// Rate bounds each session's output in bytes/s (0: only the window), so terminal output stays a small share of
	// the link next to attempt events.
	Rate   int64
	Now    func() time.Time
	Tick   time.Duration // how often limits are checked (default 1s)
	Drain  time.Duration // how long output is drained after the shell ended (default 1s)
	Logger *slog.Logger

	once     sync.Once
	mu       sync.Mutex
	sessions map[string]*session
	used     map[string]time.Time // session ids already opened, until their grant can no longer be valid
	refused  refusalLog
	wg       sync.WaitGroup
}

var _ connapp.LinkHandler = (*Handler)(nil)

func (h *Handler) init() {
	h.once.Do(func() {
		h.sessions, h.used = map[string]*session{}, map[string]time.Time{}
		if h.Now == nil {
			h.Now = time.Now
		}
		if h.Logger == nil {
			h.Logger = slog.New(slog.DiscardHandler)
		}
		if h.Tick <= 0 {
			h.Tick = time.Second
		}
		if h.Drain <= 0 {
			h.Drain = time.Second
		}
		if h.Limits.MaxSessions == 0 {
			h.Limits, _ = domain.NewLimits(0)
		}
	})
}

// Serve holds the link's sessions: when the link ends every session is hung up (a shell never outlives the
// connection it was opened on). It returns at once, so a shell ignoring SIGHUP does not delay the reconnect;
// Close waits for the processes.
func (h *Handler) Serve(ctx context.Context, _ connapp.Conn) error {
	h.init()
	<-ctx.Done()
	h.endAll(protocol.TerminalLinkLost)
	return nil
}

func (h *Handler) endAll(reason string) {
	h.mu.Lock()
	for _, s := range h.sessions {
		s.end(reason)
	}
	h.mu.Unlock()
}

// CloseAll ends every session and waits until their processes are gone (the daemon's shutdown).
func (h *Handler) CloseAll(reason string) {
	h.init()
	h.endAll(reason)
	h.wg.Wait()
}

// Handle takes every terminal.* message.
func (h *Handler) Handle(ctx context.Context, c connapp.Conn, env protocol.Envelope) (bool, error) {
	if !protocol.TerminalMessage(env.Type) {
		return false, nil
	}
	h.init()
	if !h.Enabled {
		h.refuse(env.Type, "", "", protocol.TerminalDisabled)
		if env.Type == protocol.TypeTerminalOpen {
			var o protocol.TerminalOpen
			if json.Unmarshal(env.Payload, &o) == nil && o.Session != "" && len(o.Session) <= protocol.MaxIDLen {
				exit(ctx, c, o.Session, protocol.TerminalDisabled, -1)
			}
		}
		return true, nil
	}
	switch env.Type {
	case protocol.TypeTerminalOpen:
		var o protocol.TerminalOpen
		if json.Unmarshal(env.Payload, &o) != nil {
			h.refuse(env.Type, "", "", "invalid payload")
			return true, nil
		}
		h.open(ctx, c, o)
	case protocol.TypeTerminalInput:
		var m protocol.TerminalInput
		if s := h.session(env, &m, &m.Session, &m.Grant); s != nil {
			if len(m.Data) > protocol.MaxTerminalInput {
				h.refuse(env.Type, m.Session, s.user, "input too large")
				return true, nil
			}
			s.input(m.Data)
		}
	case protocol.TypeTerminalResize:
		var m protocol.TerminalResize
		if s := h.session(env, &m, &m.Session, &m.Grant); s != nil {
			if !domain.ValidSize(m.Cols, m.Rows) {
				h.refuse(env.Type, m.Session, s.user, "invalid size")
				return true, nil
			}
			s.touch()
			_ = s.shell.Resize(m.Cols, m.Rows)
		}
	case protocol.TypeTerminalAck:
		var m protocol.TerminalAck
		if s := h.session(env, &m, &m.Session, &m.Grant); s != nil {
			s.ack(m.Offset)
		}
	case protocol.TypeTerminalClose:
		var m protocol.TerminalClose
		if s := h.session(env, &m, &m.Session, &m.Grant); s != nil {
			s.end(protocol.TerminalClosed)
		}
	default:
		h.refuse(env.Type, "", "", "unknown terminal message")
	}
	return true, nil
}

// session decodes a message of an open session and checks it carries that session's grant, unexpired.
func (h *Handler) session(env protocol.Envelope, v any, id *string, g *protocol.TerminalGrant) *session {
	if json.Unmarshal(env.Payload, v) != nil {
		h.refuse(env.Type, "", "", "invalid payload")
		return nil
	}
	h.mu.Lock()
	s := h.sessions[*id]
	h.mu.Unlock()
	if s == nil {
		h.Logger.Debug("terminal message for no open session", "type", env.Type)
		return nil
	}
	if *g != s.grant || !h.Now().Before(s.deadline) {
		h.refuse(env.Type, *id, s.user, "grant does not match the session")
		return nil
	}
	return s
}

func (h *Handler) open(ctx context.Context, c connapp.Conn, o protocol.TerminalOpen) {
	now := h.Now()
	if o.Session == "" || len(o.Session) > protocol.MaxIDLen {
		h.refuse(protocol.TypeTerminalOpen, "", "", "invalid session id")
		return
	}
	reject := func(reason, why string) {
		h.refuse(protocol.TypeTerminalOpen, o.Session, truncate(o.Grant.User, 64), why) // not verified yet
		exit(ctx, c, o.Session, reason, -1)
	}
	var key ed25519.PublicKey
	var connection string
	if k, ok := c.(keyed); ok {
		a := k.Authorized()
		key, _ = protocol.ParseTerminalKey(a.TerminalKey)
		connection = a.SessionID
	}
	// The grant names this connection (KIN-139): one recorded on an earlier connection — before a reconnect or a
	// restart, when the used-session-id set below was lost — does not verify here.
	if err := protocol.VerifyTerminalGrant(key, h.RunnerID, connection, o.Session, o.Grant); err != nil {
		reject(protocol.TerminalRefused, err.Error())
		return
	}
	deadline, err := h.Limits.CheckExpiry(now, o.Grant.ExpiresAt)
	if err != nil {
		reject(protocol.TerminalRefused, err.Error())
		return
	}
	if !domain.ValidSize(o.Cols, o.Rows) {
		reject(protocol.TerminalRefused, "invalid size")
		return
	}
	h.mu.Lock()
	for id, until := range h.used {
		if now.After(until) {
			delete(h.used, id)
		}
	}
	_, reused := h.used[o.Session]
	busy := len(h.sessions) >= h.Limits.MaxSessions || len(h.used) >= maxRemembered
	if !reused && !busy {
		h.used[o.Session] = time.Unix(o.Grant.ExpiresAt, 0).Add(h.Limits.Skew)
	}
	h.mu.Unlock()
	switch {
	case reused:
		reject(protocol.TerminalRefused, "session id already used")
		return
	case busy:
		reject(protocol.TerminalBusy, "session limit reached")
		return
	}
	spec := h.Shell
	spec.Cols, spec.Rows = o.Cols, o.Rows
	sh, err := h.Spawner.Start(spec)
	if err != nil {
		h.Logger.Error("terminal shell failed to start", "session", o.Session, "user", o.Grant.User, "err", err)
		exit(ctx, c, o.Session, protocol.TerminalFailed, -1)
		return
	}
	base := context.WithoutCancel(ctx) // a session outlives the message that opened it; Serve ends it with the link
	sctx, cancel := context.WithCancel(base)
	s := &session{h: h, id: o.Session, user: o.Grant.User, grant: o.Grant, conn: c, shell: sh, opened: now,
		deadline: deadline, lastInput: now, base: base, ctx: sctx, cancel: cancel, acked: make(chan struct{}, 1),
		in: make(chan []byte, inputQueue), stop: make(chan string, 1)}
	h.mu.Lock()
	h.sessions[s.id] = s
	h.mu.Unlock()
	h.Logger.Info("terminal session opened", "session", s.id, "user", s.user, "cols", o.Cols, "rows", o.Rows,
		"shell", spec.Path)
	h.wg.Add(1)
	go s.run()
}

// maxRemembered bounds the used-session-id set; with grants of at most an hour it is never reached in practice.
const maxRemembered = 1024

// inputQueue is how many input messages may wait for a shell that does not read; more are dropped.
const inputQueue = 64

func exit(ctx context.Context, c connapp.Conn, session, reason string, code int) {
	_ = c.Send(ctx, protocol.TypeTerminalExit, protocol.TerminalExit{Session: session, Reason: reason, Code: code})
}

// refusalLog rate-limits the local log of refused terminal messages (a misbehaving Control Plane must not flood
// the runner's journal), counting what it suppressed.
type refusalLog struct {
	mu         sync.Mutex
	last       time.Time
	suppressed int
}

func (h *Handler) refuse(typ, session, user, why string) {
	r := &h.refused
	now := h.Now()
	r.mu.Lock()
	if !r.last.IsZero() && now.Sub(r.last) < 10*time.Second {
		r.suppressed++
		r.mu.Unlock()
		return
	}
	n := r.suppressed
	r.last, r.suppressed = now, 0
	r.mu.Unlock()
	h.Logger.Warn("terminal message refused", "type", typ, "session", session, "user", user, "reason", why,
		"suppressed", n)
}

// ErrNoShell: the operator enabled the terminal without a usable shell.
var ErrNoShell = errors.New("no shell for the terminal")

// Validate checks the handler's wiring when the terminal is enabled.
func (h *Handler) Validate() error {
	if !h.Enabled {
		return nil
	}
	if h.Shell.Path == "" || h.Spawner == nil {
		return ErrNoShell
	}
	if h.RunnerID == "" {
		return fmt.Errorf("terminal: runner id required")
	}
	return nil
}

// truncate bounds an unverified value before it is logged.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
