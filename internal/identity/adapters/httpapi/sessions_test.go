package httpapi

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

const (
	uaFirefoxLinux = "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0"
	uaChromeWin    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// signInFrom logs in as l from a browser with user agent ua at address remote and returns the session cookie value.
func (e *pkEnv) signInFrom(t *testing.T, l, ua, remote string) string {
	t.Helper()
	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/login", body: `{"login":"` + l + `","password":"` + pkPass + `"}`,
		remote: remote, headers: map[string]string{"User-Agent": ua}})
	if rec.Code != 200 {
		t.Fatalf("login = %d %s", rec.Code, rec.Body)
	}
	return sessionCookie(t, rec).Value
}

func (e *pkEnv) sessions(t *testing.T, cookie string) (SessionList, string) {
	t.Helper()
	rec := e.call(t, "GET", "/api/auth/sessions", cookie, nil)
	if rec.Code != 200 {
		t.Fatalf("sessions = %d %s", rec.Code, rec.Body)
	}
	var l SessionList
	if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
		t.Fatal(err)
	}
	return l, rec.Body.String()
}

func (e *pkEnv) stillSignedIn(t *testing.T, cookie string) bool {
	t.Helper()
	return e.call(t, "GET", "/api/auth/me", cookie, nil).Code == 200
}

// KIN-176: the list shows the caller's own live sessions with sign-in method, browser, OS, network (not the full
// address), times and the current-session mark — and never a token or token hash.
func TestSessionsListShowsOwnSessionsWithoutSecrets(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	laptop := e.signInFrom(t, "alice", uaFirefoxLinux, "203.0.113.77:5000")
	e.clock.add(2 * time.Minute)
	desktop := e.signInFrom(t, "alice", uaChromeWin, "[2001:db8:abcd:12::1]:443")
	e.signInFrom(t, "bob", uaChromeWin, "198.51.100.1:1")

	l, body := e.sessions(t, laptop)
	if len(l.Sessions) != 2 {
		t.Fatalf("sessions = %+v", l)
	}
	cur, other := l.Sessions[0], l.Sessions[1]
	if !cur.Current {
		cur, other = other, cur
	}
	if !cur.Current || other.Current || cur.Via != "password" || cur.Browser != "Firefox" || cur.OS != "Linux" ||
		cur.Network != "203.0.113.0/24" || other.Browser != "Chrome" || other.OS != "Windows" || other.Network != "2001:db8:abcd::/48" {
		t.Fatalf("sessions = %+v", l.Sessions)
	}
	if cur.ID == "" || cur.CreatedAt.IsZero() || cur.LastSeenAt.IsZero() {
		t.Fatalf("current = %+v", cur)
	}
	for _, tok := range []string{laptop, desktop} {
		h := domain.HashSessionToken(tok)
		for _, secret := range []string{tok, hex.EncodeToString(h), base64.StdEncoding.EncodeToString(h), base64.RawURLEncoding.EncodeToString(h)} {
			if strings.Contains(body, secret) {
				t.Fatalf("response carries a token or its hash: %s", body)
			}
		}
	}
	if strings.Contains(body, "203.0.113.77") || strings.Contains(body, "2001:db8:abcd:12::1") {
		t.Fatalf("response carries a full address: %s", body)
	}
	if rec := e.call(t, "GET", "/api/auth/sessions", "", nil); rec.Code != 401 {
		t.Fatalf("anonymous = %d", rec.Code)
	}
}

// KIN-176: ending one session signs that browser out, takes its step-up grants with it and is audited; the current
// session is not ended this way (409) and another user's session is not found (404).
func TestSessionsRevokeOne(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.signInFrom(t, "alice", uaFirefoxLinux, "203.0.113.7:1")
	b := e.signInFrom(t, "alice", uaChromeWin, "203.0.113.8:1")
	bob := e.signInFrom(t, "bob", uaChromeWin, "198.51.100.1:1")
	// b holds a step-up grant; it must go with the session (KIN-137).
	if rec := e.call(t, "POST", "/api/auth/step-up", b, map[string]string{"method": "password", "scope": "terminal:r1",
		"password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d %s", rec.Code, rec.Body)
	}
	l, _ := e.sessions(t, a)
	var curID, bID string
	for _, s := range l.Sessions {
		if s.Current {
			curID = s.ID
		} else {
			bID = s.ID
		}
	}
	bobList, _ := e.sessions(t, bob)

	wantError(t, e.call(t, "DELETE", "/api/auth/sessions/"+curID, a, nil), 409, "current_session")
	wantError(t, e.call(t, "DELETE", "/api/auth/sessions/"+bobList.Sessions[0].ID, a, nil), 404, "not_found")
	wantError(t, e.call(t, "DELETE", "/api/auth/sessions/nope", a, nil), 404, "not_found")
	if rec := e.call(t, "DELETE", "/api/auth/sessions/"+bID, a, nil); rec.Code != 204 {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if e.stillSignedIn(t, b) || !e.stillSignedIn(t, a) || !e.stillSignedIn(t, bob) {
		t.Fatal("wrong sessions ended")
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM step_up_grants WHERE session_hash = ?", domain.HashSessionToken(b)); n != 0 {
		t.Fatalf("step-up grants of the revoked session = %d", n)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind = ? AND details LIKE ?", app.KindSessionRevoked,
		`%"sessionRef":"`+bID+`"%`); n != 1 {
		t.Fatalf("audit events = %d", n)
	}
	wantError(t, e.call(t, "DELETE", "/api/auth/sessions/"+bID, a, nil), 404, "not_found")
}

func TestSessionsRevokeOthers(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.signInFrom(t, "alice", uaFirefoxLinux, "203.0.113.7:1")
	b := e.signInFrom(t, "alice", uaChromeWin, "203.0.113.8:1")
	c := e.miniAppSession(t, "u-alice")
	bob := e.signInFrom(t, "bob", uaChromeWin, "198.51.100.1:1")

	rec := e.call(t, "POST", "/api/auth/sessions/revoke-others", a, map[string]any{})
	if rec.Code != 200 || decode(t, rec)["revoked"] != float64(2) {
		t.Fatalf("revoke others = %d %s", rec.Code, rec.Body)
	}
	if !e.stillSignedIn(t, a) || e.stillSignedIn(t, b) || e.stillSignedIn(t, c) || !e.stillSignedIn(t, bob) {
		t.Fatal("wrong sessions ended")
	}
	if l, _ := e.sessions(t, a); len(l.Sessions) != 1 || !l.Sessions[0].Current {
		t.Fatalf("left = %+v", l)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind = ?", app.KindSessionRevoked); n != 2 {
		t.Fatalf("audit events = %d", n)
	}
}

// KIN-176 with the KIN-177 rule: a Mini App session ends other sessions only after a fresh step-up for
// sessions:revoke (used up); website sessions need none.
func TestSessionsRevokeFromMiniAppNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	web := e.signInFrom(t, "alice", uaFirefoxLinux, "203.0.113.7:1")
	mini := e.miniAppSession(t, "u-alice")
	l, _ := e.sessions(t, mini)
	var webID string
	for _, s := range l.Sessions {
		if !s.Current {
			webID = s.ID
		} else if s.Via != "telegram" {
			t.Fatalf("Mini App session via = %q", s.Via)
		}
	}

	rec := e.call(t, "DELETE", "/api/auth/sessions/"+webID, mini, nil)
	wantError(t, rec, 403, "step_up_required")
	if body := decode(t, rec); body["scope"] != app.ScopeSessionsRevoke || body["methods"] == nil {
		t.Fatalf("step_up_required body = %s", rec.Body)
	}
	stepuptest.Covers(t, "DELETE /api/auth/sessions/{id}", "sessions:revoke")
	rec = e.call(t, "POST", "/api/auth/sessions/revoke-others", mini, map[string]any{})
	wantError(t, rec, 403, "step_up_required")
	if decode(t, rec)["scope"] != app.ScopeSessionsRevoke {
		t.Fatalf("revoke-others step_up_required must name the scope: %s", rec.Body)
	}
	stepuptest.Covers(t, "POST /api/auth/sessions/revoke-others", "sessions:revoke")
	if rec := e.call(t, "POST", "/api/auth/step-up", mini, map[string]string{"method": "password",
		"scope": app.ScopeSessionsRevoke, "password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d %s", rec.Code, rec.Body)
	}
	if rec := e.call(t, "DELETE", "/api/auth/sessions/"+webID, mini, nil); rec.Code != 204 {
		t.Fatalf("revoke with grant = %d %s", rec.Code, rec.Body)
	}
	if e.stillSignedIn(t, web) || !e.stillSignedIn(t, mini) {
		t.Fatal("wrong session ended")
	}
	// Positive control: a website session ends the Mini App session without a step-up.
	web2 := e.signInFrom(t, "alice", uaChromeWin, "203.0.113.9:1")
	rec = e.call(t, "POST", "/api/auth/sessions/revoke-others", web2, map[string]any{})
	if rec.Code != 200 || decode(t, rec)["revoked"] != float64(1) || e.stillSignedIn(t, mini) {
		t.Fatalf("website revoke others = %d %s", rec.Code, rec.Body)
	}
}
