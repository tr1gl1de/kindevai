package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Passkey as a step-up method (KIN-152).

// registerWith registers authenticator a for the session and returns the passkey's API id.
func (e *pkEnv) registerWith(t *testing.T, cookie, name string, a *authenticator) string {
	t.Helper()
	id, opts := e.begin(t, cookie, map[string]string{})
	rec := e.finish(t, cookie, id, name, a.create(t, opts))
	if rec.Code != 201 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	return decode(t, rec)["id"].(string)
}

type passkeyStepUpBegin struct {
	Status    string          `json:"status"`
	ID        string          `json:"id"`
	Scope     string          `json:"scope"`
	Method    string          `json:"method"`
	ExpiresAt time.Time       `json:"expiresAt"`
	Options   json.RawMessage `json:"options"`
}

// stepUpBegin starts a passkey step-up for scope and returns the challenge.
func (e *pkEnv) stepUpBegin(t *testing.T, cookie, scope string) passkeyStepUpBegin {
	t.Helper()
	rec := e.call(t, "POST", "/api/auth/step-up", cookie, map[string]string{"method": "passkey", "scope": scope})
	if rec.Code != 200 {
		t.Fatalf("passkey step-up begin = %d %s", rec.Code, rec.Body)
	}
	var out passkeyStepUpBegin
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *pkEnv) stepUpFinish(t *testing.T, cookie, scope, challengeID string, cred json.RawMessage) *httptest.ResponseRecorder {
	t.Helper()
	return e.call(t, "POST", "/api/auth/step-up", cookie,
		map[string]any{"method": "passkey", "scope": scope, "challengeId": challengeID, "credential": cred})
}

func (e *pkEnv) danger(t *testing.T, cookie, runner string) int {
	t.Helper()
	return e.call(t, "GET", "/api/test/danger/"+runner, cookie, nil).Code
}

func (e *pkEnv) stepUpAudit(t *testing.T, kind string) []string {
	t.Helper()
	rows, err := e.db.QueryContext(t.Context(), "SELECT details FROM audit_events WHERE kind = ? ORDER BY id", kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestStepUpPasskeyGrantsOneScopedUse(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	bob, _ := login(t, e.h, "bob", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)
	bobKey := newAuthenticator(t)
	e.registerWith(t, bob, "bob key", bobKey)

	// step_up_required lists the passkey first; so does GET /api/auth/step-up.
	rec := e.call(t, "GET", "/api/test/danger/r1", alice, nil)
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	if m := decode(t, rec)["methods"]; !slices.Equal(anyStrings(m), []string{"passkey", "password"}) {
		t.Fatalf("methods = %v, want [passkey password]", m)
	}
	if m := decode(t, e.call(t, "GET", "/api/auth/step-up", alice, nil))["methods"]; !slices.Equal(anyStrings(m), []string{"passkey", "password"}) {
		t.Fatalf("GET methods = %v", m)
	}

	b := e.stepUpBegin(t, alice, "terminal:r1")
	if b.Status != "pending" || b.Method != "passkey" || b.Scope != "terminal:r1" || b.ID == "" ||
		!b.ExpiresAt.Equal(e.clock.Now().Add(domain.StepUpChallengeTTL)) {
		t.Fatalf("begin = %+v", b)
	}
	var o struct {
		PublicKey struct {
			Challenge        string `json:"challenge"`
			RPID             string `json:"rpId"`
			UserVerification string `json:"userVerification"`
			Allow            []struct {
				ID string `json:"id"`
			} `json:"allowCredentials"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(b.Options, &o); err != nil {
		t.Fatal(err)
	}
	challenge, _ := b64.DecodeString(o.PublicKey.Challenge)
	if o.PublicKey.RPID != "kindev.example.com" || o.PublicKey.UserVerification != "required" || len(challenge) != 32 ||
		len(o.PublicKey.Allow) != 1 || o.PublicKey.Allow[0].ID != b64.EncodeToString(a.credID) {
		t.Fatalf("request options = %s (want alice's credential only, UV required)", b.Options)
	}
	if strings.Contains(b.ID, o.PublicKey.Challenge) {
		t.Fatal("the challenge id must be opaque")
	}

	rec = e.stepUpFinish(t, alice, "terminal:r1", b.ID, a.assert(t, b.Options))
	if rec.Code != 200 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	g := decode(t, rec)
	if g["status"] != "granted" || g["method"] != "passkey" || g["scope"] != "terminal:r1" {
		t.Fatalf("grant = %v", g)
	}
	if c := e.danger(t, alice, "r2"); c != http.StatusForbidden {
		t.Fatalf("other scope = %d, want 403", c)
	}
	if c := e.danger(t, alice, "r1"); c != http.StatusNoContent {
		t.Fatalf("granted action = %d, want 204", c)
	}
	if c := e.danger(t, alice, "r1"); c != http.StatusForbidden {
		t.Fatalf("second use = %d, want 403 (single use)", c)
	}
	granted := e.stepUpAudit(t, "auth.step_up_granted")
	if len(granted) != 1 || !strings.Contains(granted[0], `"method":"passkey"`) || !strings.Contains(granted[0], `"scope":"terminal:r1"`) ||
		!strings.Contains(granted[0], `"name":"laptop"`) {
		t.Fatalf("granted audit = %v", granted)
	}
	if l := e.list(t, alice); l.Passkeys[0].LastUsedAt == nil {
		t.Fatalf("last use not recorded: %+v", l.Passkeys[0])
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

func TestStepUpPasskeyAssertionForOneScopeCannotGrantAnother(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)

	b := e.stepUpBegin(t, alice, "terminal:r1")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r2", b.ID, a.assert(t, b.Options)), http.StatusForbidden, "step_up_required")
	if c := e.danger(t, alice, "r2"); c != http.StatusForbidden {
		t.Fatalf("r2 = %d, want 403", c)
	}
	// The challenge is used up by the attempt: it grants r1 neither.
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b.ID, a.assert(t, b.Options)), http.StatusForbidden, "step_up_required")
	if c := e.danger(t, alice, "r1"); c != http.StatusForbidden {
		t.Fatalf("r1 = %d, want 403", c)
	}
	denied := e.stepUpAudit(t, "auth.step_up_denied")
	if len(denied) != 2 || !strings.Contains(denied[0], `"reason":"scope_mismatch"`) || !strings.Contains(denied[0], `"method":"passkey"`) ||
		!strings.Contains(denied[0], `"scope":"terminal:r2"`) || !strings.Contains(denied[1], `"reason":"challenge_invalid"`) {
		t.Fatalf("denied audit = %v", denied)
	}
}

func TestStepUpPasskeyChallengeBoundToSessionAndSingleUse(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	alice2, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)

	// Foreign session: the same user's other session cannot finish it, and gets no grant.
	b := e.stepUpBegin(t, alice, "terminal:r1")
	cred := a.assert(t, b.Options)
	wantError(t, e.stepUpFinish(t, alice2, "terminal:r1", b.ID, cred), http.StatusForbidden, "step_up_required")
	if c := e.danger(t, alice2, "r1"); c != http.StatusForbidden {
		t.Fatalf("foreign session got a grant: %d", c)
	}

	// Replay: the same challenge and assertion work once.
	b = e.stepUpBegin(t, alice, "terminal:r1")
	cred = a.assert(t, b.Options)
	if rec := e.stepUpFinish(t, alice, "terminal:r1", b.ID, cred); rec.Code != 200 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b.ID, cred), http.StatusForbidden, "step_up_required")
	// An old assertion does not answer a new challenge.
	b2 := e.stepUpBegin(t, alice, "terminal:r1")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b2.ID, cred), http.StatusForbidden, "passkey_invalid")
	if n := len(e.stepUpAudit(t, "auth.step_up_granted")); n != 1 {
		t.Fatalf("grants = %d, want 1", n)
	}

	// Expired after 2 minutes.
	b = e.stepUpBegin(t, alice, "terminal:r1")
	e.clock.add(domain.StepUpChallengeTTL + time.Second)
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b.ID, a.assert(t, b.Options)), http.StatusForbidden, "step_up_required")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", "not-a-challenge", cred), http.StatusForbidden, "step_up_required")
}

func TestStepUpPasskeyRefusesOtherUsersCredential(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	bob, _ := login(t, e.h, "bob", pkPass)
	e.registerWith(t, alice, "alice key", newAuthenticator(t))
	bobKey := newAuthenticator(t)
	e.registerWith(t, bob, "bob key", bobKey)

	b := e.stepUpBegin(t, alice, "terminal:r1")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b.ID, bobKey.assert(t, b.Options)), http.StatusForbidden, "passkey_invalid")
	if c := e.danger(t, alice, "r1"); c != http.StatusForbidden {
		t.Fatalf("bob's key granted alice: %d", c)
	}
	denied := e.stepUpAudit(t, "auth.step_up_denied")
	if len(denied) != 1 || !strings.Contains(denied[0], `"method":"passkey"`) || !strings.Contains(denied[0], `"reason":"passkey_invalid"`) {
		t.Fatalf("denied audit = %v", denied)
	}
}

func TestStepUpPasskeyRefusesCounterThatDidNotAdvance(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)

	a.count = 5
	b := e.stepUpBegin(t, alice, "terminal:r1")
	if rec := e.stepUpFinish(t, alice, "terminal:r1", b.ID, a.assert(t, b.Options)); rec.Code != 200 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	// A clone of the key answers with a counter that did not advance.
	b = e.stepUpBegin(t, alice, "terminal:r2")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r2", b.ID, a.assert(t, b.Options)), http.StatusForbidden, "passkey_invalid")
	if c := e.danger(t, alice, "r2"); c != http.StatusForbidden {
		t.Fatalf("clone granted: %d", c)
	}
	denied := e.stepUpAudit(t, "auth.step_up_denied")
	if len(denied) != 1 || !strings.Contains(denied[0], `"reason":"sign_count"`) {
		t.Fatalf("denied audit = %v", denied)
	}
	// The genuine authenticator moves on and is accepted.
	a.count = 6
	b = e.stepUpBegin(t, alice, "terminal:r2")
	if rec := e.stepUpFinish(t, alice, "terminal:r2", b.ID, a.assert(t, b.Options)); rec.Code != 200 {
		t.Fatalf("finish after clone warning = %d %s", rec.Code, rec.Body)
	}
}

func TestStepUpPasskeyIsNotASignInOrRegistrationChallenge(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)

	// A registration challenge is not a step-up challenge…
	regID, regOpts := e.begin(t, alice, map[string]string{})
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", regID, a.assert(t, regOpts)), http.StatusForbidden, "step_up_required")
	// …a sign-in (login) challenge neither…
	loginID, ch, err := domain.NewChallenge(rand.Reader, domain.PurposeLogin, "", nil, "", e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewPasskeyRepository(e.db).CreateChallenge(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	loginOpts, _ := json.Marshal(map[string]any{"publicKey": map[string]any{"challenge": b64.EncodeToString(ch.Value)}})
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", loginID, a.assert(t, loginOpts)), http.StatusForbidden, "step_up_required")
	// …and a step-up challenge does not register a passkey.
	b := e.stepUpBegin(t, alice, "terminal:r1")
	wantError(t, e.finish(t, alice, b.ID, "x", newAuthenticator(t).create(t, b.Options)), 400, "challenge_invalid")
	if c := e.danger(t, alice, "r1"); c != http.StatusForbidden {
		t.Fatalf("got a grant: %d", c)
	}
}

func TestStepUpPasskeyNeedsARegisteredPasskeyAndAPasskeyAddress(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "passkey", "scope": "terminal:r1"})
	wantError(t, rec, http.StatusConflict, "method_unavailable")
	if m := decode(t, rec)["methods"]; !slices.Equal(anyStrings(m), []string{"password"}) {
		t.Fatalf("methods = %v", m)
	}

	// Registered, but this address cannot use passkeys (no public URL, not localhost): not offered.
	noRP := passkeyStack(t, "")
	bob, _ := login(t, noRP.h, "bob", pkPass)
	if _, err := noRP.db.ExecContext(t.Context(), `INSERT INTO webauthn_credentials(id, user_id, credential_id, public_key, name, created_at)
		VALUES ('k1', 'u-bob', x'01', x'02', 'k', '2026-12-07T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	rec = noRP.call(t, "GET", "/api/test/danger/r1", bob, nil)
	if m := decode(t, rec)["methods"]; !slices.Equal(anyStrings(m), []string{"password"}) {
		t.Fatalf("methods without a passkey address = %v", m)
	}
	rec = noRP.call(t, "POST", "/api/auth/step-up", bob, map[string]string{"method": "passkey", "scope": "terminal:r1"})
	wantError(t, rec, http.StatusConflict, "passkeys_unavailable")
}
