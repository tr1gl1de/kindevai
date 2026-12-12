package httpapi

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/recording"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

var (
	ownerP  = auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	memberP = auth.Principal{UserID: "u2", Login: "member"}
)

type approved struct{}

func (approved) Approved(_ context.Context, id string) (bool, error) {
	if id == "nope" {
		return false, domain.ErrNotFound
	}
	return true, nil
}

type events struct{}

func (events) Opened(context.Context, domain.Session, bool) error { return nil }
func (events) Closed(context.Context, domain.Session, string, int, time.Time) error {
	return nil
}

// stepUp counts consumed grants; granted decides whether the session has one.
type stepUp struct {
	granted  atomic.Bool
	consumed atomic.Int64
	scopes   sync.Map
}

func (s *stepUp) require(scope func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.scopes.Store(scope(r), true)
		if !s.granted.CompareAndSwap(true, false) { // single use
			http.Error(w, `{"error":"step_up_required"}`, http.StatusForbidden)
			return
		}
		s.consumed.Add(1)
		next.ServeHTTP(w, r)
	})
}

type env struct {
	srv     *httptest.Server
	broker  *app.Broker
	step    *stepUp
	runner  chan protocol.Envelope
	who     atomic.Pointer[auth.Principal]
	recRoot string
}

func newEnv(t *testing.T, withStepUp bool) *env {
	t.Helper()
	return newEnvWith(t, withStepUp, nil)
}

// newEnvWith lets a test configure the handler (e.g. its public origins) before the server starts.
func newEnvWith(t *testing.T, withStepUp bool, configure func(*Handler)) *env {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(nil)
	e := &env{step: &stepUp{}, runner: make(chan protocol.Envelope, 64), recRoot: t.TempDir()}
	var n atomic.Int64
	e.broker = &app.Broker{Key: priv, Runners: approved{}, Events: events{}, NewID: func() string {
		return fmt.Sprintf("s%d", n.Add(1))
	}}
	p := ownerP
	e.who.Store(&p)
	h := &Handler{Broker: e.broker, Recordings: &recording.Store{Root: e.recRoot}, WriteTimeout: 5 * time.Second}
	if withStepUp {
		h.StepUp = e.step.require
	}
	if configure != nil {
		configure(h)
	}
	mux := http.NewServeMux()
	h.Register(mux)
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), *e.who.Load())))
	}))
	t.Cleanup(e.srv.Close)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.broker.Attach(ctx, app.Link{RunnerID: "r1", Connection: "c1", Send: func(_ context.Context, typ string, payload any) error {
			b, _ := json.Marshal(payload)
			e.runner <- protocol.Envelope{Type: typ, Payload: b}
			return nil
		}})
		close(done)
	}()
	t.Cleanup(func() { cancel(); <-done })
	deadline := time.Now().Add(5 * time.Second)
	for { // wait until the link is attached, then advertise the terminal capability
		e.broker.SetTerminal("r1", "c1", true)
		if e.broker.Precheck(t.Context(), ownerP, "r1") == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("link not attached")
		}
		time.Sleep(time.Millisecond)
	}
	return e
}

// do sends a request through the server's own client. Never http.DefaultClient: closing any httptest server closes the
// idle connections of the shared http.DefaultTransport, which can break a parallel test's request (KIN-286).
func (e *env) do(ctx context.Context, method, path string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, e.srv.URL+path, nil)
	if err != nil {
		return nil, err
	}
	return e.srv.Client().Do(req)
}

func (e *env) as(p auth.Principal) { e.who.Store(&p) }

func (e *env) wsURL(path string) string { return "ws" + strings.TrimPrefix(e.srv.URL, "http") + path }

func (e *env) dial(t *testing.T, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return e.dialHost(t, origin, "")
}

// dialHost sends another Host header, as a reverse proxy that rewrites Host to the upstream address does.
func (e *env) dialHost(t *testing.T, origin, host string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	hdr := http.Header{}
	if origin != "" {
		hdr.Set("Origin", origin)
	}
	c, resp, err := websocket.Dial(t.Context(), e.wsURL("/api/runners/r1/terminal?cols=100&rows=30"), &websocket.DialOptions{
		HTTPClient: e.srv.Client(), HTTPHeader: hdr, Host: host})
	if c != nil {
		t.Cleanup(func() { _ = c.CloseNow() })
	}
	return c, resp, err
}

func (e *env) next(t *testing.T, typ string, v any) {
	t.Helper()
	for {
		select {
		case m := <-e.runner:
			if m.Type == typ {
				if err := json.Unmarshal(m.Payload, v); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s", typ)
		}
	}
}

func status(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

// AC: Owner-only — Project Admin/Member/Viewer get 403 on every terminal endpoint, before any step-up is used.
func TestOwnerOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	e.as(memberP)
	if _, resp, err := e.dial(t, e.srv.URL); err == nil || status(resp) != http.StatusForbidden {
		t.Fatalf("ws as member: %v %d", err, status(resp))
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/runners/r1/terminal/status"}, {"GET", "/api/runners/r1/terminal/sessions"},
		{"DELETE", "/api/runners/r1/terminal/sessions/s1"}, {"GET", "/api/runners/r1/terminal/recordings"},
		{"GET", "/api/runners/r1/terminal/recordings/s1"},
	} {
		resp, err := e.do(t.Context(), c.method, c.path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s: %d", c.method, c.path, resp.StatusCode)
		}
	}
	if e.step.consumed.Load() != 0 {
		t.Fatal("a member's request used up the step-up grant")
	}
}

// AC: same-origin check (CSRF-safe): a foreign or missing Origin never reaches the step-up or the runner.
func TestCrossOriginRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	for _, origin := range []string{"https://evil.example", ""} {
		if _, resp, err := e.dial(t, origin); err == nil || status(resp) != http.StatusForbidden {
			t.Fatalf("origin %q: %v %d", origin, err, status(resp))
		}
	}
	if e.step.consumed.Load() != 0 || len(e.runner) != 0 {
		t.Fatal("cross-origin request reached the step-up or the runner")
	}
}

// AC (KIN-140, follow-up of KIN-139): behind a reverse proxy that rewrites Host to the upstream address, the page's
// origin is one of --public-url's, not the request's Host: such an origin is accepted, a foreign one or the same host
// over another scheme still is not.
func TestPublicOriginBehindProxy(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, true, func(h *Handler) {
		h.PublicOrigins = []string{"https://kindevai.example.com", "https://ops.example.com:8443"}
	})
	const upstream = "127.0.0.1:8080"
	for _, origin := range []string{"https://evil.example", "http://kindevai.example.com", "https://kindevai.example.com.evil.example", ""} {
		e.step.granted.Store(true)
		if _, resp, err := e.dialHost(t, origin, upstream); err == nil || status(resp) != http.StatusForbidden {
			t.Fatalf("origin %q behind the proxy: %v %d", origin, err, status(resp))
		}
	}
	if e.step.consumed.Load() != 0 {
		t.Fatal("a foreign origin used up the step-up grant")
	}
	for _, origin := range []string{"https://kindevai.example.com", "https://OPS.example.com:8443"} {
		e.step.granted.Store(true)
		c, _, err := e.dialHost(t, origin, upstream)
		if err != nil {
			t.Fatalf("public origin %q: %v", origin, err)
		}
		var opened OpenedFrame
		if _, b, err := c.Read(t.Context()); err != nil || json.Unmarshal(b, &opened) != nil || opened.Type != "opened" {
			t.Fatalf("public origin %q: opened %s %v", origin, b, err)
		}
		var o protocol.TerminalOpen
		e.next(t, protocol.TypeTerminalOpen, &o)
		_ = c.Close(websocket.StatusNormalClosure, "")
		var cl protocol.TerminalClose
		e.next(t, protocol.TypeTerminalClose, &cl)
		waitNoSessions(t, e)
	}
}

// AC: a fresh step-up for terminal:<runner> is required; without the step-up wiring the terminal fails closed.
func TestStepUpRequired(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	if _, resp, err := e.dial(t, e.srv.URL); err == nil || status(resp) != http.StatusForbidden {
		t.Fatalf("no grant: %v %d", err, status(resp))
	}
	if _, ok := e.step.scopes.Load("terminal:r1"); !ok {
		t.Fatal("wrong step-up scope")
	}
	closed := newEnv(t, false)
	if _, resp, err := closed.dial(t, closed.srv.URL); err == nil || status(resp) != http.StatusForbidden {
		t.Fatalf("no step-up wiring: %v %d", err, status(resp))
	}
	if len(e.runner)+len(closed.runner) != 0 {
		t.Fatal("terminal.open sent without step-up")
	}
}

// A refused precondition (offline, disabled, busy) answers before the step-up, so the grant is not burnt.
func TestPreconditionsBeforeStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	e.broker.SetTerminal("r1", "c1", false)
	if _, resp, err := e.dial(t, e.srv.URL); err == nil || status(resp) != http.StatusConflict {
		t.Fatalf("disabled: %v %d", err, status(resp))
	}
	if e.step.consumed.Load() != 0 {
		t.Fatal("grant consumed")
	}
	resp, err := e.do(t.Context(), http.MethodGet, "/api/runners/r1/terminal/status")
	if err != nil {
		t.Fatal(err)
	}
	var st StatusView
	_ = json.NewDecoder(resp.Body).Decode(&st)
	_ = resp.Body.Close()
	if st.Available || st.Error != "terminal_disabled" || !st.Recording {
		t.Fatalf("status %+v", st)
	}
}

// AC: the WebSocket relays to the runner channel: opened frame, keystrokes → terminal.input, terminal.output →
// binary frames, terminal.exit → exit frame; the session is listed and killable meanwhile.
func TestSessionRelay(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	c, _, err := e.dial(t, e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := c.Read(t.Context())
	var opened OpenedFrame
	if err != nil || json.Unmarshal(b, &opened) != nil || opened.Type != "opened" || opened.RunnerID != "r1" ||
		opened.IdleTimeoutSeconds != 900 || opened.MaxDurationSeconds != 3600 {
		t.Fatalf("opened %s %v", b, err)
	}
	var o protocol.TerminalOpen
	e.next(t, protocol.TypeTerminalOpen, &o)
	if o.Session != opened.Session || o.Cols != 100 || o.Rows != 30 {
		t.Fatalf("open %+v", o)
	}
	if err := c.Write(t.Context(), websocket.MessageBinary, []byte("whoami\n")); err != nil {
		t.Fatal(err)
	}
	var in protocol.TerminalInput
	e.next(t, protocol.TypeTerminalInput, &in)
	if string(in.Data) != "whoami\n" {
		t.Fatalf("input %q", in.Data)
	}
	_ = c.Write(t.Context(), websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`))
	var rs protocol.TerminalResize
	e.next(t, protocol.TypeTerminalResize, &rs)
	if rs.Cols != 120 || rs.Rows != 40 {
		t.Fatalf("resize %+v", rs)
	}
	e.broker.HandleOutput(app.Link{RunnerID: "r1", Connection: "c1"}, protocol.TerminalOutput{Session: o.Session, Data: []byte("root\n")})
	typ, b, err := c.Read(t.Context())
	if err != nil || typ != websocket.MessageBinary || string(b) != "root\n" {
		t.Fatalf("output %v %q %v", typ, b, err)
	}
	resp, err := e.do(t.Context(), http.MethodGet, "/api/runners/r1/terminal/sessions")
	if err != nil {
		t.Fatal(err)
	}
	var list []SessionView
	_ = json.NewDecoder(resp.Body).Decode(&list)
	_ = resp.Body.Close()
	if len(list) != 1 || list[0].ID != o.Session || list[0].Login != "owner" || list[0].BytesIn != 7 {
		t.Fatalf("sessions %+v", list)
	}
	resp, err = e.do(t.Context(), http.MethodDelete, "/api/runners/r1/terminal/sessions/"+o.Session)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("kill %v %v", resp, err)
	}
	_ = resp.Body.Close()
	_, b, err = c.Read(t.Context())
	if err != nil || !strings.Contains(string(b), `"reason":"killed"`) {
		t.Fatalf("exit frame %s %v", b, err)
	}
	if _, _, err := c.Read(t.Context()); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close %v", err)
	}
}

// KIN-286: a parallel test closing its httptest server must not break this test's request. net/http returns the
// connection of a bodiless response (the 204 of a kill) to the idle pool before it hands the response to the caller;
// PutIdleConn runs exactly in between, so the neighbour closes there.
func TestKillSurvivesNeighbourServerClose(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	if _, _, err := e.dial(t, e.srv.URL); err != nil {
		t.Fatal(err)
	}
	var o protocol.TerminalOpen
	e.next(t, protocol.TypeTerminalOpen, &o)
	neighbour := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(neighbour.Close)
	var conn net.Conn
	connErr := errors.New("the connection was not returned to the idle pool")
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{
		GotConn: func(i httptrace.GotConnInfo) { conn = i.Conn },
		PutIdleConn: func(error) {
			neighbour.Close()
			connErr = conn.SetDeadline(time.Time{}) // fails if the close above took this request's connection along
		},
	})
	resp, err := e.do(ctx, http.MethodDelete, "/api/runners/r1/terminal/sessions/"+o.Session)
	if err != nil {
		t.Fatalf("kill: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("kill = %d", resp.StatusCode)
	}
	if connErr != nil {
		t.Fatalf("connection after the neighbour closed: %v", connErr)
	}
}

// The browser closing its socket closes the session on the runner.
func TestBrowserCloseEndsTheSession(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	e.step.granted.Store(true)
	c, _, err := e.dial(t, e.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var o protocol.TerminalOpen
	e.next(t, protocol.TypeTerminalOpen, &o)
	_ = c.Close(websocket.StatusNormalClosure, "")
	var cl protocol.TerminalClose
	e.next(t, protocol.TypeTerminalClose, &cl)
	if cl.Session != o.Session {
		t.Fatalf("close %+v", cl)
	}
}

// AC: recordings are downloadable by the Owner only, never by path traversal.
func TestRecordingDownload(t *testing.T) {
	t.Parallel()
	e := newEnv(t, true)
	st := &recording.Store{Root: e.recRoot}
	r, _ := st.Start("r1", "s9", 80, 24, time.Unix(1_800_000_000, 0))
	r.Write(time.Unix(1_800_000_001, 0), []byte("out"))
	_ = r.Close()
	resp, err := e.do(t.Context(), http.MethodGet, "/api/runners/r1/terminal/recordings")
	if err != nil {
		t.Fatal(err)
	}
	var v RecordingsView
	_ = json.NewDecoder(resp.Body).Decode(&v)
	_ = resp.Body.Close()
	if !v.Enabled || len(v.Recordings) != 1 || v.Recordings[0].Session != "s9" {
		t.Fatalf("recordings %+v", v)
	}
	resp, err = e.do(t.Context(), http.MethodGet, "/api/runners/r1/terminal/recordings/s9")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-asciicast" ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(string(body), `"o","out"`) {
		t.Fatalf("download %d %v %s", resp.StatusCode, resp.Header, body)
	}
	resp, err = e.do(t.Context(), http.MethodGet, "/api/runners/r1/terminal/recordings/..%2f..%2fx")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("traversal %d", resp.StatusCode)
	}
}

// waitNoSessions waits until the runner's session limit is free again.
func waitNoSessions(t *testing.T, e *env) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if l, err := e.broker.List(ownerP, "r1"); err == nil && len(l) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("session still open")
		}
		time.Sleep(time.Millisecond)
	}
}
