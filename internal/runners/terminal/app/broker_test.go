package app

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

var (
	owner  = auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	owner2 = auth.Principal{UserID: "u2", Login: "second", Owner: true}
	member = auth.Principal{UserID: "u3", Login: "member"}
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// runnerSide records what the broker sends on a runner link.
type runnerSide struct {
	mu   sync.Mutex
	sent []protocol.Envelope
	got  chan protocol.Envelope
}

func newRunnerSide() *runnerSide { return &runnerSide{got: make(chan protocol.Envelope, 256)} }

func (r *runnerSide) send(_ context.Context, typ string, payload any) error {
	b, _ := json.Marshal(payload)
	e := protocol.Envelope{Type: typ, Payload: b}
	r.mu.Lock()
	r.sent = append(r.sent, e)
	r.mu.Unlock()
	r.got <- e
	return nil
}

func (r *runnerSide) count() int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.sent) }

func (r *runnerSide) next(t *testing.T, typ string, v any) {
	t.Helper()
	for {
		select {
		case e := <-r.got:
			if e.Type != typ {
				continue
			}
			if err := json.Unmarshal(e.Payload, v); err != nil {
				t.Fatal(err)
			}
			return
		case <-time.After(waitLimit):
			t.Fatalf("no %s", typ)
		}
	}
}

type fakeClient struct {
	mu     sync.Mutex
	order  []string
	out    []byte
	warns  []string
	exit   chan [2]any
	outc   chan struct{}
	failOn atomic.Bool
}

func newClient() *fakeClient {
	return &fakeClient{exit: make(chan [2]any, 1), outc: make(chan struct{}, 256)}
}

func (c *fakeClient) Opened(context.Context, domain.Session, bool) error {
	c.mu.Lock()
	c.order = append(c.order, "opened")
	c.mu.Unlock()
	return nil
}

func (c *fakeClient) Output(_ context.Context, b []byte) error {
	if c.failOn.Load() {
		return errors.New("browser gone")
	}
	c.mu.Lock()
	c.order = append(c.order, "output")
	c.out = append(c.out, b...)
	c.mu.Unlock()
	c.outc <- struct{}{}
	return nil
}
func (c *fakeClient) Warn(_ context.Context, reason string, left time.Duration) error {
	c.mu.Lock()
	c.warns = append(c.warns, fmt.Sprintf("%s/%s", reason, left))
	c.mu.Unlock()
	return nil
}
func (c *fakeClient) Exit(_ context.Context, reason string, code int) {
	c.mu.Lock()
	c.order = append(c.order, "exit")
	c.mu.Unlock()
	c.exit <- [2]any{reason, code}
}

func (c *fakeClient) waitExit(t *testing.T) (string, int) {
	t.Helper()
	select {
	case e := <-c.exit:
		return e[0].(string), e[1].(int)
	case <-time.After(waitLimit):
		t.Fatal("client not told the session ended")
	}
	return "", 0
}

type runnersFake map[string]bool

func (r runnersFake) Approved(_ context.Context, id string) (bool, error) {
	ok, found := r[id]
	if !found {
		return false, domain.ErrNotFound
	}
	return ok, nil
}

type eventsFake struct {
	mu     sync.Mutex
	opened []domain.Session
	closed []string
	closes chan domain.Session
	fail   error
}

func (e *eventsFake) Opened(_ context.Context, s domain.Session, _ bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.fail != nil {
		return e.fail
	}
	e.opened = append(e.opened, s)
	return nil
}
func (e *eventsFake) Closed(_ context.Context, s domain.Session, reason string, _ int, _ time.Time) error {
	e.mu.Lock()
	e.closed = append(e.closed, reason)
	e.mu.Unlock()
	e.closes <- s
	return nil
}

type recFake struct {
	fail   error
	mu     sync.Mutex
	data   []byte
	closed bool
}

func (r *recFake) Start(string, string, int, int, time.Time) (Recording, error) {
	if r.fail != nil {
		return nil, r.fail
	}
	return r, nil
}
func (r *recFake) Write(_ time.Time, b []byte) {
	r.mu.Lock()
	r.data = append(r.data, b...)
	r.mu.Unlock()
}
func (r *recFake) Close() error { r.mu.Lock(); r.closed = true; r.mu.Unlock(); return nil }

type rig struct {
	b      *Broker
	pub    ed25519.PublicKey
	clock  *clock
	ev     *eventsFake
	links  map[string]*runnerSide
	cancel map[string]context.CancelFunc
	ids    atomic.Int64
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	r := &rig{pub: pub, clock: &clock{t: time.Unix(1_800_000_000, 0)}, ev: &eventsFake{closes: make(chan domain.Session, 16)},
		links: map[string]*runnerSide{}, cancel: map[string]context.CancelFunc{}}
	r.b = &Broker{Key: priv, Runners: runnersFake{"r1": true, "r2": true, "r3": true, "pending": false},
		Events: r.ev, Now: r.clock.Now, NewID: func() string { return fmt.Sprintf("s%d", r.ids.Add(1)) }}
	r.b.init()
	return r
}

// connect attaches runner id on connection conn, with or without the terminal capability.
func (r *rig) connect(t *testing.T, id, conn string, terminal bool) *runnerSide {
	t.Helper()
	side := newRunnerSide()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { r.b.Attach(ctx, Link{RunnerID: id, Connection: conn, Send: side.send}); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(waitLimit)
	for {
		r.b.mu.Lock()
		l := r.b.links[id]
		r.b.mu.Unlock()
		if l != nil && l.Connection == conn {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("link not attached")
		}
		time.Sleep(time.Millisecond)
	}
	r.b.SetTerminal(id, conn, terminal)
	r.links[conn], r.cancel[conn] = side, cancel
	return side
}

func (r *rig) open(t *testing.T, actor auth.Principal, runner string) (*Handle, *fakeClient) {
	t.Helper()
	c := newClient()
	h, err := r.b.Open(t.Context(), OpenRequest{Actor: actor, RunnerID: runner, ClientIP: "203.0.113.7", Cols: 80, Rows: 24}, c)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return h, c
}

// AC: Owner-only; the runner must be approved, online and advertise terminal: true.
func TestOpenPreconditions(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	r.connect(t, "r2", "c2", false)
	r.connect(t, "pending", "c3", true)
	cases := []struct {
		name   string
		actor  auth.Principal
		runner string
		want   error
	}{
		{"member", member, "r1", domain.ErrForbidden},
		{"unknown runner", owner, "nope", domain.ErrNotFound},
		{"not approved", owner, "pending", domain.ErrNotFound},
		{"offline", owner, "r3", domain.ErrOffline},
		{"terminal off", owner, "r2", domain.ErrUnavailable},
	}
	for _, c := range cases {
		if err := r.b.Precheck(t.Context(), c.actor, c.runner); !errors.Is(err, c.want) {
			t.Errorf("%s precheck: %v", c.name, err)
		}
		_, err := r.b.Open(t.Context(), OpenRequest{Actor: c.actor, RunnerID: c.runner, Cols: 80, Rows: 24}, newClient())
		if !errors.Is(err, c.want) {
			t.Errorf("%s open: %v", c.name, err)
		}
	}
	if n := r.links["c2"].count() + r.links["c3"].count(); n != 0 {
		t.Fatalf("%d messages sent to refused runners", n)
	}
	if err := r.b.Precheck(t.Context(), owner, "r1"); err != nil {
		t.Fatal(err)
	}
}

// AC: the CP signs the per-session grant, bound to the runner's current connection (KIN-139 replay fix).
func TestOpenSendsAGrantBoundToTheConnection(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	side := r.connect(t, "r1", "conn-A", true)
	h, _ := r.open(t, owner, "r1")
	var o protocol.TerminalOpen
	side.next(t, protocol.TypeTerminalOpen, &o)
	if o.Session != h.ID() || o.Cols != 80 || o.Rows != 24 || o.Grant.User != "owner" {
		t.Fatalf("open %+v", o)
	}
	if err := protocol.VerifyTerminalGrant(r.pub, "r1", "conn-A", o.Session, o.Grant); err != nil {
		t.Fatalf("grant does not verify: %v", err)
	}
	if err := protocol.VerifyTerminalGrant(r.pub, "r1", "conn-B", o.Session, o.Grant); err == nil {
		t.Fatal("grant verifies on another connection")
	}
	if exp := time.Unix(o.Grant.ExpiresAt, 0); !exp.Equal(r.clock.Now().Add(domain.MaxDuration)) {
		t.Fatalf("expiry %v", exp)
	}
	r.ev.mu.Lock()
	defer r.ev.mu.Unlock()
	if len(r.ev.opened) != 1 || r.ev.opened[0].ClientIP != "203.0.113.7" || r.ev.opened[0].UserID != "u1" {
		t.Fatalf("opened %+v", r.ev.opened)
	}
}

// AC: ≤ 1 open session per runner and ≤ 2 per Owner.
func TestSessionLimits(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	r.connect(t, "r2", "c2", true)
	r.connect(t, "r3", "c3", true)
	r.open(t, owner, "r1")
	if _, err := r.b.Open(t.Context(), OpenRequest{Actor: owner2, RunnerID: "r1", Cols: 80, Rows: 24}, newClient()); !errors.Is(err, domain.ErrRunnerBusy) {
		t.Fatalf("second on runner: %v", err)
	}
	r.open(t, owner, "r2")
	if err := r.b.Precheck(t.Context(), owner, "r3"); !errors.Is(err, domain.ErrUserBusy) {
		t.Fatalf("third for owner: %v", err)
	}
	r.open(t, owner2, "r3")
}

// AC: bytes relay both ways; output is acknowledged to the runner only after the client took it; recording gets
// the output (never the input).
func TestRelayAndFlowControl(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rec := &recFake{}
	r.b.Recorder = rec
	side := r.connect(t, "r1", "c1", true)
	h, c := r.open(t, owner, "r1")
	if !h.Recording() {
		t.Fatal("not recording")
	}
	if err := h.Input(t.Context(), []byte("secret-password\n")); err != nil {
		t.Fatal(err)
	}
	var in protocol.TerminalInput
	side.next(t, protocol.TypeTerminalInput, &in)
	if string(in.Data) != "secret-password\n" || in.Session != h.ID() || in.Grant.Signature == "" {
		t.Fatalf("input %+v", in)
	}
	l := Link{RunnerID: "r1", Connection: "c1"}
	r.b.HandleOutput(l, protocol.TerminalOutput{Session: h.ID(), Offset: 0, Data: []byte("hello ")})
	var ack protocol.TerminalAck
	side.next(t, protocol.TypeTerminalAck, &ack)
	r.b.HandleOutput(l, protocol.TerminalOutput{Session: h.ID(), Offset: 6, Data: []byte("world")})
	side.next(t, protocol.TypeTerminalAck, &ack)
	if ack.Offset != 11 {
		t.Fatalf("ack %d", ack.Offset)
	}
	c.mu.Lock()
	got := string(c.out)
	c.mu.Unlock()
	if got != "hello world" {
		t.Fatalf("client got %q", got)
	}
	if err := h.Resize(t.Context(), 120, 40); err != nil {
		t.Fatal(err)
	}
	var rs protocol.TerminalResize
	side.next(t, protocol.TypeTerminalResize, &rs)
	h.Close(domain.ReasonClosed)
	var cl protocol.TerminalClose
	side.next(t, protocol.TypeTerminalClose, &cl)
	if reason, _ := c.waitExit(t); reason != domain.ReasonClosed {
		t.Fatalf("reason %s", reason)
	}
	s := <-r.ev.closes
	if s.BytesIn != 16 || s.BytesOut != 11 {
		t.Fatalf("bytes in %d out %d", s.BytesIn, s.BytesOut)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if string(rec.data) != "hello world" || !rec.closed {
		t.Fatalf("recording %q closed %v", rec.data, rec.closed)
	}
	if err := h.Input(t.Context(), []byte("x")); !errors.Is(err, ErrClosed) {
		t.Fatalf("input after close: %v", err)
	}
}

// AC (never reachable from task flows): runner messages cannot open or reach a session they do not belong to;
// output naming a session of another connection or no session at all is inert.
func TestRunnerMessagesAreInertOutsideTheirSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	side := r.connect(t, "r1", "c1", true)
	other := r.connect(t, "r2", "c2", true)
	h, c := r.open(t, owner, "r1")
	var o protocol.TerminalOpen
	side.next(t, protocol.TypeTerminalOpen, &o)
	r.b.HandleOutput(Link{RunnerID: "r2", Connection: "c2"}, protocol.TerminalOutput{Session: h.ID(), Data: []byte("x")})
	r.b.HandleOutput(Link{RunnerID: "r1", Connection: "old"}, protocol.TerminalOutput{Session: h.ID(), Data: []byte("x")})
	r.b.HandleOutput(Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalOutput{Session: "nope", Data: []byte("x")})
	r.b.HandleExit(Link{RunnerID: "r2", Connection: "c2"}, protocol.TerminalExit{Session: h.ID(), Reason: "exited"})
	if other.count() != 0 || side.count() != 1 {
		t.Fatalf("sent: other %d, side %d", other.count(), side.count())
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.out) != 0 {
		t.Fatal("foreign output reached the client")
	}
	if l, _ := r.b.List(owner, "r1"); len(l) != 1 {
		t.Fatal("session ended by a foreign exit")
	}
}

// The runner's terminal.exit ends the session with its reason; unknown reasons are logged as failed.
func TestRunnerExit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ in, want string }{{"exited", "exited"}, {"disabled", "disabled"}, {"weird\n", "failed"}} {
		r := newRig(t)
		side := r.connect(t, "r1", "c1", true)
		h, cl := r.open(t, owner, "r1")
		r.b.HandleOutput(Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalOutput{Session: h.ID(), Data: []byte("bye")})
		r.b.HandleExit(Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalExit{Session: h.ID(), Reason: c.in, Code: 3})
		if reason, code := cl.waitExit(t); reason != c.want || code != 3 {
			t.Fatalf("%s: exit %s/%d", c.in, reason, code)
		}
		if l, _ := r.b.List(owner, "r1"); len(l) != 0 {
			t.Fatal("still listed")
		}
		<-r.ev.closes
		side.mu.Lock()
		for _, e := range side.sent {
			if e.Type == protocol.TypeTerminalClose {
				t.Fatal("terminal.close sent for a session the runner ended")
			}
		}
		side.mu.Unlock()
	}
}

// AC: idle 15 min / max 60 min enforced on the CP, with a warning frame 1 min before.
func TestIdleAndMaxDuration(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	side := r.connect(t, "r1", "c1", true)
	h, c := r.open(t, owner, "r1")
	r.clock.add(14*time.Minute + 30*time.Second)
	r.b.check()
	r.b.check() // warned once per deadline
	waitFor(t, "warning", func() bool { c.mu.Lock(); defer c.mu.Unlock(); return len(c.warns) == 1 })
	c.mu.Lock()
	if c.warns[0] != "idle_timeout/30s" {
		t.Fatalf("warns %v", c.warns)
	}
	c.mu.Unlock()
	if err := h.Input(t.Context(), []byte("ls\n")); err != nil { // typing moves the idle deadline
		t.Fatal(err)
	}
	r.clock.add(time.Minute)
	r.b.check()
	if l, _ := r.b.List(owner, "r1"); len(l) != 1 {
		t.Fatal("ended despite input")
	}
	r.clock.add(15 * time.Minute)
	r.b.check()
	var cl protocol.TerminalClose
	side.next(t, protocol.TypeTerminalClose, &cl)
	if reason, _ := c.waitExit(t); reason != domain.ReasonIdle {
		t.Fatalf("reason %s", reason)
	}

	h2, c2 := r.open(t, owner, "r1")
	for range 7 { // keep typing for an hour
		r.clock.add(9 * time.Minute)
		if err := h2.Input(t.Context(), []byte("x")); err != nil {
			t.Fatal(err)
		}
		r.b.check()
	}
	if reason, _ := c2.waitExit(t); reason != domain.ReasonMax {
		t.Fatalf("reason %s", reason)
	}
}

// The runner's connection ending ends its sessions (the shells are gone with it).
func TestLinkLossEndsSessions(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	_, c := r.open(t, owner, "r1")
	r.cancel["c1"]()
	if reason, _ := c.waitExit(t); reason != domain.ReasonLinkLost {
		t.Fatalf("reason %s", reason)
	}
	if err := r.b.Precheck(t.Context(), owner, "r1"); !errors.Is(err, domain.ErrOffline) {
		t.Fatalf("precheck %v", err)
	}
}

// AC: open sessions are visible on the runner page and killable by the Owner (only).
func TestListAndKill(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	side := r.connect(t, "r1", "c1", true)
	h, c := r.open(t, owner, "r1")
	if _, err := r.b.List(member, "r1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal(err)
	}
	if err := r.b.Kill(member, "r1", h.ID()); !errors.Is(err, domain.ErrForbidden) {
		t.Fatal(err)
	}
	if err := r.b.Kill(owner, "r2", h.ID()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal(err)
	}
	l, err := r.b.List(owner, "r1")
	if err != nil || len(l) != 1 || l[0].Login != "owner" || l[0].ClientIP != "203.0.113.7" {
		t.Fatalf("list %+v %v", l, err)
	}
	if err := r.b.Kill(owner2, "r1", h.ID()); err != nil {
		t.Fatal(err)
	}
	var cl protocol.TerminalClose
	side.next(t, protocol.TypeTerminalClose, &cl)
	if reason, _ := c.waitExit(t); reason != domain.ReasonKilled {
		t.Fatalf("reason %s", reason)
	}
}

// A runner ignoring flow control or skipping bytes loses the session, not the Control Plane's memory.
func TestMisbehavingOutputEndsTheSession(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		outs []protocol.TerminalOutput
		want string
	}{
		"offset gap": {[]protocol.TerminalOutput{{Offset: 5, Data: []byte("x")}}, domain.ReasonFailed},
		"too big":    {[]protocol.TerminalOutput{{Data: make([]byte, protocol.TerminalChunk+1)}}, domain.ReasonFailed},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t)
			r.connect(t, "r1", "c1", true)
			h, cl := r.open(t, owner, "r1")
			for _, o := range c.outs {
				o.Session = h.ID()
				r.b.HandleOutput(Link{RunnerID: "r1", Connection: "c1"}, o)
			}
			if reason, _ := cl.waitExit(t); reason != c.want {
				t.Fatalf("reason %s", reason)
			}
		})
	}
}

// Overflow: a client that does not read lets at most one window pile up before the session is ended.
func TestOverflowEndsTheSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	block := make(chan struct{})
	c := &blockingClient{fakeClient: newClient(), block: block}
	h, err := r.b.Open(t.Context(), OpenRequest{Actor: owner, RunnerID: "r1", Cols: 80, Rows: 24}, c)
	if err != nil {
		t.Fatal(err)
	}
	l := Link{RunnerID: "r1", Connection: "c1"}
	var off int64
	chunk := make([]byte, protocol.TerminalChunk)
	// The writer may take up to one window+chunk before it blocks; another window+chunk more must overflow.
	for i := 0; i < 3*protocol.TerminalWindow/protocol.TerminalChunk; i++ {
		r.b.HandleOutput(l, protocol.TerminalOutput{Session: h.ID(), Offset: off, Data: chunk})
		off += int64(len(chunk))
	}
	close(block)
	if reason, _ := c.waitExit(t); reason != domain.ReasonOverflow {
		t.Fatalf("reason %s", reason)
	}
}

type blockingClient struct {
	*fakeClient
	block chan struct{}
}

func (c *blockingClient) Output(ctx context.Context, b []byte) error {
	<-c.block
	return c.fakeClient.Output(ctx, b)
}

// A failing audit write fails the open: no unaudited session.
func TestOpenFailsWithoutAudit(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	side := r.connect(t, "r1", "c1", true)
	r.ev.fail = errors.New("disk full")
	if _, err := r.b.Open(t.Context(), OpenRequest{Actor: owner, RunnerID: "r1", Cols: 80, Rows: 24}, newClient()); err == nil {
		t.Fatal("opened")
	}
	if side.count() != 0 {
		t.Fatal("terminal.open sent")
	}
	if l, _ := r.b.List(owner, "r1"); len(l) != 0 {
		t.Fatal("slot leaked")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// Review fix: the client hears "opened" before anything the runner sends, even an immediate refusal.
func TestClientIsToldOpenedFirst(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	h, c := r.open(t, owner, "r1")
	r.b.HandleOutput(Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalOutput{Session: h.ID(), Data: []byte("x")})
	r.b.HandleExit(Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalExit{Session: h.ID(), Reason: "refused", Code: -1})
	c.waitExit(t)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.order) == 0 || c.order[0] != "opened" || c.order[len(c.order)-1] != "exit" {
		t.Fatalf("order %v", c.order)
	}
}

// With --terminal-recording on, a session that cannot be recorded is refused (fail closed) and frees its slot.
func TestRecordingFailureRefusesTheSession(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.b.Recorder = &recFake{fail: errors.New("disk full")}
	side := r.connect(t, "r1", "c1", true)
	if _, err := r.b.Open(t.Context(), OpenRequest{Actor: owner, RunnerID: "r1", Cols: 80, Rows: 24}, newClient()); !errors.Is(err, domain.ErrRecording) {
		t.Fatalf("open: %v", err)
	}
	if side.count() != 0 {
		t.Fatal("terminal.open sent")
	}
	if err := r.b.Precheck(t.Context(), owner, "r1"); err != nil {
		t.Fatalf("slot leaked: %v", err)
	}
}

// Review fix: the gateway dispatches capabilities concurrently with Attach; a flag that arrives first is kept.
func TestCapabilitiesBeforeAttach(t *testing.T) {
	t.Parallel()
	r2 := newRig(t)
	r2.b.SetTerminal("r1", "c9", true)
	side := newRunnerSide()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { r2.b.Attach(ctx, Link{RunnerID: "r1", Connection: "c9", Send: side.send}); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, "attach with the early flag", func() bool { return r2.b.Precheck(t.Context(), owner, "r1") == nil })
}

// Once the broker stops, no session can be opened.
func TestNoOpenAfterShutdown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.connect(t, "r1", "c1", true)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { r.b.Run(ctx); close(stopped) }()
	_, c := r.open(t, owner, "r1")
	cancel()
	<-stopped
	if reason, _ := c.waitExit(t); reason != domain.ReasonShutdown {
		t.Fatalf("reason %s", reason)
	}
	if _, err := r.b.Open(t.Context(), OpenRequest{Actor: owner, RunnerID: "r1", Cols: 80, Rows: 24}, newClient()); !errors.Is(err, ErrStopping) {
		t.Fatalf("open after stop: %v", err)
	}
}

// waitLimit bounds every wait in these tests; generous for a loaded CI machine under -race.
const waitLimit = 30 * time.Second
