package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KIN-443: passkey-only accounts (the password removed, two or more passkeys) and Owner recovery that enrols a
// passkey instead of setting a password.

func (e *pkEnv) removePassword(t *testing.T, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	return e.call(t, "DELETE", "/api/auth/password", cookie, map[string]string{"currentPassword": pkPass})
}

func (e *pkEnv) countAudit(t *testing.T, kind string) int {
	t.Helper()
	return countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind = '"+kind+"'")
}

// AC: one passkey refused, two allowed, removing one of the last two refused; the password can be set again with
// a fresh step-up.
func TestPasskeyOnlyNeedsTwoPasskeysAndPasswordComesBackWithStepUp(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	laptop := newAuthenticator(t)
	first := e.registerWith(t, alice, "laptop", laptop)
	wantError(t, e.removePassword(t, alice), http.StatusConflict, "passkey_only_needs_two")
	if e.countAudit(t, "user.password_removed") != 0 {
		t.Fatal("a refused removal was audited")
	}

	e.register(t, alice, "phone")
	if rec := e.removePassword(t, alice); rec.Code != http.StatusNoContent {
		t.Fatalf("remove with two passkeys = %d %s", rec.Code, rec.Body)
	}
	if e.countAudit(t, "user.password_removed") != 1 || e.countAudit(t, "auth.passkey_only_enabled") != 1 {
		t.Fatal("passkey-only switch not audited")
	}
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+first, alice, nil), http.StatusConflict, "passkey_only_needs_two")
	if l := e.list(t, alice); len(l.Passkeys) != 2 {
		t.Fatalf("passkeys = %d, want 2", len(l.Passkeys))
	}

	// Re-enabling a password: without a grant the server asks for a step-up (a passkey is the only method).
	set := func() *httptest.ResponseRecorder {
		return e.call(t, "POST", "/api/auth/password", alice, map[string]string{"newPassword": "a brand new password"})
	}
	rec := set()
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	if b := decode(t, rec); b["scope"] != "account:password" || !slices.Equal(anyStrings(b["methods"]), []string{"passkey"}) {
		t.Fatalf("step-up answer = %v", b)
	}
	b := e.stepUpBegin(t, alice, "account:password")
	if rec := e.stepUpFinish(t, alice, "account:password", b.ID, laptop.assert(t, b.Options)); rec.Code != http.StatusOK {
		t.Fatalf("step-up = %d %s", rec.Code, rec.Body)
	}
	if rec := set(); rec.Code != http.StatusNoContent {
		t.Fatalf("set password after step-up = %d %s", rec.Code, rec.Body)
	}
	if v := decode(t, e.call(t, "GET", "/api/auth/me", alice, nil)); v["hasPassword"] != true {
		t.Fatalf("me = %v, want hasPassword", v)
	}
	// With the password back, either passkey may go again.
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+first, alice, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke with a password = %d %s", rec.Code, rec.Body)
	}
}

// passkeyOnlyOwner makes alice a passwordless Owner with one passkey and returns a recovery link token.
func (e *pkEnv) passkeyOnlyOwner(t *testing.T) (cookie, token string) {
	t.Helper()
	cookie, _ = login(t, e.h, "alice", pkPass)
	e.register(t, cookie, "lost phone")
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET platform_role = 'owner', password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	token, _, _, err := e.recovery.Issue(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	return cookie, token
}

func (e *pkEnv) recoverBegin(t *testing.T, token string, keep bool) (string, json.RawMessage) {
	t.Helper()
	rec := e.call(t, "POST", "/api/auth/recover/passkey/begin", "", map[string]any{"token": token, "keepPasskeys": keep})
	if rec.Code != http.StatusOK {
		t.Fatalf("recover begin = %d %s", rec.Code, rec.Body)
	}
	var out RegisterBeginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.ChallengeID, out.Options
}

// AC: recovery for a passkey-only Owner registers a new passkey instead of a password; sessions and step-up grants
// are revoked, the old passkeys removed unless kept, a new session opens and the link is spent.
func TestOwnerRecoveryEnrolsAPasskeyForPasskeyOnlyOwner(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	old, token := e.passkeyOnlyOwner(t)
	if err := e.stepUp.Repo.CreateGrant(t.Context(), domain.NewStepUpGrant("g1", domain.HashSessionToken(old), "u-alice",
		"terminal:r1", "password", e.clock.Now())); err != nil {
		t.Fatal(err)
	}

	prev := decode(t, e.call(t, "POST", "/api/auth/recover/preview", "", map[string]string{"token": token}))
	if prev["hasPassword"] != false || prev["passkeyEnrolment"] != true {
		t.Fatalf("preview = %v, want a passwordless Owner offered passkey enrolment", prev)
	}

	id, opts := e.recoverBegin(t, token, false)
	fresh := newAuthenticator(t)
	rec := e.call(t, "POST", "/api/auth/recover/passkey/finish", "", RecoverPasskeyFinishRequest{Token: token,
		ChallengeID: id, Name: "new laptop", Credential: fresh.create(t, opts)})
	if rec.Code != http.StatusOK {
		t.Fatalf("recover finish = %d %s", rec.Code, rec.Body)
	}
	var session string
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			session = c.Value
		}
	}
	if session == "" {
		t.Fatal("no session after recovery")
	}
	wantError(t, e.call(t, "GET", "/api/auth/me", old, nil), http.StatusUnauthorized, "unauthenticated")
	if n := countRows(t, e.db, "SELECT count(*) FROM step_up_grants WHERE user_id = 'u-alice'"); n != 0 {
		t.Fatalf("step-up grants after recovery = %d", n)
	}
	l := e.list(t, session)
	if len(l.Passkeys) != 1 || l.Passkeys[0].Name != "new laptop" {
		t.Fatalf("passkeys after recovery = %+v, want only the new one", l.Passkeys)
	}
	if v := decode(t, e.call(t, "GET", "/api/auth/me", session, nil)); v["hasPassword"] != false {
		t.Fatalf("me = %v: recovery with a passkey must not set a password", v)
	}
	details := e.stepUpAudit(t, "auth.owner_recovered")
	if len(details) != 1 || !strings.Contains(details[0], `"method":"passkey"`) || !strings.Contains(details[0], `"passkeysRevoked":"1"`) {
		t.Fatalf("owner_recovered audit = %v", details)
	}
	if reg := e.stepUpAudit(t, "auth.passkey_registered"); !strings.Contains(reg[len(reg)-1], "owner_recovery") {
		t.Fatalf("passkey_registered audit = %v", reg)
	}
	// The new passkey signs in; the link is spent.
	b := e.call(t, "POST", "/api/auth/passkeys/login/begin", "", map[string]string{})
	var lb LoginBeginResponse
	_ = json.Unmarshal(b.Body.Bytes(), &lb)
	if rec := e.call(t, "POST", "/api/auth/passkeys/login/finish", "", map[string]any{"challengeId": lb.ChallengeID,
		"credential": fresh.assert(t, lb.Options)}); rec.Code != http.StatusOK {
		t.Fatalf("sign-in with the recovered passkey = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.call(t, "POST", "/api/auth/recover/passkey/begin", "", map[string]any{"token": token}),
		http.StatusGone, "recovery_used")
}

func TestOwnerRecoveryWithPasskeyCanKeepOldPasskeys(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	_, token := e.passkeyOnlyOwner(t)
	id, opts := e.recoverBegin(t, token, true)
	rec := e.call(t, "POST", "/api/auth/recover/passkey/finish", "", RecoverPasskeyFinishRequest{Token: token,
		ChallengeID: id, Name: "new", Credential: newAuthenticator(t).create(t, opts), KeepPasskeys: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("recover finish = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM webauthn_credentials WHERE user_id = 'u-alice'"); n != 2 {
		t.Fatalf("passkeys = %d, want the kept one and the new one", n)
	}
}

// Owner decision (KIN-443 review): an Owner who has a password may recover with a passkey too; the password is
// cleared in the same transaction, so a possibly leaked password never survives recovery.
func TestOwnerRecoveryWithPasskeyClearsThePassword(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET platform_role = 'owner' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	token, _, _, err := e.recovery.Issue(t.Context(), "alice")
	if err != nil {
		t.Fatal(err)
	}
	prev := decode(t, e.call(t, "POST", "/api/auth/recover/preview", "", map[string]string{"token": token}))
	if prev["hasPassword"] != true || prev["passkeyEnrolment"] != true {
		t.Fatalf("preview = %v, want passkey enrolment offered to an Owner with a password", prev)
	}
	id, opts := e.recoverBegin(t, token, false)
	rec := e.call(t, "POST", "/api/auth/recover/passkey/finish", "", RecoverPasskeyFinishRequest{Token: token,
		ChallengeID: id, Name: "new", Credential: newAuthenticator(t).create(t, opts)})
	if rec.Code != http.StatusOK {
		t.Fatalf("recover finish = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.call(t, "POST", "/api/auth/login", "", map[string]string{"login": "alice", "password": pkPass}),
		http.StatusUnauthorized, "invalid_credentials")
	details := e.stepUpAudit(t, "auth.owner_recovered")
	if len(details) != 1 || !strings.Contains(details[0], `"passwordRemoved":"true"`) {
		t.Fatalf("owner_recovered audit = %v, want passwordRemoved", details)
	}
}

// The keep-passkeys choice is bound into the challenge at begin: a finish with another choice is refused (409) and
// the link stays unspent.
func TestOwnerRecoveryPasskeyChoiceIsBoundAtBegin(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	_, token := e.passkeyOnlyOwner(t)
	id, opts := e.recoverBegin(t, token, false)
	wantError(t, e.call(t, "POST", "/api/auth/recover/passkey/finish", "", RecoverPasskeyFinishRequest{Token: token,
		ChallengeID: id, Credential: newAuthenticator(t).create(t, opts), KeepPasskeys: true}),
		http.StatusConflict, "recovery_choice_changed")
	if n := countRows(t, e.db, "SELECT count(*) FROM owner_recovery_tokens WHERE consumed_at IS NOT NULL"); n != 0 {
		t.Fatalf("spent links = %d after a changed choice", n)
	}
	if n := countRows(t, e.db, "SELECT count(*) FROM webauthn_credentials WHERE user_id = 'u-alice'"); n != 1 {
		t.Fatalf("passkeys = %d, want the old one untouched", n)
	}
}

// Without passkey enrolment wired, the recovery passkey routes answer 409 passkeys_unavailable, never 500.
func TestOwnerRecoveryPasskeyUnwiredIsUnavailable(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	_, token := e.passkeyOnlyOwner(t)
	e.recovery.Enrolment = nil
	if prev := decode(t, e.call(t, "POST", "/api/auth/recover/preview", "", map[string]string{"token": token})); prev["passkeyEnrolment"] != false {
		t.Fatalf("preview = %v, want no passkey enrolment", prev)
	}
	wantError(t, e.call(t, "POST", "/api/auth/recover/passkey/begin", "", map[string]any{"token": token}),
		http.StatusConflict, "passkeys_unavailable")
	wantError(t, e.call(t, "POST", "/api/auth/recover/passkey/finish", "", map[string]any{"token": token,
		"challengeId": "x", "credential": json.RawMessage(`{}`)}), http.StatusConflict, "passkeys_unavailable")
}

// Two removals at once on a passkey-only account with three passkeys: exactly one wins, the other is refused, and
// two passkeys remain (with two, either removal alone is refused).
func TestPasskeyOnlyConcurrentRemovalsKeepTwo(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	a, b := e.register(t, alice, "a"), e.register(t, alice, "b")
	e.register(t, alice, "c")
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	codes := make([]*httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	for i, id := range []string{a, b} {
		wg.Go(func() { <-start; codes[i] = e.call(t, "DELETE", "/api/auth/passkeys/"+id, alice, nil) })
	}
	close(start)
	wg.Wait()
	ok := 0
	for _, r := range codes {
		switch {
		case r.Code == http.StatusNoContent:
			ok++
		case r.Code == http.StatusConflict && decode(t, r)["error"] == "passkey_only_needs_two":
		default:
			t.Fatalf("concurrent removal = %d %s", r.Code, r.Body)
		}
	}
	if l := e.list(t, alice); ok != 1 || len(l.Passkeys) != 2 {
		t.Fatalf("removals succeeded %d, passkeys left %d; want 1 and 2", ok, len(l.Passkeys))
	}
}

// The registration challenge is bound to the link: another link (or a session) cannot finish it, and a refused
// response leaves the link unspent.
func TestOwnerRecoveryPasskeyChallengeIsBoundToTheLink(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	cookie, token := e.passkeyOnlyOwner(t)
	id, opts := e.recoverBegin(t, token, false)
	cred := newAuthenticator(t).create(t, opts)
	// A session cannot use the recovery challenge for a normal registration.
	wantError(t, e.finish(t, cookie, id, "x", cred), http.StatusBadRequest, "challenge_invalid")

	id, opts = e.recoverBegin(t, token, false)
	cred = newAuthenticator(t).create(t, opts)
	newer, _, _, err := e.recovery.Issue(t.Context(), "alice") // revokes token
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, e.call(t, "POST", "/api/auth/recover/passkey/finish", "", RecoverPasskeyFinishRequest{Token: newer,
		ChallengeID: id, Credential: cred}), http.StatusBadRequest, "challenge_invalid")
	if n := countRows(t, e.db, "SELECT count(*) FROM owner_recovery_tokens WHERE consumed_at IS NOT NULL"); n != 0 {
		t.Fatalf("spent links = %d after refused attempts", n)
	}
}
