package httpapi

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// memProxyVault stands in for the integrations vault slot telegram.proxy_credentials.
type memProxyVault struct {
	mu    sync.Mutex
	creds *domain.ProxyCredentials
}

func (v *memProxyVault) ProxyCredentials(context.Context) (domain.ProxyCredentials, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.creds == nil {
		return domain.ProxyCredentials{}, domain.ErrNotFound
	}
	return *v.creds, nil
}

func (v *memProxyVault) SetProxyCredentials(_ context.Context, c domain.ProxyCredentials, _ string) error {
	v.mu.Lock()
	v.creds = &c
	v.mu.Unlock()
	return nil
}

func (v *memProxyVault) ClearProxyCredentials(context.Context) error {
	v.mu.Lock()
	v.creds = nil
	v.mu.Unlock()
	return nil
}

func (v *memProxyVault) stored() *domain.ProxyCredentials {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.creds
}

// registerConnection mounts the connection routes on the Telegram test stack, with the real SQLite repository and
// the real outbox (which nothing runs: a queued check stays queued).
func (e *tgEnv) registerConnection(mux *http.ServeMux, tx db.Transactor, audit *auditapp.Service, logger *slog.Logger) {
	e.proxyVault = &memProxyVault{}
	e.outbox = messaging.NewOutbox(e.db, messaging.Config{Now: e.clock.Now})
	e.conn = &app.TelegramConnectionService{Repo: sqlite.NewTelegramRepository(e.db), Vault: e.proxyVault, Outbox: e.outbox,
		Tx: tx, Audit: audit, Now: e.clock.Now, NewID: rand.Text, OnChanged: func() { e.changed.Add(1) }, Logger: logger}
	e.connHTTP = &TelegramConnectionHandler{Service: e.conn, Logger: logger}
	e.connHTTP.Register(mux)
}

const (
	testProxyLogin    = "proxy-login-7"
	testProxyPassword = "hunter2-proxy-password"
	connectionBody    = `{"updateMode":"always","proxyUrl":"socks5://proxy.example.com:1080","proxyUsername":"` +
		testProxyLogin + `","proxyPassword":"` + testProxyPassword + `"}`
)

// noProxySecrets fails if the proxy login or password is in s.
func noProxySecrets(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, testProxyPassword) || strings.Contains(s, testProxyLogin) {
		t.Fatalf("%s carries the proxy credentials: %s", what, s)
	}
}

func (e *tgEnv) putConnection(t *testing.T, cookie, body string, stepUp bool) *httptest.ResponseRecorder {
	t.Helper()
	if stepUp {
		stepUpWith(t, e.h, cookie, TelegramBotScope)
	}
	return doCall(t, e.h, call{method: "PUT", target: "/api/telegram/connection", cookie: cookie, body: body})
}

// AC: the Owner sees and changes the update mode and the proxy; a member gets 403 everywhere.
func TestTelegramConnectionIsOwnerOnly(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	for _, c := range []call{
		{method: "GET", target: "/api/telegram/connection"},
		{method: "PUT", target: "/api/telegram/connection", body: connectionBody},
		{method: "GET", target: "/api/telegram/connection-check"},
		{method: "POST", target: "/api/telegram/connection-check"},
	} {
		wantError(t, doCall(t, e.h, c), http.StatusUnauthorized, "unauthenticated")
		c.cookie = alice
		wantError(t, doCall(t, e.h, c), http.StatusForbidden, "forbidden")
	}
	if e.proxyVault.stored() != nil || e.changed.Load() != 0 ||
		countRows(t, e.db, "SELECT count(*) FROM telegram_connection")+countRows(t, e.db, "SELECT count(*) FROM outbox_events") != 0 {
		t.Fatal("a member changed something")
	}
	rec := doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection", cookie: owner})
	got := decode(t, rec)
	if rec.Code != 200 || got["updateMode"] != "on_demand" || got["proxyUrl"] != "" || got["proxyCredentialsSet"] != false || got["updatedAt"] != nil {
		t.Fatalf("defaults = %d %s", rec.Code, rec.Body)
	}
}

// AC: a change needs a fresh step-up (the scope of the bot token); the credentials are stored in the vault only and
// never come back; the audit entry and the logs have no secrets.
func TestTelegramConnectionSaveNeedsStepUpAndHidesCredentials(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")

	rec := e.putConnection(t, owner, connectionBody, false)
	if b := decode(t, rec); rec.Code != http.StatusForbidden || b["error"] != "step_up_required" || b["scope"] != TelegramBotScope {
		t.Fatalf("without a step-up = %d %s", rec.Code, rec.Body)
	}
	if e.proxyVault.stored() != nil || countRows(t, e.db, "SELECT count(*) FROM telegram_connection") != 0 {
		t.Fatal("stored without a step-up")
	}

	rec = e.putConnection(t, owner, connectionBody, true)
	got := decode(t, rec)
	if rec.Code != 200 || got["updateMode"] != "always" || got["proxyUrl"] != "socks5://proxy.example.com:1080" ||
		got["proxyCredentialsSet"] != true || got["updatedAt"] == nil {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	noProxySecrets(t, "the save response", rec.Body.String())
	if c := e.proxyVault.stored(); c == nil || c.Username != testProxyLogin || c.Password != testProxyPassword {
		t.Fatal("the credentials are not in the vault")
	}
	if e.changed.Load() != 1 {
		t.Fatalf("OnChanged called %d times", e.changed.Load())
	}
	// The grant is single use.
	wantError(t, e.putConnection(t, owner, connectionBody, false), http.StatusForbidden, "step_up_required")

	rec = doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection", cookie: owner})
	if rec.Code != 200 || decode(t, rec)["proxyCredentialsSet"] != true {
		t.Fatalf("get = %d %s", rec.Code, rec.Body)
	}
	noProxySecrets(t, "the settings", rec.Body.String())

	// Nothing secret in the database, the audit log or the process log.
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'telegram.connection_updated'
		AND subject = 'integration:telegram' AND details LIKE '%"proxy":"socks5://proxy.example.com:1080"%'
		AND details LIKE '%"proxyAuth":"set"%' AND details LIKE '%"updateMode":"always"%'`); n != 1 {
		t.Fatalf("audit entries = %d", n)
	}
	for _, q := range []string{
		"SELECT count(*) FROM audit_events WHERE details LIKE '%' || ? || '%' OR details LIKE '%' || ? || '%'",
		`SELECT count(*) FROM telegram_connection WHERE proxy_host LIKE '%' || ? || '%' OR proxy_host LIKE '%' || ? || '%'`,
	} {
		if n := countRows(t, e.db, q, testProxyPassword, testProxyLogin); n != 0 {
			t.Fatalf("credentials in the database: %s", q)
		}
	}
	noProxySecrets(t, "the log", e.logs.String())

	// Empty credentials keep the stored ones; clearing the proxy removes them.
	rec = e.putConnection(t, owner, `{"updateMode":"on_demand","proxyUrl":"http://proxy.example.com:3128"}`, true)
	if got := decode(t, rec); rec.Code != 200 || got["proxyCredentialsSet"] != true || got["updateMode"] != "on_demand" || e.proxyVault.stored() == nil {
		t.Fatalf("keep = %d %s", rec.Code, rec.Body)
	}
	rec = e.putConnection(t, owner, `{"updateMode":"on_demand","proxyUrl":""}`, true)
	if got := decode(t, rec); rec.Code != 200 || got["proxyCredentialsSet"] != false || got["proxyUrl"] != "" || e.proxyVault.stored() != nil {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body)
	}

	e.connHTTP.StepUp = nil // fail closed
	wantError(t, e.putConnection(t, owner, connectionBody, false), http.StatusForbidden, "step_up_required")
}

// A refused request (invalid setting, malformed body) is answered before the step-up and keeps the grant; the error
// names the field and a code, never the input.
func TestTelegramConnectionRefusalsKeepTheGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	stepUpWith(t, e.h, owner, TelegramBotScope)
	for body, want := range map[string][2]string{
		`{"updateMode":"webhook"}`: {"updateMode", "update_mode"},
		`{"updateMode":"always","proxyUrl":"ftp://proxy.example.com:21"}`:                                              {"proxyUrl", "proxy_scheme"},
		`{"updateMode":"always","proxyUrl":"http://proxy.example.com"}`:                                                {"proxyUrl", "proxy_port"},
		`{"updateMode":"always","proxyUrl":"http://proxy.example.com:3128/x?y=1"}`:                                     {"proxyUrl", "proxy_url_path"},
		`{"updateMode":"always","proxyUrl":"http://` + testProxyLogin + `:` + testProxyPassword + `@proxy.example:1"}`: {"proxyUrl", "proxy_url_credentials"},
		`{"updateMode":"always","proxyUsername":"` + testProxyLogin + `"}`:                                             {"proxyUrl", "proxy_url_required"},
	} {
		rec := e.putConnection(t, owner, body, false)
		got := decode(t, rec)
		if rec.Code != http.StatusUnprocessableEntity || got["error"] != "validation" || got["field"] != want[0] || got["message"] != want[1] {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
		noProxySecrets(t, "a validation error", rec.Body.String())
	}
	if rec := e.putConnection(t, owner, `{not json`, false); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed = %d %s", rec.Code, rec.Body)
	}
	if rec := e.putConnection(t, owner, connectionBody, false); rec.Code != http.StatusOK {
		t.Fatalf("valid settings with the kept grant = %d %s", rec.Code, rec.Body)
	}
	noProxySecrets(t, "the log", e.logs.String())
}

// AC: POST connection-check only puts a message into the outbox — the handler makes no call to Telegram — and GET
// returns the stored result.
func TestConnectionCheckIsQueuedAndReadBack(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	if rec := e.putConnection(t, owner, connectionBody, true); rec.Code != 200 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	rec := doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection-check", cookie: owner})
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"check":null}` {
		t.Fatalf("no check yet = %d %s", rec.Code, rec.Body)
	}

	rec = doCall(t, e.h, call{method: "POST", target: "/api/telegram/connection-check", cookie: owner})
	check, _ := decode(t, rec)["check"].(map[string]any)
	if rec.Code != http.StatusAccepted || check["state"] != "pending" || check["id"] == "" || check["finishedAt"] != nil {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	id, _ := check["id"].(string)
	// The only effect is one pending message that names the check: no secrets, nothing delivered.
	if n := countRows(t, e.db, `SELECT count(*) FROM outbox_events WHERE adapter = 'telegram_check' AND topic = 'telegram_check.get_me'
		AND status = 'pending' AND attempts = 0 AND idempotency_key = ? AND CAST(payload AS TEXT) = ?`, "connection-check/"+id, `{"checkId":"`+id+`"}`); n != 1 {
		t.Fatalf("queued messages = %d", n)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM outbox_events WHERE CAST(payload AS TEXT) LIKE '%' || ? || '%' OR CAST(payload AS TEXT) LIKE '%proxy.example.com%'", testProxyPassword); n != 0 {
		t.Fatal("the message carries the proxy")
	}
	// Pressing again while it runs returns the same check and queues nothing.
	rec = doCall(t, e.h, call{method: "POST", target: "/api/telegram/connection-check", cookie: owner})
	if again, _ := decode(t, rec)["check"].(map[string]any); rec.Code != http.StatusAccepted || again["id"] != id {
		t.Fatalf("second request = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM outbox_events"); n != 1 {
		t.Fatalf("messages after the second request = %d", n)
	}

	// The worker reports; GET returns what it stored.
	if err := e.conn.CompleteCheck(t.Context(), id, app.CheckOutcome{Reason: domain.CheckReasonProxyAuthFailed}); err != nil {
		t.Fatal(err)
	}
	rec = doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection-check", cookie: owner})
	check, _ = decode(t, rec)["check"].(map[string]any)
	if rec.Code != 200 || check["id"] != id || check["state"] != "failed" || check["reason"] != "proxy_auth_failed" || check["finishedAt"] == nil {
		t.Fatalf("failed check = %d %s", rec.Code, rec.Body)
	}

	rec = doCall(t, e.h, call{method: "POST", target: "/api/telegram/connection-check", cookie: owner})
	check, _ = decode(t, rec)["check"].(map[string]any)
	next, _ := check["id"].(string)
	if rec.Code != http.StatusAccepted || next == id || next == "" {
		t.Fatalf("next request = %d %s", rec.Code, rec.Body)
	}
	if err := e.conn.CompleteCheck(t.Context(), next, app.CheckOutcome{BotUsername: "kindev_bot"}); err != nil {
		t.Fatal(err)
	}
	rec = doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection-check", cookie: owner})
	check, _ = decode(t, rec)["check"].(map[string]any)
	if check["state"] != "ok" || check["botUsername"] != "kindev_bot" || check["reason"] != nil {
		t.Fatalf("ok check = %d %s", rec.Code, rec.Body)
	}

	// A check that nobody finishes is shown as failed after the timeout.
	rec = doCall(t, e.h, call{method: "POST", target: "/api/telegram/connection-check", cookie: owner})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("third request = %d %s", rec.Code, rec.Body)
	}
	e.clock.add(domain.ConnectionCheckTimeout)
	rec = doCall(t, e.h, call{method: "GET", target: "/api/telegram/connection-check", cookie: owner})
	if check, _ = decode(t, rec)["check"].(map[string]any); check["state"] != "failed" || check["reason"] != "expired" {
		t.Fatalf("expired check = %d %s", rec.Code, rec.Body)
	}
}

func TestConnectionCheckLimitsAndUnavailability(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	e.connHTTP.CheckLimiter = ratelimit.New(ratelimit.Config{Burst: 2, Every: time.Hour, MaxKeys: 10}, time.Now)
	post := func(cookie string) *httptest.ResponseRecorder {
		return doCall(t, e.h, call{method: "POST", target: "/api/telegram/connection-check", cookie: cookie})
	}
	// A member's requests are refused before the limiter: they do not use up the Owner's budget.
	for range 5 {
		wantError(t, post(alice), http.StatusForbidden, "forbidden")
	}
	for range 2 {
		if rec := post(owner); rec.Code != http.StatusAccepted {
			t.Fatalf("request = %d %s", rec.Code, rec.Body)
		}
	}
	wantError(t, post(owner), http.StatusTooManyRequests, "rate_limited")

	e.connHTTP.CheckLimiter = nil
	e.conn.Outbox = nil // a process without the worker
	wantError(t, post(owner), http.StatusServiceUnavailable, "connection_check_unavailable")
}
