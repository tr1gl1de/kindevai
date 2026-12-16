package httpapi

import (
	"net/http"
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
	if b := decode(t, rec); b["tier"] != "sensitive" || b["scope"] != "autonomy:p1" {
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
	if b := decode(t, rec); b["tier"] != "dangerous" {
		t.Fatalf("403 tier = %v", b["tier"])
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
