package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

// webAuth builds a tgAuthResult like oauth.telegram.org does (URL-safe base64 of JSON, HMAC-SHA256 keyed with
// SHA-256 of the bot token), for token, Telegram user tgID and auth_date at; extra adds raw JSON members.
func webAuth(t *testing.T, token string, tgID int64, at time.Time, extra ...[2]string) string {
	t.Helper()
	members := append([][2]string{{"id", strconv.FormatInt(tgID, 10)}, {"first_name", `"Ann"`}, {"username", `"ann"`},
		{"auth_date", strconv.FormatInt(at.Unix(), 10)}}, extra...)
	lines := make([]string, 0, len(members))
	parts := make([]string, 0, len(members)+1)
	for _, m := range members {
		lines = append(lines, m[0]+"="+strings.Trim(m[1], `"`))
		parts = append(parts, `"`+m[0]+`":`+m[1])
	}
	sort.Strings(lines)
	key := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, key[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	parts = append(parts, `"hash":"`+hex.EncodeToString(mac.Sum(nil))+`"`)
	return base64.RawURLEncoding.EncodeToString([]byte("{" + strings.Join(parts, ",") + "}"))
}

func authBody(tgAuthResult string) string {
	b, _ := json.Marshal(map[string]string{"tgAuthResult": tgAuthResult})
	return string(b)
}

func (e *tgEnv) webLogin(t *testing.T, tgAuthResult string) *httptest.ResponseRecorder {
	t.Helper()
	return e.post(t, "/api/auth/telegram-web/login", authBody(tgAuthResult))
}

// AC: an already linked Telegram account signs in on the website with a signed Telegram Login result; the session
// is a kd_session (SameSite=Strict) opened via telegram_web, and the sign-in is audited with method=telegram_web.
func TestTelegramWebLoginSignsInLinkedAccount(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	e.link(t, "alice", 42, "Ann")
	rec := e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now()))
	if rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	if u, _ := decode(t, rec)["user"].(map[string]any); u["login"] != "alice" {
		t.Fatalf("user = %v", decode(t, rec))
	}
	c := sessionCookie(t, rec)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || tgCookie(t, rec) != nil {
		t.Fatalf("cookie = %+v", c)
	}
	if me := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: c.Value}); me.Code != 200 || decode(t, me)["login"] != "alice" {
		t.Fatalf("me = %d %s", me.Code, me.Body)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM user_sessions WHERE user_id = 'u-alice' AND via = 'telegram_web'"); n != 1 {
		t.Fatalf("telegram_web sessions = %d", n)
	}
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'auth.login_succeeded'
		AND details LIKE '%"method":"telegram_web"%' AND details LIKE '%"telegramId":"42"%'`); n != 1 {
		t.Fatalf("login audit events = %d", n)
	}
}

// AC: an account without a password (passkey/Telegram only, owner decision 2026-12-07) signs in with Telegram.
func TestTelegramWebLoginWorksWithoutPassword(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	e.link(t, "alice", 42, "Ann")
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	if rec := e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())); rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
}

// AC: signature, auth_date window, allowed fields, the configured bot and single use are all enforced.
func TestTelegramWebLoginRejectsBadResults(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	e.link(t, "alice", 42, "Ann")
	now := e.clock.Now()
	good := webAuth(t, fakeBotToken, 42, now)
	js, _ := base64.RawURLEncoding.DecodeString(good)
	forged := base64.RawURLEncoding.EncodeToString([]byte(strings.Replace(string(js), `"id":42`, `"id":43`, 1)))
	wantError(t, e.webLogin(t, forged), 401, "telegram_auth_invalid")
	wantError(t, e.webLogin(t, webAuth(t, "987654321:OTHER_token-for-unit-tests_only_00", 42, now)), 401, "telegram_auth_invalid")
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, now, [2]string{"role", `"owner"`})), 401, "telegram_auth_invalid")
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, now.Add(-domain.WebLoginMaxAge-time.Second))), 401, "telegram_auth_expired")
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, now.Add(2*time.Minute))), 401, "telegram_auth_expired")
	wantError(t, e.webLogin(t, strings.Repeat("A", 2049)), 401, "telegram_auth_invalid")
	// Single use: the same signed result works once.
	if rec := e.webLogin(t, good); rec.Code != 200 {
		t.Fatalf("first use = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.webLogin(t, good), 401, "telegram_auth_used")
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'auth.login_failed'
		AND details LIKE '%"reason":"telegram_auth_replayed"%'`); n != 1 {
		t.Fatalf("replay audit events = %d", n)
	}
}

// AC: an unlinked Telegram id gets 401 telegram_not_linked (nothing created); a disabled account 403.
func TestTelegramWebLoginOnlyForLinkedEnabledAccounts(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	users := countRows(t, e.db, "SELECT count(*) FROM users")
	unknown := webAuth(t, fakeBotToken, 77, e.clock.Now())
	wantError(t, e.webLogin(t, unknown), 401, "telegram_not_linked")
	// A refused result is burnt too: it cannot be replayed once the Telegram account gets linked.
	wantError(t, e.webLogin(t, unknown), 401, "telegram_auth_used")
	if countRows(t, e.db, "SELECT count(*) FROM users") != users || countRows(t, e.db, "SELECT count(*) FROM telegram_identities") != 0 {
		t.Fatal("an unknown Telegram user created an account or a link")
	}
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'auth.login_failed'
		AND details LIKE '%"method":"telegram_web"%' AND details LIKE '%"telegramId":"77"%'`); n != 2 {
		t.Fatalf("failed login audit events = %d", n)
	}
	e.link(t, "alice", 42, "Ann")
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	stepUpWith(t, e.h, owner, "user_disable:u-alice")
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/users/u-alice/disable", cookie: owner}); rec.Code != 204 {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())), 403, "account_disabled")
}

// AC: unlinking Telegram ends the telegram_web sessions too.
func TestUnlinkRevokesTelegramWebSessions(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	web := e.link(t, "alice", 42, "Ann")
	tw := sessionCookie(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now()))).Value
	stepUpWith(t, e.h, web, TelegramUnlinkScope)
	if rec := doCall(t, e.h, call{method: "DELETE", target: "/api/telegram/link", cookie: web}); rec.Code != 204 {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	wantError(t, doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: tw}), 401, "unauthenticated")
	if rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: web}); rec.Code != 200 {
		t.Fatalf("password session = %d", rec.Code)
	}
}

// AC: disabled without a bot token or an HTTPS public URL; GET /api/auth/methods tells the login page.
func TestTelegramWebLoginAvailability(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	methods := func() map[string]any {
		rec := doCall(t, e.h, call{method: "GET", target: "/api/auth/methods"})
		if rec.Code != 200 {
			t.Fatalf("methods = %d %s", rec.Code, rec.Body)
		}
		return decode(t, rec)
	}
	if m := methods(); m["password"] != true || m["telegram"] != nil {
		t.Fatalf("no bot: %v", m)
	}
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())), 503, "telegram_web_disabled")
	e.configure(t)
	tg, _ := methods()["telegram"].(map[string]any)
	want := "https://oauth.telegram.org/auth?bot_id=123456789&origin=https%3A%2F%2Fkd.example.com&request_access=write&return_to=https%3A%2F%2Fkd.example.com%2Flogin%2Ftelegram"
	if tg["authUrl"] != want {
		t.Fatalf("authUrl = %v", tg["authUrl"])
	}
	for _, origin := range []string{"", "http://kd.example.com"} {
		e.tg.PublicOrigin = origin
		if m := methods(); m["telegram"] != nil {
			t.Fatalf("public origin %q: %v", origin, m)
		}
		wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())), 503, "telegram_web_disabled")
	}
}

// AC: the public login endpoint is rate limited per client address.
func TestTelegramWebLoginIsRateLimited(t *testing.T) {
	t.Parallel()
	e := telegramStackWith(t, 5)
	e.configure(t)
	for range 5 {
		_ = e.webLogin(t, "x")
	}
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())), 429, "rate_limited")
	other := doCall(t, e.h, call{method: "POST", target: "/api/auth/telegram-web/login", body: authBody("x"), remote: "192.0.2.9:1"})
	wantError(t, other, 401, "telegram_auth_invalid")
}

func (e *tgEnv) linkWeb(t *testing.T, web, tgAuthResult, password string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"tgAuthResult": tgAuthResult, "password": password})
	return doCall(t, e.h, call{method: "POST", target: "/api/telegram/link/web", cookie: web, body: string(b)})
}

// AC (optional): a signed-in web user links Telegram through Telegram Login, confirmed with the password; the same
// uniqueness rules and audit apply, and the Mini App code flow is not needed.
func TestLinkTelegramFromWebsite(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 42, e.clock.Now()), "wrong password!!"), 401, "invalid_credentials")
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 42, e.clock.Now().Add(-time.Hour)), "correct horse battery"), 401, "telegram_auth_expired")
	res := webAuth(t, fakeBotToken, 42, e.clock.Now())
	rec := e.linkWeb(t, alice, res, "correct horse battery")
	if rec.Code != 200 || decode(t, rec)["telegramId"] != "42" {
		t.Fatalf("link = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'telegram.linked' AND details LIKE '%"via":"telegram_web"%'`); n != 1 {
		t.Fatalf("linked audit events = %d", n)
	}
	// The result that linked is used up; the wrong-password attempt did not burn it.
	wantError(t, e.webLogin(t, res), 401, "telegram_auth_used")
	e.clock.add(time.Second)
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 43, e.clock.Now()), "correct horse battery"), 409, "telegram_already_linked")
	bob, _ := login(t, e.h, "bob", "correct horse battery")
	e.clock.add(time.Second)
	wantError(t, e.linkWeb(t, bob, webAuth(t, fakeBotToken, 42, e.clock.Now()), "correct horse battery"), 409, "telegram_taken")
	wantError(t, e.linkWeb(t, "", webAuth(t, fakeBotToken, 44, e.clock.Now()), "x"), 401, "unauthenticated")
}

func (e *tgEnv) dropPassword(t *testing.T, userID string) {
	t.Helper()
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = ?", userID); err != nil {
		t.Fatal(err)
	}
}

// KIN-173 AC: a passwordless account links Telegram on the website with a fresh step-up grant for telegram:link
// (passkey with KIN-152; here a password grant obtained before the password was dropped). Without one the answer is
// 403 step_up_required with the scope; the grant is used once.
func TestLinkTelegramFromWebsiteWithStepUpGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	bob, _ := login(t, e.h, "bob", "correct horse battery")
	if code, b := e.stepUpPassword(t, bob, "telegram:link", "correct horse battery"); code != 200 {
		t.Fatalf("step-up = %d %v", code, b)
	}
	e.dropPassword(t, "u-bob")
	res := webAuth(t, fakeBotToken, 45, e.clock.Now())
	rec := e.linkWeb(t, bob, res, "")
	if rec.Code != 200 || decode(t, rec)["telegramId"] != "45" {
		t.Fatalf("link = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'telegram.linked'
		AND details LIKE '%"via":"telegram_web"%' AND details LIKE '%"confirmedBy":"step_up"%'`); n != 1 {
		t.Fatalf("linked audit events = %d", n)
	}
	// The grant is used up: unlinking and linking again needs a new confirmation.
	if _, err := e.db.ExecContext(t.Context(), "DELETE FROM telegram_identities WHERE user_id = 'u-bob'"); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Second)
	rec = e.linkWeb(t, bob, webAuth(t, fakeBotToken, 45, e.clock.Now()), "")
	wantError(t, rec, 403, "step_up_required")
	if decode(t, rec)["scope"] != "telegram:link" {
		t.Fatalf("scope = %v", decode(t, rec)["scope"])
	}
	stepuptest.Covers(t, "POST /api/telegram/link/web", "telegram:link")
}

// KIN-173 AC: a grant for another scope or an expired grant does not link, and a refused attempt (here: Telegram
// result expired) keeps a valid grant.
func TestLinkTelegramFromWebsiteRefusesWrongOrExpiredGrant(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	bob, _ := login(t, e.h, "bob", "correct horse battery")
	if code, b := e.stepUpPassword(t, bob, "terminal:r1", "correct horse battery"); code != 200 {
		t.Fatalf("step-up = %d %v", code, b)
	}
	if code, b := e.stepUpPassword(t, bob, "telegram:link", "correct horse battery"); code != 200 {
		t.Fatalf("step-up = %d %v", code, b)
	}
	e.dropPassword(t, "u-bob")
	wantError(t, e.linkWeb(t, bob, webAuth(t, fakeBotToken, 45, e.clock.Now().Add(-time.Hour)), ""), 401, "telegram_auth_expired")
	e.clock.add(domain.StepUpGrantTTL + time.Second)
	wantError(t, e.linkWeb(t, bob, webAuth(t, fakeBotToken, 45, e.clock.Now()), ""), 403, "step_up_required")
	if n := countRows(t, e.db, "SELECT count(*) FROM telegram_identities WHERE user_id = 'u-bob'"); n != 0 {
		t.Fatalf("identities = %d", n)
	}
	// Wrong scope: only the terminal grant is fresh.
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	if code, b := e.stepUpPassword(t, alice, "terminal:r1", "correct horse battery"); code != 200 {
		t.Fatalf("step-up = %d %v", code, b)
	}
	e.dropPassword(t, "u-alice")
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 46, e.clock.Now()), ""), 403, "step_up_required")
}

// KIN-173: with a password the confirmation stays the password; a grant does not replace it (a stolen session that
// can pass step-up still needs the password) and is not used up by the refused attempt.
func TestLinkTelegramFromWebsitePasswordPathUnchanged(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	if code, b := e.stepUpPassword(t, alice, "telegram:link", "correct horse battery"); code != 200 {
		t.Fatalf("step-up = %d %v", code, b)
	}
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 42, e.clock.Now()), ""), 401, "invalid_credentials")
	wantError(t, e.linkWeb(t, alice, webAuth(t, fakeBotToken, 42, e.clock.Now()), "wrong password!!"), 401, "invalid_credentials")
	bob, _ := login(t, e.h, "bob", "correct horse battery")
	rec := e.linkWeb(t, bob, webAuth(t, fakeBotToken, 43, e.clock.Now()), "correct horse battery")
	if rec.Code != 200 {
		t.Fatalf("link = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, `SELECT count(*) FROM audit_events WHERE kind = 'telegram.linked' AND details LIKE '%"confirmedBy":"password"%'`); n != 1 {
		t.Fatalf("linked audit events = %d", n)
	}
	// The refused attempts kept alice's grant: once the account is passwordless it links with it.
	e.dropPassword(t, "u-alice")
	if rec := e.linkWeb(t, alice, webAuth(t, fakeBotToken, 42, e.clock.Now()), ""); rec.Code != 200 {
		t.Fatalf("link with kept grant = %d %s", rec.Code, rec.Body)
	}
}

// KIN-196: Telegram Login on the website racing the removal of the link opens no session either.
func TestTelegramWebLoginRacingUnlinkOpensNoSession(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	e.link(t, "alice", 42, "Ann")
	e.tg.Tx = &unlinkFirstTx{Transactor: db.Transactor{DB: e.db}, userID: "u-alice"}
	wantError(t, e.webLogin(t, webAuth(t, fakeBotToken, 42, e.clock.Now())), 401, "telegram_not_linked")
	if n := countRows(t, e.db, "SELECT count(*) FROM user_sessions WHERE user_id = 'u-alice' AND via = 'telegram_web'"); n != 0 {
		t.Fatalf("%d website Telegram sessions opened after the link was removed", n)
	}
}
