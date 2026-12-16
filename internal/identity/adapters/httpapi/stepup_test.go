package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// memNotifier records the Telegram confirmations the service enqueued.
type memNotifier struct {
	mu    sync.Mutex
	asked []asked
}

type asked struct {
	key            string
	chat           int64
	prompt         domain.StepUpPrompt
	confirm, denyD string
}

func (m *memNotifier) AskConfirmation(_ context.Context, key string, chat int64, p domain.StepUpPrompt, confirm, deny string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.asked = append(m.asked, asked{key, chat, p, confirm, deny})
	return nil
}

func (m *memNotifier) last(t *testing.T) asked {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.asked) == 0 {
		t.Fatal("no Telegram confirmation was enqueued")
	}
	return m.asked[len(m.asked)-1]
}

func (e *tgEnv) danger(t *testing.T, cookie, runner string) *http.Response {
	t.Helper()
	return doCall(t, e.h, call{method: "GET", target: "/api/test/danger/" + runner, cookie: cookie}).Result()
}

func (e *tgEnv) stepUpPassword(t *testing.T, cookie, scope, pw string) (int, map[string]any) {
	t.Helper()
	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: cookie,
		body: `{"method":"password","scope":"` + scope + `","password":"` + pw + `"}`})
	return rec.Code, decode(t, rec)
}

func auditCount(t *testing.T, e *tgEnv, kind string) int {
	t.Helper()
	return countRows(t, e.db, "SELECT COUNT(*) FROM audit_events WHERE kind = ?", kind)
}

func TestStepUpRequiredWithoutGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	rec := doCall(t, e.h, call{method: "GET", target: "/api/test/danger/r1", cookie: owner})
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	body := decode(t, rec)
	if body["scope"] != "terminal:r1" {
		t.Fatalf("scope = %v", body["scope"])
	}
	if m, _ := body["methods"].([]any); len(m) != 1 || m[0] != "password" {
		t.Fatalf("methods = %v, want [password] (Telegram not linked)", body["methods"])
	}
}

func TestStepUpPasswordGrantIsSingleUseAndScoped(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	code, body := e.stepUpPassword(t, owner, "terminal:r1", "correct horse battery")
	if code != http.StatusOK || body["status"] != "granted" || body["method"] != "password" {
		t.Fatalf("step-up = %d %v", code, body)
	}
	if r := e.danger(t, owner, "r2"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong scope = %d, want 403", r.StatusCode)
	}
	if r := e.danger(t, owner, "r1"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("granted action = %d, want 204", r.StatusCode)
	}
	if r := e.danger(t, owner, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("replayed grant = %d, want 403", r.StatusCode)
	}
	if n := auditCount(t, e, "auth.step_up_granted"); n != 1 {
		t.Fatalf("granted events = %d", n)
	}
}

func TestStepUpGrantBoundToSession(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	first, _ := login(t, e.h, "owner", "correct horse battery")
	second, _ := login(t, e.h, "owner", "correct horse battery")
	if code, _ := e.stepUpPassword(t, first, "terminal:r1", "correct horse battery"); code != 200 {
		t.Fatal("step-up failed")
	}
	if r := e.danger(t, second, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("other session used the grant: %d", r.StatusCode)
	}
}

func TestStepUpGrantExpires(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	if code, _ := e.stepUpPassword(t, owner, "terminal:r1", "correct horse battery"); code != 200 {
		t.Fatal("step-up failed")
	}
	e.clock.add(domain.StepUpGrantTTL)
	if r := e.danger(t, owner, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("expired grant = %d, want 403", r.StatusCode)
	}
}

func TestStepUpLogoutKillsGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	if code, _ := e.stepUpPassword(t, owner, "terminal:r1", "correct horse battery"); code != 200 {
		t.Fatal("step-up failed")
	}
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/logout", cookie: owner}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 0 {
		t.Fatalf("%d grants survived logout", n)
	}
}

func TestStepUpWrongPasswordIsDeniedAndAudited(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	code, body := e.stepUpPassword(t, owner, "terminal:r1", "wrong")
	if code != http.StatusForbidden || body["error"] != "invalid_password" {
		t.Fatalf("wrong password = %d %v", code, body)
	}
	if n := auditCount(t, e, "auth.step_up_denied"); n != 1 {
		t.Fatalf("denied events = %d", n)
	}
	if r := e.danger(t, owner, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("wrong password granted the action")
	}
}

func TestStepUpPasswordSharesLoginLockout(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	// Small limiters: 2 failures per account per minute, as the sign-in form would apply.
	e.authn.LoginLimiter = ratelimit.New(ratelimit.Config{Burst: 2, Every: time.Minute, MaxKeys: 10}, time.Now)
	h := &StepUpHandler{Service: e.stepUp, IPLimiter: e.authn.IPLimiter, LoginLimiter: e.authn.LoginLimiter,
		TelegramLimiter: e.authn.IPLimiter}
	mux := http.NewServeMux()
	h.Register(mux)
	e.authn.Register(mux)
	srv := e.authn.Middleware(mux)
	try := func(pw string) int {
		return doCall(t, srv, call{method: "POST", target: "/api/auth/step-up", cookie: owner,
			body: `{"method":"password","scope":"terminal:r1","password":"` + pw + `"}`}).Code
	}
	for range 2 {
		if c := try("wrong"); c != http.StatusForbidden {
			t.Fatalf("failure = %d, want 403", c)
		}
	}
	if c := try("correct horse battery"); c != http.StatusTooManyRequests {
		t.Fatalf("after lockout = %d, want 429", c)
	}
	// The sign-in form is locked for the same account as well.
	rec := doCall(t, srv, call{method: "POST", target: "/api/auth/login", body: `{"login":"owner","password":"correct horse battery"}`})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("login after step-up failures = %d, want 429", rec.Code)
	}
}

func TestStepUpRejectsBadInput(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: owner,
		body: `{"method":"password","scope":"bad scope","password":"x"}`}), http.StatusBadRequest, "invalid_scope")
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: owner,
		body: `{"method":"initdata","scope":"terminal:r1"}`}), http.StatusBadRequest, "invalid_method")
	// Telegram is not linked for the owner.
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: owner,
		body: `{"method":"telegram","scope":"terminal:r1"}`}), http.StatusConflict, "method_unavailable")
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up",
		body: `{"method":"password","scope":"terminal:r1","password":"x"}`}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d", rec.Code)
	}
}

// startTelegram links the owner's Telegram (id 501), opens a Telegram step-up from the web session and returns it
// with the challenge id.
func (e *tgEnv) startTelegram(t *testing.T) (string, string) {
	t.Helper()
	e.configure(t)
	web := e.link(t, "owner", 501, "Owner")
	rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/step-up", cookie: web})
	if m, _ := decode(t, rec)["methods"].([]any); !slices.Equal(m, []any{"password", "telegram"}) {
		t.Fatalf("methods = %v", m)
	}
	rec = doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: web,
		body: `{"method":"telegram","scope":"terminal:r1","lang":"ru"}`})
	body := decode(t, rec)
	if rec.Code != http.StatusAccepted || body["status"] != "pending" {
		t.Fatalf("telegram step-up = %d %v", rec.Code, body)
	}
	id, _ := body["id"].(string)
	a := e.asked.last(t)
	if a.chat != 501 || a.confirm != domain.StepUpCallbackData(id, true) || !strings.Contains(a.prompt.Text, "терминал") ||
		!strings.Contains(a.prompt.Text, "owner") {
		t.Fatalf("Telegram confirmation = %+v", a)
	}
	return web, id
}

func (e *tgEnv) challengeStatus(t *testing.T, cookie, id string) string {
	t.Helper()
	rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/step-up/" + id, cookie: cookie})
	if rec.Code != 200 {
		return rec.Result().Status
	}
	s, _ := decode(t, rec)["status"].(string)
	return s
}

func TestStepUpTelegramConfirm(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	web, id := e.startTelegram(t)
	if s := e.challengeStatus(t, web, id); s != "pending" {
		t.Fatalf("status = %s", s)
	}
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("pending challenge allowed the action")
	}
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	if s := e.challengeStatus(t, web, id); s != "granted" {
		t.Fatalf("status = %s, want granted", s)
	}
	// A replayed callback does not mint a second grant.
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("confirmed action = %d", r.StatusCode)
	}
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("replayed callback granted twice")
	}
}

func TestStepUpTelegramOtherUsersCallbackIgnored(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	web, id := e.startTelegram(t)
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 999, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	if s := e.challengeStatus(t, web, id); s != "pending" {
		t.Fatalf("status after a foreign callback = %s, want pending", s)
	}
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("foreign callback granted the action")
	}
	if n := auditCount(t, e, "auth.step_up_denied"); n != 1 {
		t.Fatalf("denied events = %d", n)
	}
}

func TestStepUpTelegramDenyAndExpiry(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	web, id := e.startTelegram(t)
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, false)); err != nil {
		t.Fatal(err)
	}
	if s := e.challengeStatus(t, web, id); s != "denied" {
		t.Fatalf("status = %s, want denied", s)
	}
	// A late confirm after the deny changes nothing.
	_ = e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, true))
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("denied challenge allowed the action")
	}

	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: web,
		body: `{"method":"telegram","scope":"terminal:r1"}`})
	id2, _ := decode(t, rec)["id"].(string)
	e.clock.add(domain.StepUpChallengeTTL)
	if s := e.challengeStatus(t, web, id2); s != "expired" {
		t.Fatalf("status = %s, want expired", s)
	}
	_ = e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id2, true))
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("expired challenge allowed the action")
	}
}

func TestStepUpChallengeHiddenFromOtherSessions(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	_, id := e.startTelegram(t)
	other, _ := login(t, e.h, "owner", "correct horse battery")
	if s := e.challengeStatus(t, other, id); s != "404 Not Found" {
		t.Fatalf("other session sees the challenge: %s", s)
	}
}

func TestMiniAppSessionIsNotAStepUp(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	e.link(t, "owner", 501, "Owner")
	rec := e.miniAppLogin(t, 501, "Owner")
	c := tgCookie(t, rec)
	if c == nil {
		t.Fatalf("Mini App login = %d %s", rec.Code, rec.Body)
	}
	r := doCall(t, e.h, call{method: "GET", target: "/api/test/danger/r1",
		headers: map[string]string{"Cookie": TelegramSessionCookie + "=" + c.Value}})
	wantError(t, r, http.StatusForbidden, "step_up_required")
	if m, _ := decode(t, r)["methods"].([]any); !slices.Contains(m, any("telegram")) {
		t.Fatalf("Mini App session methods = %v, want telegram offered", m)
	}
}

// Owner decision 2026-12-07: accounts may be password-less. They confirm with Telegram; without any method the
// action fails closed with an explanation, and password re-entry is refused instead of comparing with nothing.
func TestStepUpPasswordlessAccount(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t) // the bot is set up while the owner still has a password
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE login = 'owner'"); err != nil {
		t.Fatal(err)
	}
	// Signing in with a password fails like a wrong password, not with an internal error.
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/login", body: `{"login":"owner","password":""}`}),
		http.StatusUnauthorized, "invalid_credentials")
	token, sess, err := domain.NewSession(strings.NewReader(strings.Repeat("k", 48)), "u-owner", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.authn.Service.Sessions.Create(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	rec := doCall(t, e.h, call{method: "GET", target: "/api/test/danger/r1", cookie: token})
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	body := decode(t, rec)
	if m, _ := body["methods"].([]any); len(m) != 0 || !strings.Contains(body["message"].(string), "no step-up method") {
		t.Fatalf("no-method answer = %v", body)
	}
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: token,
		body: `{"method":"password","scope":"terminal:r1","password":""}`}), http.StatusConflict, "method_unavailable")

	// With Telegram linked, Telegram is the one method offered.
	if err := sqliteTelegram(e).CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u-owner", TelegramID: 777, LinkedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	rec = doCall(t, e.h, call{method: "GET", target: "/api/auth/step-up", cookie: token})
	if m, _ := decode(t, rec)["methods"].([]any); !slices.Equal(m, []any{"telegram"}) {
		t.Fatalf("methods = %v, want [telegram]", m)
	}
	rec = doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: token, body: `{"method":"telegram","scope":"terminal:r1"}`})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("telegram step-up = %d %s", rec.Code, rec.Body)
	}
}

func sqliteTelegram(e *tgEnv) *sqlite.TelegramRepository { return sqlite.NewTelegramRepository(e.db) }

func TestStepUpTelegramCallbackAfterLogoutIsNoop(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	web, id := e.startTelegram(t)
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/logout", cookie: web}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 0 {
		t.Fatalf("callback after logout created %d grants", n)
	}
}

func TestStepUpTelegramCallbackAfterUnlinkIsRefused(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	web, id := e.startTelegram(t)
	stepUpWith(t, e.h, web, TelegramUnlinkScope)
	if rec := doCall(t, e.h, call{method: "DELETE", target: "/api/telegram/link", cookie: web}); rec.Code >= 300 {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	// KIN-440: unlinking revokes the user's step-up challenges, so the late press finds nothing to decide.
	if rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/step-up/" + id, cookie: web}); rec.Code != http.StatusNotFound {
		t.Fatalf("challenge after unlink = %d, want 404 (revoked)", rec.Code)
	}
	if r := e.danger(t, web, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatal("callback after unlink granted the action")
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 0 {
		t.Fatalf("%d grants after a callback on a revoked challenge", n)
	}
}

func TestStepUpForeignPressOnClosedChallengeNotAudited(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	_, id := e.startTelegram(t)
	e.clock.add(domain.StepUpChallengeTTL)
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 999, domain.StepUpCallbackData(id, true)); err != nil {
		t.Fatal(err)
	}
	if n := auditCount(t, e, "auth.step_up_denied"); n != 0 {
		t.Fatalf("late foreign press audited %d times", n)
	}
}

// passwordlessSession makes owner passwordless and signs them in with a fresh web session (as passkey/Telegram would).
func (e *tgEnv) passwordlessSession(t *testing.T, seed string) string {
	t.Helper()
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE login = 'owner'"); err != nil {
		t.Fatal(err)
	}
	token, sess, err := domain.NewSession(strings.NewReader(strings.Repeat(seed, 48)), "u-owner", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.authn.Service.Sessions.Create(t.Context(), sess); err != nil {
		t.Fatal(err)
	}
	return token
}

// KIN-170 regression: a passwordless account setting its first password got a 500 (verifying against an empty
// hash). Now it needs a fresh step-up for scope account:password instead of the current password.
func TestFirstPasswordForPasswordlessAccount(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	token := e.passwordlessSession(t, "f")
	other := e.passwordlessSession(t, "g")
	if err := sqliteTelegram(e).CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u-owner", TelegramID: 501, LinkedAt: e.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if v := decode(t, doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: token})); v["hasPassword"] != false {
		t.Fatalf("me = %v, want hasPassword false", v)
	}
	set := func(body string) *httptest.ResponseRecorder {
		return doCall(t, e.h, call{method: "POST", target: "/api/auth/password", cookie: token, body: body})
	}
	rec := set(`{"currentPassword":"","newPassword":"brand new password 1"}`)
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	if b := decode(t, rec); b["scope"] != "account:password" || !slices.Equal(b["methods"].([]any), []any{"telegram"}) {
		t.Fatalf("step-up answer = %v", b)
	}
	// Confirm in Telegram, then a weak password is refused without using up the grant.
	rec = doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: token, body: `{"method":"telegram","scope":"account:password"}`})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("telegram step-up = %d %s", rec.Code, rec.Body)
	}
	if err := e.stepUp.HandleTelegramCallback(t.Context(), 501, domain.StepUpCallbackData(decode(t, rec)["id"].(string), true)); err != nil {
		t.Fatal(err)
	}
	wantError(t, set(`{"newPassword":"short"}`), http.StatusUnprocessableEntity, "validation")
	if rec := set(`{"newPassword":"brand new password 1"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("first password = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM audit_events WHERE kind = 'user.password_changed' AND details LIKE '%step_up%'"); n != 1 {
		t.Fatalf("audited first-password changes = %d", n)
	}
	if rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: other}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("other session survived = %d", rec.Code)
	}
	if v := decode(t, doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: token})); v["hasPassword"] != true {
		t.Fatalf("me = %v, want hasPassword true", v)
	}
	// From now on the current password is required (a step-up no longer replaces it) and errors stay 4xx.
	wantError(t, set(`{"newPassword":"another password 2"}`), http.StatusUnauthorized, "invalid_credentials")
	if rec := set(`{"currentPassword":"brand new password 1","newPassword":"another password 2"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	login(t, e.h, "owner", "another password 2")
}

// Attempts without a grant count on the password-change limiter (each one costs an Argon2id hash).
func TestFirstPasswordWithoutGrantIsRateLimited(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.accounts.Limiter = ratelimit.New(ratelimit.Config{Burst: 3, Every: time.Minute, MaxKeys: 10}, time.Now)
	token := e.passwordlessSession(t, "h")
	for range 4 {
		rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/password", cookie: token, body: `{"newPassword":"brand new password 1"}`})
		if rec.Code == http.StatusTooManyRequests {
			return
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("attempt = %d %s", rec.Code, rec.Body)
		}
	}
	t.Fatal("attempts without a step-up grant were never rate limited")
}
