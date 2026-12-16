package httpapi

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KIN-440 step-up policy: dangerous scopes stay single use; a sensitive grant is reusable for 5 minutes by any
// sensitive scope of the same session, never by a dangerous one, and is revoked with the session or the credentials.

func (e *tgEnv) sensitive(t *testing.T, cookie, target string) int {
	t.Helper()
	return doCall(t, e.h, call{method: "GET", target: "/api/test/" + target, cookie: cookie}).Code
}

func (e *tgEnv) grantSensitive(t *testing.T, cookie string) map[string]any {
	t.Helper()
	code, body := e.stepUpPassword(t, cookie, "autonomy:p1", "correct horse battery")
	if code != http.StatusOK {
		t.Fatalf("step-up = %d %v", code, body)
	}
	return body
}

func TestStepUpSensitiveGrantReusedInsideWindow(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	if body := e.grantSensitive(t, owner); body["tier"] != "sensitive" {
		t.Fatalf("grant tier = %v, want sensitive", body["tier"])
	}
	for _, target := range []string{"sensitive/p1", "sensitive/p1", "sensitive/p2", "sensitive-task/t1"} {
		if c := e.sensitive(t, owner, target); c != http.StatusNoContent {
			t.Fatalf("%s = %d, want 204 (reuse inside the window)", target, c)
		}
	}
	e.clock.add(domain.StepUpReuseWindow - time.Second)
	if c := e.sensitive(t, owner, "sensitive/p3"); c != http.StatusNoContent {
		t.Fatalf("just before 5 min = %d, want 204", c)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants WHERE used_at IS NOT NULL"); n != 0 {
		t.Fatalf("%d sensitive grants marked used", n)
	}
	if n := auditCount(t, e, "auth.step_up_granted"); n != 1 {
		t.Fatalf("granted events = %d, want one prompt", n)
	}
}

func TestStepUpSensitiveGrantExpiresAtFiveMinutes(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, owner)
	if c := e.sensitive(t, owner, "sensitive/p1"); c != http.StatusNoContent {
		t.Fatalf("first use = %d", c)
	}
	e.clock.add(domain.StepUpReuseWindow) // the window does not slide with use
	rec := doCall(t, e.h, call{method: "GET", target: "/api/test/sensitive/p1", cookie: owner})
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	// KIN-442: the family tells the web panel which waiting prompts one sensitive grant answers.
	if b := decode(t, rec); b["tier"] != "sensitive" || b["scope"] != "autonomy:p1" || b["family"] != "autonomy" {
		t.Fatalf("403 body = %v", b)
	}
}

func TestStepUpSensitiveGrantBoundToSession(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	first, _ := login(t, e.h, "owner", "correct horse battery")
	second, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, first)
	if c := e.sensitive(t, second, "sensitive/p1"); c != http.StatusForbidden {
		t.Fatalf("other session = %d, want 403", c)
	}
}

func TestStepUpTiersDoNotCross(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, owner)
	rec := doCall(t, e.h, call{method: "GET", target: "/api/test/danger/r1", cookie: owner})
	wantError(t, rec, http.StatusForbidden, "step_up_required") // never upgrades to a dangerous scope
	if b := decode(t, rec); b["tier"] != "dangerous" || b["family"] != "terminal" {
		t.Fatalf("403 tier = %v, family = %v", b["tier"], b["family"])
	}
	// A dangerous grant opens neither a sensitive scope nor its own twice.
	other, _ := login(t, e.h, "owner", "correct horse battery")
	if code, body := e.stepUpPassword(t, other, "terminal:r1", "correct horse battery"); code != 200 || body["tier"] != "dangerous" {
		t.Fatalf("dangerous step-up = %d %v", code, body)
	}
	if c := e.sensitive(t, other, "sensitive/p1"); c != http.StatusForbidden {
		t.Fatalf("dangerous grant opened a sensitive scope: %d", c)
	}
	if r := e.danger(t, other, "r1"); r.StatusCode != http.StatusNoContent {
		t.Fatalf("dangerous grant = %d", r.StatusCode)
	}
	if r := e.danger(t, other, "r1"); r.StatusCode != http.StatusForbidden {
		t.Fatalf("dangerous grant reused = %d", r.StatusCode)
	}
}

func TestStepUpUnregisteredScopeRefused(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/step-up", cookie: owner,
		body: `{"method":"password","scope":"secrets:all","password":"correct horse battery"}`})
	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("unregistered scope = %d %s, want 4xx", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 0 {
		t.Fatalf("%d grants for an unregistered scope", n)
	}
}

func TestStepUpSensitiveGrantRevokedOnLogout(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, owner)
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/logout", cookie: owner}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 0 {
		t.Fatalf("%d grants survived logout", n)
	}
}

func TestStepUpSensitiveGrantRevokedOnPasswordChange(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, owner)
	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/password", cookie: owner,
		body: `{"currentPassword":"correct horse battery","newPassword":"another long passphrase 42"}`})
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("password change = %d %s", rec.Code, rec.Body)
	}
	if c := e.sensitive(t, owner, "sensitive/p1"); c != http.StatusForbidden {
		t.Fatalf("grant survived the password change: %d", c)
	}
}

// Logout is session-only on purpose: grants are bound to the session that earned them, so ending one session
// leaves another session's grant alone (it would be refused there anyway).
func TestStepUpLogoutRevokesOnlyThatSessionsGrants(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	first, _ := login(t, e.h, "owner", "correct horse battery")
	second, _ := login(t, e.h, "owner", "correct horse battery")
	e.grantSensitive(t, first)
	e.grantSensitive(t, second)
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/logout", cookie: first}); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", rec.Code)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants"); n != 1 {
		t.Fatalf("grants after logout = %d, want the other session's one", n)
	}
	if c := e.sensitive(t, second, "sensitive/p1"); c != http.StatusNoContent {
		t.Fatalf("other session's grant = %d, want 204 (unaffected)", c)
	}
}

func userGrants(t *testing.T, e *tgEnv, userID string) int {
	t.Helper()
	return countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants WHERE user_id = ?", userID)
}

// Linking (Mini App code, Telegram Login on the website) and unlinking Telegram change the user's step-up
// methods, so they revoke the user's grants.
func TestStepUpTelegramLinkAndUnlinkRevokeGrants(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	e.configure(t)
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	e.grantSensitive(t, alice)
	start := e.startLink(t, alice)
	if rec := e.complete(t, alice, e.confirm(t, 42, "Ann", start)); rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	if n := userGrants(t, e, "u-alice"); n != 0 {
		t.Fatalf("%d grants survived the Telegram link", n)
	}
	e.grantSensitive(t, alice)
	stepUpWith(t, e.h, alice, TelegramUnlinkScope)
	if rec := doCall(t, e.h, call{method: "DELETE", target: "/api/telegram/link", cookie: alice}); rec.Code != 204 {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	if n := userGrants(t, e, "u-alice"); n != 0 {
		t.Fatalf("%d grants survived the Telegram unlink", n)
	}
	bob, _ := login(t, e.h, "bob", "correct horse battery")
	e.grantSensitive(t, bob)
	if rec := e.linkWeb(t, bob, webAuth(t, fakeBotToken, 43, e.clock.Now()), "correct horse battery"); rec.Code != 200 {
		t.Fatalf("web link = %d %s", rec.Code, rec.Body)
	}
	if n := userGrants(t, e, "u-bob"); n != 0 {
		t.Fatalf("%d grants survived the website Telegram link", n)
	}
}

// One dangerous grant, many concurrent requests: exactly one runs, the rest get 403 step_up_required.
func TestStepUpConcurrentDangerousRequestsOneWins(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	if code, _ := e.stepUpPassword(t, owner, "terminal:r1", "correct horse battery"); code != http.StatusOK {
		t.Fatal("step-up failed")
	}
	const n = 16
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() { codes <- e.danger(t, owner, "r1").StatusCode })
	}
	wg.Wait()
	close(codes)
	ok, refused := 0, 0
	for c := range codes {
		switch c {
		case http.StatusNoContent:
			ok++
		case http.StatusForbidden:
			refused++
		default:
			t.Errorf("unexpected status %d", c)
		}
	}
	if ok != 1 || refused != n-1 {
		t.Fatalf("2xx = %d, 403 = %d; want 1 and %d", ok, refused, n-1)
	}
}

// A guarded endpoint whose scope action is not registered fails loudly (500 + error log), never as a silent
// step_up_required the user could not satisfy.
func TestRequireStepUpUnregisteredScopeFailsLoudly(t *testing.T) {
	t.Parallel()
	e := telegramStack(t)
	owner, _ := login(t, e.h, "owner", "correct horse battery")
	rec := doCall(t, e.h, call{method: "GET", target: "/api/test/unregistered", cookie: owner})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("unregistered scope = %d %s, want 500", rec.Code, rec.Body)
	}
	if !strings.Contains(e.logs.String(), "unregistered step-up scope") {
		t.Fatalf("no error logged: %s", e.logs.String())
	}
}
