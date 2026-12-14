package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

// fakeConn is an authorized link that hands over what was sent.
type fakeConn struct {
	grants []string
	got    chan protocol.CLIStatus
	fail   error
}

func (f *fakeConn) Wait(ctx context.Context) error                            { <-ctx.Done(); return nil }
func (f *fakeConn) SetHandler(func(context.Context, protocol.Envelope) error) {}
func (f *fakeConn) Authorized() protocol.Authorized {
	return protocol.Authorized{Capabilities: f.grants}
}
func (f *fakeConn) Send(_ context.Context, typ string, payload any) error {
	if typ != protocol.TypeCLIStatus {
		panic(typ)
	}
	if f.fail != nil {
		return f.fail
	}
	f.got <- payload.(protocol.CLIStatus)
	return nil
}

type fakeSource struct {
	mu       sync.Mutex
	fp       string
	login    string
	inspects int
}

func (f *fakeSource) Fingerprint() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fp
}

func (f *fakeSource) Inspect(context.Context) protocol.CLIStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspects++
	return protocol.CLIStatus{Layout: protocol.LayoutUser,
		CLIs: []protocol.CLIState{{Name: "claude", Installed: true, Login: f.login}}}
}

func (f *fakeSource) set(fp, login string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fp, f.login = fp, login
}

func (f *fakeSource) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inspects
}

type harness struct {
	src   *fakeSource
	r     *Reporter
	ticks chan time.Time
	mu    sync.Mutex
	now   time.Time
}

func newHarness() *harness {
	h := &harness{src: &fakeSource{fp: "a", login: protocol.LoginSignedOut}, ticks: make(chan time.Time), now: t0}
	h.r = &Reporter{Source: h.src, Now: func() time.Time { h.mu.Lock(); defer h.mu.Unlock(); return h.now },
		tick: func(time.Duration) (<-chan time.Time, func()) { return h.ticks, func() {} }}
	return h
}

func (h *harness) advance(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now = h.now.Add(d)
}

// connect serves a link until stop.
func (h *harness) connect(t *testing.T, c *fakeConn) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- h.r.Serve(ctx, c) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}

func granted() *fakeConn {
	return &fakeConn{grants: []string{protocol.GrantCLIStatus}, got: make(chan protocol.CLIStatus, 8)}
}

// An older Control Plane closes the link on an unknown type: without the grant no CLI is asked and nothing is sent.
func TestReporterIsSilentWithoutTheGrant(t *testing.T) {
	t.Parallel()
	h := newHarness()
	c := &fakeConn{grants: []string{protocol.GrantMetrics}}
	if err := h.r.Serve(t.Context(), c); err != nil || h.src.count() != 0 {
		t.Fatalf("err %v, %d inspections", err, h.src.count())
	}
}

// The status is sent on connect, at once when a login appears (no runner restart) and again every interval.
func TestReporterSendsOnConnectOnChangeAndOnTheInterval(t *testing.T) {
	t.Parallel()
	h := newHarness()
	c := granted()
	stop := h.connect(t, c)
	defer stop()
	if st := <-c.got; st.CLIs[0].Login != protocol.LoginSignedOut {
		t.Fatalf("on connect %+v", st)
	}
	h.ticks <- t0 // nothing changed, not due
	h.src.set("b", protocol.LoginSignedIn)
	h.ticks <- t0
	if st := <-c.got; st.CLIs[0].Login != protocol.LoginSignedIn {
		t.Fatalf("after the login %+v", st)
	}
	h.ticks <- t0
	if n := h.src.count(); n != 2 {
		t.Fatalf("%d inspections without a change", n)
	}
	h.src.set("b", protocol.LoginSignedOut) // a change no file shows (a keychain)
	h.advance(protocol.CLIStatusIntervalSeconds * time.Second)
	h.ticks <- t0
	if st := <-c.got; st.CLIs[0].Login != protocol.LoginSignedOut {
		t.Fatalf("on the interval %+v", st)
	}
}

// A flapping link resends the cached status instead of running the CLIs on every reconnect.
func TestReporterReusesAFreshStatusOnReconnect(t *testing.T) {
	t.Parallel()
	h := newHarness()
	for range 3 {
		c := granted()
		stop := h.connect(t, c)
		<-c.got
		stop()
	}
	if n := h.src.count(); n != 1 {
		t.Fatalf("%d inspections", n)
	}
	h.advance(protocol.CLIStatusIntervalSeconds * time.Second)
	c := granted()
	stop := h.connect(t, c)
	<-c.got
	stop()
	if n := h.src.count(); n != 2 {
		t.Fatalf("a stale status was resent (%d inspections)", n)
	}
}

func TestReporterReturnsASendFailure(t *testing.T) {
	t.Parallel()
	h := newHarness()
	c := granted()
	c.fail = errors.New("link down")
	if err := h.r.Serve(t.Context(), c); !errors.Is(err, c.fail) {
		t.Fatalf("err %v", err)
	}
}

// KIN-290: a CLI install's progress and outcome are sent at once, without asking the CLIs again, and with every status.
func TestReporterSendsTheInstallAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness()
	changed := make(chan struct{}, 1)
	var mu sync.Mutex
	var cur *protocol.CLIInstallState
	h.r.Changed, h.r.Install = changed, func() *protocol.CLIInstallState { mu.Lock(); defer mu.Unlock(); return cur }
	c := granted()
	stop := h.connect(t, c)
	if st := <-c.got; st.Install != nil {
		t.Fatalf("on connect %+v", st)
	}
	mu.Lock()
	cur = &protocol.CLIInstallState{RequestID: "q1", CLI: "codex", Phase: protocol.InstallDownloading, Percent: 10}
	mu.Unlock()
	changed <- struct{}{}
	if st := <-c.got; st.Install == nil || st.Install.Percent != 10 || h.src.count() != 1 {
		t.Fatalf("progress %+v, %d inspections", st.Install, h.src.count())
	}
	stop()
	c = granted()
	stop = h.connect(t, c)
	defer stop()
	if st := <-c.got; st.Install == nil || st.Install.RequestID != "q1" {
		t.Fatalf("after a reconnect %+v", st.Install)
	}
}
