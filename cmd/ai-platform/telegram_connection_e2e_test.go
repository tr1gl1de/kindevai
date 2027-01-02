package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var telegramAPIs sync.Map // data dir -> Bot API base of the served Control Plane

func init() {
	telegramAPIFor = func(dataDir string) string {
		v, _ := telegramAPIs.Load(dataDir)
		base, _ := v.(string)
		return base
	}
}

// tgCall is one Bot API call the stand-in received.
type tgCall struct {
	method   string // getUpdates, sendMessage, …
	viaProxy bool
	offset   string // of getUpdates
	ended    bool   // a getUpdates long poll the caller hung up on
}

// tgBotAPI is a Bot API stand-in for a served Control Plane. getUpdates is a long poll: it answers at once only with
// an update the caller has not confirmed yet (first a callback nobody waits for, later a press of the first button of
// the first message it was sent) and otherwise holds the request until the caller hangs up.
type tgBotAPI struct {
	token   string
	presser int64

	mu    sync.Mutex
	calls []tgCall
	sent  []map[string]any
	noise bool // update 41 is still to be delivered
}

const (
	tgNoiseUpdate = 41
	tgPressUpdate = 42
)

func (f *tgBotAPI) record(c tgCall) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	return len(f.calls) - 1
}

// count is how many calls of method came through the proxy (or directly) since the call numbered from.
func (f *tgBotAPI) count(from int, method string, viaProxy bool) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls[from:] {
		if c.method == method && c.viaProxy == viaProxy {
			n++
		}
	}
	return n
}

func (f *tgBotAPI) mark() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *tgBotAPI) snapshot() []tgCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// pending is the update a getUpdates with offset must return now, or nil.
func (f *tgBotAPI) pending(offset int) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noise && offset <= tgNoiseUpdate {
		return []map[string]any{{"update_id": tgNoiseUpdate, "callback_query": map[string]any{
			"id": "noise", "from": map[string]any{"id": f.presser}, "data": "nobody-waits-for-this"}}}
	}
	if len(f.sent) == 0 || offset > tgPressUpdate {
		return nil
	}
	kb, _ := f.sent[0]["reply_markup"].(map[string]any)
	rows, _ := kb["inline_keyboard"].([]any)
	if len(rows) == 0 {
		return nil
	}
	data := rows[0].([]any)[0].(map[string]any)["callback_data"]
	return []map[string]any{{"update_id": tgPressUpdate, "callback_query": map[string]any{
		"id": "press-1", "from": map[string]any{"id": f.presser}, "data": data}}}
}

func (f *tgBotAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+f.token+"/")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"ok":false,"description":"Not Found"}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	i := f.record(tgCall{method: method, viaProxy: r.Header.Get("X-Test-Proxy") != "", offset: r.URL.Query().Get("offset")})
	switch method {
	case "getMe":
		_, _ = io.WriteString(w, `{"ok":true,"result":{"id":1,"is_bot":true,"username":"kindev_test_bot"}}`)
	case "sendMessage":
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		f.mu.Lock()
		f.sent = append(f.sent, m)
		f.mu.Unlock()
		_, _ = io.WriteString(w, `{"ok":true,"result":{"message_id":1}}`)
	case "answerCallbackQuery":
		_, _ = io.WriteString(w, `{"ok":true,"result":true}`)
	case "getUpdates":
		offset := 0
		if v := r.URL.Query().Get("offset"); v != "" {
			_ = json.Unmarshal([]byte(v), &offset)
		}
		deadline := time.After(20 * time.Second)
		for {
			if u := f.pending(offset); u != nil {
				if u[0]["update_id"] == tgNoiseUpdate {
					f.mu.Lock()
					f.noise = false
					f.mu.Unlock()
				}
				res, _ := json.Marshal(u)
				_, _ = io.WriteString(w, `{"ok":true,"result":`+string(res)+`}`)
				return
			}
			select {
			case <-r.Context().Done():
				f.mu.Lock()
				f.calls[i].ended = true
				f.mu.Unlock()
				return
			case <-deadline:
				_, _ = io.WriteString(w, `{"ok":true,"result":[]}`)
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// tgForwardProxy is an HTTP proxy that relays only with the right login and password (407 otherwise) and marks what
// it relayed, so the Bot API stand-in can tell a proxied call from a direct one.
type tgForwardProxy struct {
	user, password string
	relay          http.RoundTripper // its own transport: another test closing its server must not break a relay

	mu      sync.Mutex
	refused int
}

func (p *tgForwardProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() { // a client that talks to the proxy as if it were the API
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(p.user+":"+p.password))
	if r.Header.Get("Proxy-Authorization") != want {
		p.mu.Lock()
		p.refused++
		p.mu.Unlock()
		w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	out.Header.Del("Proxy-Authorization")
	out.Header.Set("X-Test-Proxy", "1")
	resp, err := p.relay.RoundTrip(out)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// startTelegramServer serves a Control Plane whose Bot API is api, with a bot configured and the Owner linked to the
// Telegram account that presses the buttons.
func startTelegramServer(t *testing.T, api *tgBotAPI) *secServer {
	t.Helper()
	apiSrv := httptest.NewServer(api)
	t.Cleanup(apiSrv.Close)
	dir := t.TempDir()
	telegramAPIs.Store(dir, apiSrv.URL)
	t.Cleanup(func() { telegramAPIs.Delete(dir) })
	base, stop := startServe(t, dir, "--public-url", secPublicURL)
	t.Cleanup(stop)
	tok, err := os.ReadFile(filepath.Join(dir, "secrets", "setup-token"))
	if err != nil {
		t.Fatal(err)
	}
	s := &secServer{dir: dir, base: base}
	s.owner = s.client(t)
	s.owner.must(201, "POST", "/api/setup", map[string]string{"token": strings.TrimSpace(string(tok)), "login": "owner",
		"password": secOwnerPass, "platformName": "Acme"})
	s.owner.must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	s.owner.stepUpPass = secOwnerPass
	s.owner.must(200, "PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_test_bot",
		"appShortName": "app", "botToken": api.token})
	s.owner.must(200, "POST", "/api/telegram/link/web", map[string]string{
		"tgAuthResult": tgWebAuth(api.token, api.presser, time.Now()), "password": secOwnerPass})
	return s
}

// tgEventually waits until ok holds.
func tgEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// checkConnection presses "Check connection" and waits for the stored result.
func checkConnection(t *testing.T, c *secClient) map[string]any {
	t.Helper()
	r := c.must(http.StatusAccepted, "POST", "/api/telegram/connection-check", nil)
	queued, _ := r.body["check"].(map[string]any)
	if queued["state"] != "pending" || queued["id"] == "" {
		t.Fatalf("a requested check = %s, want pending", r.raw)
	}
	var check map[string]any
	tgEventually(t, "the connection check's result", func() bool {
		check, _ = c.must(200, "GET", "/api/telegram/connection-check", nil).body["check"].(map[string]any)
		return check["id"] == queued["id"] && check["state"] != "pending"
	})
	return check
}

// AC: the Owner saves the update mode and the proxy in the panel and the running poller and sender follow without a
// restart: the long poll in flight ends, the next getUpdates goes through the proxy with the same offset, messages,
// callback answers and the connection check go through it too, and removing the proxy returns them to the direct
// connection. The connection check runs in the outbox and its result is stored with a reason code. The proxy
// password is never returned.
func TestTelegramConnectionAppliesToRunningPollerAndSenderEndToEnd(t *testing.T) {
	t.Parallel()
	const proxyPassword = "s3cr3t-proxy-pass"
	api := &tgBotAPI{token: secBotToken, presser: 5151, noise: true}
	relay := &http.Transport{}
	t.Cleanup(relay.CloseIdleConnections)
	proxy := &tgForwardProxy{user: "kindev", password: proxyPassword, relay: relay}
	proxySrv := httptest.NewServer(proxy)
	t.Cleanup(proxySrv.Close)
	s := startTelegramServer(t, api)

	// On demand and nothing pending: the bot is configured, yet nobody polls.
	if v := s.owner.must(200, "GET", "/api/telegram/connection", nil); v.body["updateMode"] != "on_demand" || v.body["proxyUrl"] != "" {
		t.Fatalf("default connection = %s", v.raw)
	}
	time.Sleep(150 * time.Millisecond)
	if n := api.count(0, "getUpdates", false) + api.count(0, "getUpdates", true); n != 0 {
		t.Fatalf("polled %d times on demand with nothing pending", n)
	}

	// Mode "always", no proxy: the running poller starts polling directly and moves past update 41.
	s.owner.must(200, "PUT", "/api/telegram/connection", map[string]any{"updateMode": "always"})
	held := func(viaProxy bool) func() bool {
		return func() bool {
			calls := api.snapshot()
			if len(calls) == 0 {
				return false
			}
			last := calls[len(calls)-1]
			return last.method == "getUpdates" && last.viaProxy == viaProxy && last.offset == "42" && !last.ended
		}
	}
	tgEventually(t, "a direct long poll past update 41", held(false))
	if n := api.count(0, "getUpdates", true); n != 0 {
		t.Fatalf("%d polls went through a proxy before one was saved", n)
	}
	direct := len(api.snapshot()) - 1

	// The proxy is saved while that long poll is open.
	saved := s.owner.must(200, "PUT", "/api/telegram/connection", map[string]any{"updateMode": "always",
		"proxyUrl": proxySrv.URL, "proxyUsername": "kindev", "proxyPassword": proxyPassword})
	if saved.body["proxyUrl"] != proxySrv.URL || saved.body["proxyCredentialsSet"] != true || strings.Contains(saved.raw, proxyPassword) {
		t.Fatalf("saved connection = %s", saved.raw)
	}
	if v := s.owner.must(200, "GET", "/api/telegram/connection", nil); strings.Contains(v.raw, proxyPassword) || strings.Contains(v.raw, `"kindev"`) {
		t.Fatalf("the connection view shows the proxy credentials: %s", v.raw)
	}
	tgEventually(t, "the long poll through the proxy with the same offset", held(true))
	if calls := api.snapshot(); !calls[direct].ended {
		t.Fatalf("the direct long poll was not ended by the new settings: %+v", calls[direct])
	}
	switched := api.mark()

	// The sender and the callback answer follow: a Telegram step-up goes out and its press comes back through the proxy.
	if r := s.owner.call("POST", "/api/auth/step-up", map[string]string{"method": "telegram", "scope": "integration_secret:telegram", "lang": "en"}); r.code/100 != 2 {
		t.Fatalf("starting a Telegram step-up = %d %s", r.code, r.raw)
	}
	tgEventually(t, "the message and the callback answer through the proxy", func() bool {
		return api.count(switched, "sendMessage", true) == 1 && api.count(switched, "answerCallbackQuery", true) == 1
	})
	tgEventually(t, "a poll past the press", func() bool {
		calls := api.snapshot()
		return calls[len(calls)-1].method == "getUpdates" && calls[len(calls)-1].offset == "43"
	})

	// The connection check is a message in the outbox; its worker calls getMe through the proxy and stores the result.
	if check := checkConnection(t, s.owner); check["state"] != "ok" || check["botUsername"] != "kindev_test_bot" {
		t.Fatalf("check through the proxy = %v", check)
	}
	if api.count(switched, "getMe", true) != 1 {
		t.Fatal("the connection check did not go through the proxy")
	}
	for _, m := range []string{"getUpdates", "sendMessage", "answerCallbackQuery", "getMe"} {
		if n := api.count(switched, m, false); n != 0 {
			t.Errorf("%d %s calls bypassed the saved proxy", n, m)
		}
	}
	// Nothing was lost or delivered twice across the switch: one answer for the one press.
	if n := api.count(0, "answerCallbackQuery", true) + api.count(0, "answerCallbackQuery", false); n != 1 {
		t.Errorf("callbacks answered %d times, want 1", n)
	}

	// A wrong password: the check names the reason, and no call reaches the Bot API around the proxy.
	wrong := api.mark()
	s.owner.must(200, "PUT", "/api/telegram/connection", map[string]any{"updateMode": "always",
		"proxyUrl": proxySrv.URL, "proxyUsername": "kindev", "proxyPassword": "not-the-password"})
	if check := checkConnection(t, s.owner); check["state"] != "failed" || check["reason"] != "proxy_auth_failed" {
		t.Fatalf("check with a wrong proxy password = %v", check)
	}
	if n := api.count(wrong, "getMe", false) + api.count(wrong, "getMe", true); n != 0 {
		t.Fatalf("getMe reached the Bot API %d times with a wrong proxy password", n)
	}

	// An unreachable proxy is told apart from a refused login.
	u, _ := url.Parse(proxySrv.URL)
	s.owner.must(200, "PUT", "/api/telegram/connection", map[string]any{"updateMode": "on_demand",
		"proxyUrl": "http://" + closedAddr(t, u.Hostname())})
	if check := checkConnection(t, s.owner); check["state"] != "failed" || check["reason"] != "proxy_unreachable" {
		t.Fatalf("check through a closed proxy port = %v", check)
	}

	// Removing the proxy removes its credentials and returns the calls to the direct connection.
	cleared := s.owner.must(200, "PUT", "/api/telegram/connection", map[string]any{"updateMode": "on_demand", "proxyUrl": ""})
	if cleared.body["proxyUrl"] != "" || cleared.body["proxyCredentialsSet"] != false {
		t.Fatalf("cleared connection = %s", cleared.raw)
	}
	back := api.mark()
	if check := checkConnection(t, s.owner); check["state"] != "ok" {
		t.Fatalf("check without a proxy = %v", check)
	}
	if api.count(back, "getMe", false) != 1 || api.count(back, "getMe", true) != 0 {
		t.Fatal("the connection check did not return to the direct connection")
	}

	// The change is in the audit log without the credentials.
	audit := s.owner.must(200, "GET", "/api/audit?kind=telegram.connection_updated", nil)
	if !strings.Contains(audit.raw, "telegram.connection_updated") || strings.Contains(audit.raw, proxyPassword) ||
		strings.Contains(audit.raw, "not-the-password") {
		t.Fatalf("audit of the connection changes = %s", audit.raw)
	}
}

// AC: only the Owner reads or changes the connection settings and asks for a check; a change needs a step-up.
func TestTelegramConnectionIsOwnerOnlyAndGuardedEndToEnd(t *testing.T) {
	t.Parallel()
	s := startTelegramServer(t, &tgBotAPI{token: secBotToken, presser: 5151})
	_, carol := s.user(t, "carol")
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/telegram/connection", nil},
		{"PUT", "/api/telegram/connection", map[string]any{"updateMode": "always"}},
		{"GET", "/api/telegram/connection-check", nil},
		{"POST", "/api/telegram/connection-check", nil},
	} {
		if r := carol.call(c.method, c.path, c.body); r.code != http.StatusForbidden || r.body["error"] != "forbidden" {
			t.Errorf("%s %s as a member = %d %s, want 403 forbidden", c.method, c.path, r.code, r.raw)
		}
	}
	// An invalid proxy is refused before the step-up, and the answer does not repeat it.
	bad := s.owner.call("PUT", "/api/telegram/connection", map[string]any{"updateMode": "always", "proxyUrl": "ftp://user:hunter2@proxy.example:21"})
	if bad.code != http.StatusUnprocessableEntity || strings.Contains(bad.raw, "hunter2") {
		t.Fatalf("an invalid proxy = %d %s", bad.code, bad.raw)
	}
	if r := s.owner.call("PUT", "/api/telegram/connection", map[string]any{"updateMode": "always"}); r.code != http.StatusForbidden ||
		r.body["error"] != "step_up_required" || r.body["scope"] != "integration_secret:telegram" {
		t.Fatalf("a change without a grant = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if v := s.owner.must(200, "GET", "/api/telegram/connection", nil); v.body["updateMode"] != "on_demand" {
		t.Fatalf("a refused change was stored: %s", v.raw)
	}
}

// closedAddr is an address on host nobody listens on.
func closedAddr(t *testing.T, host string) string {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}
