package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/terminal/domain"
)

// fakeConn records what the handler sends and carries the Control Plane's terminal key.
type fakeConn struct {
	key        string
	connID     string // runner.authorized's sessionId: the connection grants are bound to (KIN-139)
	failOutput atomic.Bool
	mu         sync.Mutex
	sent       []protocol.Envelope
	got        chan protocol.Envelope
}

func newConn(pub ed25519.PublicKey) *fakeConn {
	c := &fakeConn{connID: "conn-1", got: make(chan protocol.Envelope, 4096)}
	if pub != nil {
		c.key = base64.StdEncoding.EncodeToString(pub)
	}
	return c
}

func (c *fakeConn) Wait(context.Context) error { return nil }
func (c *fakeConn) SetHandler(func(context.Context, protocol.Envelope) error) {
}
func (c *fakeConn) Authorized() protocol.Authorized {
	return protocol.Authorized{RunnerID: runnerID, SessionID: c.connID, TerminalKey: c.key}
}
func (c *fakeConn) Send(_ context.Context, typ string, payload any) error {
	if typ == protocol.TypeTerminalOutput && c.failOutput.Load() {
		return errors.New("write timeout")
	}
	b, _ := json.Marshal(payload)
	env := protocol.Envelope{Type: typ, Payload: b}
	c.mu.Lock()
	c.sent = append(c.sent, env)
	c.mu.Unlock()
	c.got <- env
	return nil
}

// next waits for the next message of type typ.
func (c *fakeConn) next(t *testing.T, typ string, v any) {
	t.Helper()
	for {
		select {
		case env := <-c.got:
			if env.Type != typ {
				continue
			}
			if err := json.Unmarshal(env.Payload, v); err != nil {
				t.Fatal(err)
			}
			return
		case <-t.Context().Done():
			t.Fatalf("no %s", typ)
		}
	}
}

func (c *fakeConn) count(typ string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, e := range c.sent {
		if e.Type == typ {
			n++
		}
	}
	return n
}

// fakeShell is a shell whose output the test writes and which exits on SIGHUP unless it ignores it.
type fakeShell struct {
	outR      *io.PipeReader
	outW      *io.PipeWriter
	inputCh   chan []byte
	exited    chan struct{}
	exitOnce  sync.Once
	code      int
	ignoreHup bool
	hups      atomic.Int32
	kills     atomic.Int32
	size      atomic.Value
}

func newShell() *fakeShell {
	r, w := io.Pipe()
	return &fakeShell{outR: r, outW: w, exited: make(chan struct{}), inputCh: make(chan []byte, 64)}
}

func (s *fakeShell) Read(p []byte) (int, error) { return s.outR.Read(p) }
func (s *fakeShell) Write(p []byte) (int, error) {
	s.inputCh <- append([]byte(nil), p...)
	return len(p), nil
}
func (s *fakeShell) Resize(c, r int) error { s.size.Store([2]int{c, r}); return nil }
func (s *fakeShell) exit(code int) {
	s.exitOnce.Do(func() { s.code = code; _ = s.outW.Close(); close(s.exited) })
}
func (s *fakeShell) Hangup() error {
	s.hups.Add(1)
	if !s.ignoreHup {
		s.exit(129)
	}
	return nil
}
func (s *fakeShell) Kill() error {
	s.kills.Add(1)
	s.exit(137)
	return nil
}
func (s *fakeShell) Wait() int    { <-s.exited; return s.code }
func (s *fakeShell) Close() error { _ = s.outR.Close(); return nil }

type fakeSpawner struct {
	mu     sync.Mutex
	shells []*fakeShell
	specs  []Spec
	setup  func(*fakeShell)
}

func (f *fakeSpawner) Start(spec Spec) (Shell, error) {
	s := newShell()
	if f.setup != nil {
		f.setup(s)
	}
	f.mu.Lock()
	f.shells, f.specs = append(f.shells, s), append(f.specs, spec)
	f.mu.Unlock()
	return s, nil
}

func (f *fakeSpawner) started() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.shells)
}

func (f *fakeSpawner) shell(i int) *fakeShell {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.shells[i]
}

// clock is an adjustable time source.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// syncBuf is a log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	h     *Handler
	conn  *fakeConn
	sp    *fakeSpawner
	clock *clock
	priv  ed25519.PrivateKey
	log   *syncBuf
}

const runnerID = "runner-1"

func newRig(t *testing.T, enabled bool) *rig {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	limits, _ := domain.NewLimits(1)
	limits.Grace = 20 * time.Millisecond
	r := &rig{conn: newConn(pub), sp: &fakeSpawner{}, clock: &clock{t: time.Unix(1_800_000_000, 0)}, priv: priv,
		log: &syncBuf{}}
	r.h = &Handler{Enabled: enabled, RunnerID: runnerID, Shell: Spec{Path: "/bin/sh", Argv0: "-sh"}, Spawner: r.sp,
		Limits: limits, Now: r.clock.Now, Tick: time.Millisecond, Drain: 50 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(r.log, nil))}
	t.Cleanup(func() { r.h.CloseAll(protocol.TerminalLinkLost) })
	return r
}

func (r *rig) grant(t *testing.T, session string, exp time.Time) protocol.TerminalGrant {
	t.Helper()
	g, err := protocol.SignTerminalGrant(r.priv, protocol.TerminalGrantFields{RunnerID: runnerID, Connection: "conn-1",
		Session: session, User: "owner-1", ExpiresAt: exp.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (r *rig) send(t *testing.T, typ string, payload any) {
	t.Helper()
	b, _ := json.Marshal(payload)
	ok, err := r.h.Handle(t.Context(), r.conn, protocol.Envelope{Type: typ, Payload: b})
	if !ok || err != nil { // a terminal message never closes the link
		t.Fatalf("%s: ok %v err %v", typ, ok, err)
	}
}

func (r *rig) open(t *testing.T, session string) protocol.TerminalGrant {
	t.Helper()
	g := r.grant(t, session, r.clock.Now().Add(time.Hour))
	r.send(t, protocol.TypeTerminalOpen, protocol.TerminalOpen{Session: session, Grant: g, Cols: 80, Rows: 24})
	return g
}

func (r *rig) exit(t *testing.T) protocol.TerminalExit {
	t.Helper()
	var e protocol.TerminalExit
	r.conn.next(t, protocol.TypeTerminalExit, &e)
	return e
}

// AC: off by default — a runner without --allow-terminal refuses every terminal message, starts nothing, keeps the
// link and logs the attempt locally.
func TestDisabledRunnerRefuses(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	g := r.open(t, "s1")
	if e := r.exit(t); e.Session != "s1" || e.Reason != protocol.TerminalDisabled {
		t.Fatalf("exit %+v", e)
	}
	r.send(t, protocol.TypeTerminalInput, protocol.TerminalInput{Session: "s1", Grant: g, Data: []byte("id\n")})
	r.send(t, protocol.TypeTerminalClose, protocol.TerminalClose{Session: "s1", Grant: g})
	if n := r.sp.started(); n != 0 {
		t.Fatalf("%d shells started", n)
	}
	if !strings.Contains(r.log.String(), "terminal message refused") || !strings.Contains(r.log.String(), "disabled") {
		t.Fatalf("not logged: %s", r.log)
	}
}

// A zero Handler (the wiring without --allow-terminal) is disabled.
func TestZeroHandlerIsDisabled(t *testing.T) {
	t.Parallel()
	h := &Handler{}
	conn := newConn(nil)
	ok, err := h.Handle(t.Context(), conn, protocol.Envelope{Type: protocol.TypeTerminalOpen,
		Payload: json.RawMessage(`{"session":"s1","cols":80,"rows":24}`)})
	if !ok || err != nil {
		t.Fatalf("ok %v err %v", ok, err)
	}
	var e protocol.TerminalExit
	conn.next(t, protocol.TypeTerminalExit, &e)
	if e.Reason != protocol.TerminalDisabled {
		t.Fatalf("exit %+v", e)
	}
}

func TestOtherMessagesAreNotTaken(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	if ok, _ := r.h.Handle(t.Context(), r.conn, protocol.Envelope{Type: protocol.TypeCommand}); ok {
		t.Fatal("took runner.command")
	}
}

// AC: expired, forged, foreign or reused grants are refused.
func TestBadGrantsAreRefused(t *testing.T) {
	t.Parallel()
	_, otherKey, _ := ed25519.GenerateKey(nil)
	cases := map[string]func(r *rig) protocol.TerminalOpen{
		"forged": func(r *rig) protocol.TerminalOpen {
			g, _ := protocol.SignTerminalGrant(otherKey, protocol.TerminalGrantFields{RunnerID: runnerID, Connection: "conn-1", Session: "s1",
				User: "owner-1", ExpiresAt: r.clock.Now().Add(time.Hour).Unix()})
			return protocol.TerminalOpen{Session: "s1", Grant: g, Cols: 80, Rows: 24}
		},
		"expired": func(r *rig) protocol.TerminalOpen {
			return protocol.TerminalOpen{Session: "s1", Grant: r.grant(t, "s1", r.clock.Now().Add(-time.Hour)), Cols: 80, Rows: 24}
		},
		"too long": func(r *rig) protocol.TerminalOpen {
			return protocol.TerminalOpen{Session: "s1", Grant: r.grant(t, "s1", r.clock.Now().Add(48*time.Hour)), Cols: 80, Rows: 24}
		},
		"other session": func(r *rig) protocol.TerminalOpen {
			return protocol.TerminalOpen{Session: "s1", Grant: r.grant(t, "s2", r.clock.Now().Add(time.Hour)), Cols: 80, Rows: 24}
		},
		"no grant": func(*rig) protocol.TerminalOpen {
			return protocol.TerminalOpen{Session: "s1", Cols: 80, Rows: 24}
		},
		"bad size": func(r *rig) protocol.TerminalOpen {
			return protocol.TerminalOpen{Session: "s1", Grant: r.grant(t, "s1", r.clock.Now().Add(time.Hour)), Cols: 0, Rows: 24}
		},
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, true)
			r.send(t, protocol.TypeTerminalOpen, mk(r))
			if e := r.exit(t); e.Reason != protocol.TerminalRefused {
				t.Fatalf("exit %+v", e)
			}
			if r.sp.started() != 0 {
				t.Fatal("a shell started")
			}
		})
	}
}

// KIN-139 regression: the used-session-id set lives in memory, so after a restart (or on any later connection) a
// recorded terminal.open must still be refused: its grant names the connection it was signed for.
func TestGrantOfAnEarlierConnectionIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.grant(t, "s1", r.clock.Now().Add(time.Hour)) // signed for conn-1
	r.conn.connID = "conn-2"                            // the runner reconnected (or restarted) since
	r.send(t, protocol.TypeTerminalOpen, protocol.TerminalOpen{Session: "s1", Grant: g, Cols: 80, Rows: 24})
	if e := r.exit(t); e.Reason != protocol.TerminalRefused || r.sp.started() != 0 {
		t.Fatalf("replayed open: exit %+v, shells %d", e, r.sp.started())
	}
}

// Without the Control Plane's terminal key (an older Control Plane) nothing can be verified: refused.
func TestNoTerminalKeyRefuses(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.conn.key = ""
	r.open(t, "s1")
	if e := r.exit(t); e.Reason != protocol.TerminalRefused || r.sp.started() != 0 {
		t.Fatalf("exit %+v", e)
	}
}

func TestSessionIDIsSingleUse(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.open(t, "s1")
	r.send(t, protocol.TypeTerminalClose, protocol.TerminalClose{Session: "s1", Grant: g})
	if e := r.exit(t); e.Reason != protocol.TerminalClosed {
		t.Fatalf("exit %+v", e)
	}
	r.send(t, protocol.TypeTerminalOpen, protocol.TerminalOpen{Session: "s1", Grant: g, Cols: 80, Rows: 24})
	if e := r.exit(t); e.Reason != protocol.TerminalRefused || r.sp.started() != 1 {
		t.Fatalf("replayed open: %+v, %d shells", e, r.sp.started())
	}
}

// AC: at most MaxSessions concurrent sessions on the runner.
func TestSessionLimit(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.open(t, "s1")
	r.open(t, "s2")
	if e := r.exit(t); e.Session != "s2" || e.Reason != protocol.TerminalBusy {
		t.Fatalf("exit %+v", e)
	}
	if r.sp.started() != 1 {
		t.Fatalf("%d shells", r.sp.started())
	}
}

// Input, resize and the shell's spec (scrubbed env, login argv0, size).
func TestInputAndResizeReachTheShell(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.open(t, "s1")
	sh := r.sp.shell(0)
	r.send(t, protocol.TypeTerminalInput, protocol.TerminalInput{Session: "s1", Grant: g, Data: []byte("ls\n")})
	select {
	case b := <-sh.inputCh:
		if string(b) != "ls\n" {
			t.Fatalf("input %q", b)
		}
	case <-t.Context().Done():
		t.Fatal("no input")
	}
	r.send(t, protocol.TypeTerminalResize, protocol.TerminalResize{Session: "s1", Grant: g, Cols: 120, Rows: 40})
	if v, _ := sh.size.Load().([2]int); v != [2]int{120, 40} {
		t.Fatalf("size %v", v)
	}
	if s := r.sp.specs[0]; s.Cols != 80 || s.Rows != 24 || s.Argv0 != "-sh" {
		t.Fatalf("spec %+v", s)
	}
}

// A message of an open session with another grant (or another session's grant) is ignored.
func TestMessagesNeedTheSessionsGrant(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.open(t, "s1")
	other := r.grant(t, "s9", r.clock.Now().Add(time.Hour))
	r.send(t, protocol.TypeTerminalInput, protocol.TerminalInput{Session: "s1", Grant: other, Data: []byte("x")})
	r.send(t, protocol.TypeTerminalClose, protocol.TerminalClose{Session: "s1", Grant: other})
	select {
	case b := <-r.sp.shell(0).inputCh:
		t.Fatalf("input %q reached the shell", b)
	case <-time.After(30 * time.Millisecond):
	}
	if r.conn.count(protocol.TypeTerminalExit) != 0 {
		t.Fatal("closed by a foreign grant")
	}
}

// AC: exit propagation — output before the exit arrives, then terminal.exit with the shell's status; the session
// is logged locally with the CP user and duration.
func TestShellExitPropagates(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.open(t, "s1")
	sh := r.sp.shell(0)
	go func() { _, _ = sh.outW.Write([]byte("bye\n")); sh.exit(3) }()
	var out protocol.TerminalOutput
	r.conn.next(t, protocol.TypeTerminalOutput, &out)
	if string(out.Data) != "bye\n" || out.Offset != 0 {
		t.Fatalf("output %+v", out)
	}
	if e := r.exit(t); e.Reason != protocol.TerminalExited || e.Code != 3 {
		t.Fatalf("exit %+v", e)
	}
	if sh.kills.Load() == 0 {
		t.Fatal("leftover processes not killed")
	}
	log := r.log.String()
	for _, want := range []string{"terminal session opened", "terminal session closed", "user=owner-1", "reason=exited",
		"duration="} {
		if !strings.Contains(log, want) {
			t.Fatalf("log lacks %q:\n%s", want, log)
		}
	}
}

func TestCloseHangsUpTheShell(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.open(t, "s1")
	r.send(t, protocol.TypeTerminalClose, protocol.TerminalClose{Session: "s1", Grant: g})
	if e := r.exit(t); e.Reason != protocol.TerminalClosed || e.Code != -1 {
		t.Fatalf("exit %+v", e)
	}
	if sh := r.sp.shell(0); sh.hups.Load() == 0 {
		t.Fatal("no SIGHUP")
	}
}

// AC: SIGHUP → SIGKILL when the shell ignores the hang-up.
func TestIgnoredHangupIsKilled(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.sp.setup = func(s *fakeShell) { s.ignoreHup = true }
	g := r.open(t, "s1")
	r.send(t, protocol.TypeTerminalClose, protocol.TerminalClose{Session: "s1", Grant: g})
	r.exit(t)
	if sh := r.sp.shell(0); sh.hups.Load() == 0 || sh.kills.Load() == 0 {
		t.Fatalf("hups %d kills %d", sh.hups.Load(), sh.kills.Load())
	}
}

// AC: idle 15 min without input ends the session.
func TestIdleTimeout(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.open(t, "s1")
	r.clock.Add(10 * time.Minute)
	r.send(t, protocol.TypeTerminalInput, protocol.TerminalInput{Session: "s1", Grant: g, Data: []byte("x")})
	r.clock.Add(10 * time.Minute) // 20 min open, 10 idle
	select {
	case <-time.After(30 * time.Millisecond):
	case env := <-r.conn.got:
		if env.Type == protocol.TypeTerminalExit {
			t.Fatal("ended while active")
		}
	}
	r.clock.Add(5 * time.Minute)
	if e := r.exit(t); e.Reason != protocol.TerminalIdle {
		t.Fatalf("exit %+v", e)
	}
}

// KIN-316: a limit check compares the clock with the latest input. Input that arrives while the check runs waits for
// it; it must not slip in between reading the last input and reading the clock, or a check that was held up there
// ends a session in use as idle.
func TestInputDuringTheIdleCheckCounts(t *testing.T) {
	t.Parallel()
	limits, _ := domain.NewLimits(1)
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s := &session{h: &Handler{Limits: limits}, lastInput: c.Now(), deadline: c.Now().Add(limits.Max)}
	s.h.Now = func() time.Time { // the check reads the clock: the moment an Owner types twice, 10 minutes apart
		for range 2 {
			if !s.mu.TryLock() {
				break // the input waits for the check
			}
			s.lastInput = c.Now()
			s.mu.Unlock()
			c.Add(10 * time.Minute)
		}
		return c.Now()
	}
	if reason, ok := s.over(); ok {
		t.Fatalf("ended with %s although the last input is 10 minutes old", reason)
	}
}

// AC: 60 min maximum even with input.
func TestMaxDuration(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.grant(t, "s1", r.clock.Now().Add(61*time.Minute)) // the grant would allow longer; the runner does not
	r.send(t, protocol.TypeTerminalOpen, protocol.TerminalOpen{Session: "s1", Grant: g, Cols: 80, Rows: 24})
	for range 6 {
		r.clock.Add(10 * time.Minute)
		r.send(t, protocol.TypeTerminalInput, protocol.TerminalInput{Session: "s1", Grant: g, Data: []byte("x")})
	}
	if e := r.exit(t); e.Reason != protocol.TerminalMaxDuration {
		t.Fatalf("exit %+v", e)
	}
}

// AC: flow control — an endless producer gets at most TerminalWindow bytes out without ACKs; an ACK frees the
// window again.
func TestOutputFlowControl(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	g := r.open(t, "s1")
	sh := r.sp.shell(0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { // cat /dev/urandom
		chunk := bytes.Repeat([]byte{0xab}, 4096)
		for ctx.Err() == nil {
			if _, err := sh.outW.Write(chunk); err != nil {
				return
			}
		}
	}()
	sent := func() int64 {
		var n int64
		r.conn.mu.Lock()
		defer r.conn.mu.Unlock()
		for _, e := range r.conn.sent {
			if e.Type == protocol.TypeTerminalOutput {
				var o protocol.TerminalOutput
				_ = json.Unmarshal(e.Payload, &o)
				n += int64(len(o.Data))
				if len(o.Data) > protocol.TerminalChunk {
					t.Errorf("chunk %d", len(o.Data))
				}
			}
		}
		return n
	}
	waitFor(t, func() bool { return sent() == protocol.TerminalWindow })
	time.Sleep(20 * time.Millisecond) //nolint:forbidigo // proving nothing more is sent needs a quiet period
	if n := sent(); n != protocol.TerminalWindow {
		t.Fatalf("%d bytes in flight", n)
	}
	r.send(t, protocol.TypeTerminalAck, protocol.TerminalAck{Session: "s1", Grant: g, Offset: 16 << 10})
	waitFor(t, func() bool { return sent() == protocol.TerminalWindow+16<<10 })
	// An ACK beyond what was sent is ignored.
	r.send(t, protocol.TypeTerminalAck, protocol.TerminalAck{Session: "s1", Grant: g, Offset: 1 << 40})
	time.Sleep(20 * time.Millisecond) //nolint:forbidigo // as above
	if n := sent(); n != protocol.TerminalWindow+16<<10 {
		t.Fatalf("%d bytes after a bogus ACK", n)
	}
}

// The link going down hangs up every session.
func TestLinkLossEndsSessions(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.open(t, "s1")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.h.Serve(ctx, r.conn) }()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return r.sp.shell(0).hups.Load() > 0 })
	waitFor(t, func() bool { return strings.Contains(r.log.String(), "reason=link_lost") })
}

// Review finding: Serve returns at once when the link ends, even if a shell ignores SIGHUP, so the reconnect is
// not delayed; CloseAll still waits for the processes.
func TestLinkLossDoesNotWaitForStubbornShells(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.h.Limits.Grace = time.Hour
	r.sp.setup = func(s *fakeShell) { s.ignoreHup = true }
	r.open(t, "s1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.h.Serve(ctx, r.conn); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return r.sp.shell(0).hups.Load() > 0 })
	r.sp.shell(0).exit(0) // let the cleanup's CloseAll finish
}

// Review finding: when output can no longer be sent, the session ends instead of leaving a blind shell.
func TestOutputSendFailureEndsTheSession(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	r.conn.failOutput.Store(true)
	r.open(t, "s1")
	sh := r.sp.shell(0)
	go func() { _, _ = sh.outW.Write([]byte("x")) }()
	waitFor(t, func() bool { return sh.hups.Load() > 0 })
	waitFor(t, func() bool { return strings.Contains(r.log.String(), "reason=link_lost") })
}

// Malformed terminal payloads never close the link (task traffic shares it).
func TestMalformedTerminalMessagesKeepTheLink(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	for _, typ := range []string{protocol.TypeTerminalOpen, protocol.TypeTerminalInput, "terminal.bogus"} {
		ok, err := r.h.Handle(t.Context(), r.conn, protocol.Envelope{Type: typ, Payload: json.RawMessage(`[1,2`)})
		if !ok || err != nil {
			t.Fatalf("%s: ok %v err %v", typ, ok, err)
		}
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	if err := (&Handler{}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&Handler{Enabled: true, RunnerID: "r"}).Validate(); !errors.Is(err, ErrNoShell) {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for !ok() {
		select {
		case <-t.Context().Done():
			t.Fatal("condition not reached")
		case <-time.After(time.Millisecond):
		}
	}
}
