package httpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
)

// get answers the request options from login/begin with an assertion (PublicKeyCredential JSON).
func (a *authenticator) get(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()
	var opts struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &opts); err != nil || opts.PublicKey.Challenge == "" {
		t.Fatalf("options %s: %v", options, err)
	}
	clientData, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": opts.PublicKey.Challenge,
		"origin": a.origin, "crossOrigin": false})
	rpHash := sha256.Sum256([]byte(a.rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(a.flags &^ 0x40) // no attested credential data in an assertion
	_ = binary.Write(&auth, binary.BigEndian, a.count)
	cdHash := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(bytes.Clone(auth.Bytes()), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(clientData),
			"authenticatorData": b64.EncodeToString(auth.Bytes()), "signature": b64.EncodeToString(sig),
			"userHandle": b64.EncodeToString(a.handle)},
	})
	return out
}

// loginBegin starts a passkey sign-in without a session and returns the challenge id and request options.
func (e *pkEnv) loginBegin(t *testing.T) (string, json.RawMessage) {
	t.Helper()
	rec := e.call(t, "POST", "/api/auth/passkeys/login/begin", "", map[string]string{})
	if rec.Code != 200 {
		t.Fatalf("login/begin = %d %s", rec.Code, rec.Body)
	}
	var out LoginBeginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.ChallengeID, out.Options
}

func (e *pkEnv) loginFinish(t *testing.T, challengeID string, cred json.RawMessage) *httptest.ResponseRecorder {
	t.Helper()
	return e.call(t, "POST", "/api/auth/passkeys/login/finish", "", LoginFinishRequest{ChallengeID: challengeID, Credential: cred})
}

// signIn runs a whole passkey sign-in with a.
func (e *pkEnv) signIn(t *testing.T, a *authenticator) *httptest.ResponseRecorder {
	t.Helper()
	id, opts := e.loginBegin(t)
	return e.loginFinish(t, id, a.get(t, opts))
}

// withPasskey registers a fresh authenticator for alice and returns it.
func (e *pkEnv) withPasskey(t *testing.T) *authenticator {
	t.Helper()
	alice, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "MacBook", a)
	return a
}

func wantPasskeyInvalid(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized || decode(t, rec)["error"] != "passkey_invalid" || sessionCookie(t, rec) != nil {
		t.Fatalf("want 401 passkey_invalid without a session, got %d %s", rec.Code, rec.Body)
	}
}

func (e *pkEnv) scalar(t *testing.T, q string, args ...any) string {
	t.Helper()
	var s *string
	if err := e.db.QueryRowContext(t.Context(), q, args...).Scan(&s); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestPasskeySignInDiscoverable(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)

	id, opts := e.loginBegin(t)
	var o struct {
		PublicKey struct {
			RPID             string            `json:"rpId"`
			Challenge        string            `json:"challenge"`
			UserVerification string            `json:"userVerification"`
			Allow            []json.RawMessage `json:"allowCredentials"`
		} `json:"publicKey"`
	}
	_ = json.Unmarshal(opts, &o)
	if o.PublicKey.RPID != "kindev.example.com" || o.PublicKey.UserVerification != "required" ||
		len(o.PublicKey.Allow) != 0 || o.PublicKey.Challenge == "" || strings.Contains(id, o.PublicKey.Challenge) {
		t.Fatalf("request options = %s", opts)
	}
	row := e.scalar(t, `SELECT purpose || '|' || coalesce(user_id, '-') || '|' || (session_hash IS NULL) || '|' ||
		CAST(round((julianday(expires_at) - julianday(created_at)) * 86400) AS INTEGER) FROM webauthn_challenges WHERE purpose = 'login'`)
	if row != "login|-|1|120" {
		t.Fatalf("challenge row = %s", row)
	}

	a.count = 7
	rec := e.loginFinish(t, id, a.get(t, opts))
	if rec.Code != 200 {
		t.Fatalf("login/finish = %d %s", rec.Code, rec.Body)
	}
	c := sessionCookie(t, rec)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v", c)
	}
	if u := decode(t, rec)["user"].(map[string]any); u["login"] != "alice" || u["mustChangePassword"] != false {
		t.Fatalf("user = %v", u)
	}
	if me := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: c.Value}); me.Code != 200 {
		t.Fatalf("me = %d", me.Code)
	}
	if via := e.scalar(t, "SELECT group_concat(via) FROM user_sessions WHERE token_hash = ?", hashOf(c.Value)); via != "passkey" {
		t.Fatalf("session via = %s", via)
	}
	if got := e.scalar(t, "SELECT sign_count || '|' || (last_used_at IS NOT NULL) FROM webauthn_credentials"); got != "7|1" {
		t.Fatalf("credential after sign-in = %s", got)
	}
	ok := e.scalar(t, "SELECT details FROM audit_events WHERE kind = 'auth.login_succeeded' ORDER BY id DESC LIMIT 1")
	if !strings.Contains(ok, `"method":"passkey"`) || !strings.Contains(ok, `"name":"MacBook"`) {
		t.Fatalf("auth.login_succeeded details = %s", ok)
	}
	if l := e.list(t, c.Value); l.Passkeys[0].LastUsedAt == nil {
		t.Fatalf("lastUsedAt not shown: %+v", l.Passkeys[0])
	}
}

func hashOf(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Owner decision: an account without a password signs in with its passkey.
func TestPasskeySignInPasswordlessAccount(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	if rec := e.signIn(t, a); rec.Code != 200 {
		t.Fatalf("passwordless sign-in = %d %s", rec.Code, rec.Body)
	}
}

// must_change_password still applies to a passkey session.
func TestPasskeySignInKeepsMustChangePassword(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET must_change_password = 1 WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	rec := e.signIn(t, a)
	if rec.Code != 200 || decode(t, rec)["user"].(map[string]any)["mustChangePassword"] != true {
		t.Fatalf("sign-in = %d %s", rec.Code, rec.Body)
	}
	got := e.call(t, "GET", "/api/auth/passkeys", sessionCookie(t, rec).Value, nil)
	if got.Code != http.StatusForbidden || decode(t, got)["error"] != "password_change_required" {
		t.Fatalf("protected call = %d %s", got.Code, got.Body)
	}
}

func TestPasskeySignInReplayAndExpiredChallenge(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)

	id, opts := e.loginBegin(t)
	assertion := a.get(t, opts)
	if rec := e.loginFinish(t, id, assertion); rec.Code != 200 {
		t.Fatalf("first use = %d %s", rec.Code, rec.Body)
	}
	wantPasskeyInvalid(t, e.loginFinish(t, id, assertion)) // same challenge again
	id2, _ := e.loginBegin(t)
	wantPasskeyInvalid(t, e.loginFinish(t, id2, assertion)) // the used assertion against a fresh challenge

	id3, opts3 := e.loginBegin(t)
	e.clock.add(2*time.Minute + time.Second)
	wantPasskeyInvalid(t, e.loginFinish(t, id3, a.get(t, opts3)))

	// A sign-in challenge is never accepted by registration, nor a registration one by sign-in.
	alice, _ := login(t, e.h, "alice", pkPass)
	id4, opts4 := e.loginBegin(t)
	if rec := e.finish(t, alice, id4, "x", newAuthenticator(t).create(t, opts4)); rec.Code != 400 {
		t.Fatalf("login challenge used for registration = %d", rec.Code)
	}
	regID, regOpts := e.begin(t, alice, map[string]string{})
	wantPasskeyInvalid(t, e.loginFinish(t, regID, a.get(t, regOpts)))
}

func TestPasskeySignInRejectsWrongOriginAndRPID(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	a.origin = "https://evil.example.net"
	wantPasskeyInvalid(t, e.signIn(t, a))
	a.origin, a.rpID = pkOrigin, "evil.example.net"
	wantPasskeyInvalid(t, e.signIn(t, a))
	a.rpID, a.flags = "kindev.example.com", a.flags&^0x04 // no user verification
	wantPasskeyInvalid(t, e.signIn(t, a))
	a.flags |= 0x04
	if rec := e.signIn(t, a); rec.Code != 200 {
		t.Fatalf("valid sign-in after failures = %d %s", rec.Code, rec.Body)
	}
	failed := e.scalar(t, "SELECT count(*) FROM audit_events WHERE kind = 'auth.login_failed' AND details LIKE '%\"method\":\"passkey\"%'")
	if failed != "3" {
		t.Fatalf("auth.login_failed with method=passkey = %s", failed)
	}
}

// Unknown credential, disabled user, forged signature and a foreign user handle all get the same answer.
func TestPasskeySignInFailuresAreIndistinguishable(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	bodies := map[string]string{}

	stranger := newAuthenticator(t)
	stranger.handle = bytes.Repeat([]byte{7}, 64)
	rec := e.signIn(t, stranger)
	wantPasskeyInvalid(t, rec)
	bodies["unknown credential"] = rec.Body.String()

	forged := *a
	forged.key = newAuthenticator(t).key
	rec = e.signIn(t, &forged)
	wantPasskeyInvalid(t, rec)
	bodies["bad signature"] = rec.Body.String()

	foreign := *a
	foreign.handle = bytes.Repeat([]byte{9}, 64)
	rec = e.signIn(t, &foreign)
	wantPasskeyInvalid(t, rec)
	bodies["foreign user handle"] = rec.Body.String()

	if err := e.users.SetDisabled(t.Context(), "u-alice", true); err != nil {
		t.Fatal(err)
	}
	rec = e.signIn(t, a)
	wantPasskeyInvalid(t, rec)
	bodies["disabled user"] = rec.Body.String()

	for k, b := range bodies {
		if b != bodies["unknown credential"] {
			t.Errorf("%s answers %s, unknown credential %s", k, b, bodies["unknown credential"])
		}
	}
	if n := e.scalar(t, "SELECT count(*) FROM user_sessions WHERE via = 'passkey'"); n != "0" {
		t.Fatalf("passkey sessions = %s", n)
	}
	disabled := e.scalar(t, "SELECT details FROM audit_events WHERE kind = 'auth.login_failed' ORDER BY id DESC LIMIT 1")
	if !strings.Contains(disabled, `"reason":"disabled"`) || !strings.Contains(disabled, `"name":"MacBook"`) {
		t.Fatalf("disabled sign-in audit = %s", disabled)
	}
}

func TestPasskeySignInCloneDetection(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	a.count = 5
	if rec := e.signIn(t, a); rec.Code != 200 {
		t.Fatalf("counter 5 = %d %s", rec.Code, rec.Body)
	}
	clone := *a // same key, stale counter
	wantPasskeyInvalid(t, e.signIn(t, &clone))
	if got := e.scalar(t, "SELECT sign_count || '|' || (suspected_clone_at IS NOT NULL) FROM webauthn_credentials"); got != "5|1" {
		t.Fatalf("credential after clone = %s", got)
	}
	if len(e.outbox.msgs) != 1 || e.outbox.msgs[0].Topic != app.TopicPasskeyCloneSuspected {
		t.Fatalf("alert = %+v", e.outbox.msgs)
	}
	var ev app.PasskeyCloneSuspectedEvent
	if err := json.Unmarshal(e.outbox.msgs[0].Payload, &ev); err != nil || ev.Login != "alice" || ev.PasskeyID == "" || ev.Name != "MacBook" {
		t.Fatalf("alert payload %s: %v", e.outbox.msgs[0].Payload, err)
	}
	if got := e.scalar(t, "SELECT count(*) FROM audit_events WHERE kind = 'auth.passkey_clone_suspected'"); got != "1" {
		t.Fatalf("clone audit events = %s", got)
	}
	// A suspected clone never signs in again, whatever counter it shows.
	a.count = 9
	wantPasskeyInvalid(t, e.signIn(t, a))
	if len(e.outbox.msgs) != 1 {
		t.Fatalf("alert raised again: %d", len(e.outbox.msgs))
	}
	alice, _ := login(t, e.h, "alice", pkPass)
	if l := e.list(t, alice); !l.Passkeys[0].SuspectedClone {
		t.Fatalf("list does not flag the clone: %+v", l.Passkeys[0])
	}
}

// Synced passkeys always report counter 0 and are accepted every time.
func TestPasskeySignInSyncedCounterZero(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	for range 3 {
		if rec := e.signIn(t, a); rec.Code != 200 {
			t.Fatalf("synced sign-in = %d %s", rec.Code, rec.Body)
		}
	}
}

// Passkey sign-in shares the per-address limiter with password sign-in: begin always counts, finish only fails.
func TestPasskeySignInRateLimitSharedWithPasswordLogin(t *testing.T) {
	t.Parallel()
	e := passkeyStackWith(t, pkOrigin, 4)
	stranger := newAuthenticator(t)
	stranger.handle = bytes.Repeat([]byte{7}, 64)
	id, opts := e.loginBegin(t)                                        // 1
	wantPasskeyInvalid(t, e.loginFinish(t, id, stranger.get(t, opts))) // 2
	id, opts = e.loginBegin(t)                                         // 3
	wantPasskeyInvalid(t, e.loginFinish(t, id, stranger.get(t, opts))) // 4
	if rec := e.call(t, "POST", "/api/auth/passkeys/login/begin", "", map[string]string{}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("begin after the limit = %d", rec.Code)
	}
	rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/login", body: `{"login":"alice","password":"` + pkPass + `"}`})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("password login after passkey failures = %d", rec.Code)
	}
	if rec := e.loginFinish(t, "x", stranger.get(t, opts)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("finish after the limit = %d", rec.Code)
	}
}

func TestPasskeySignInUnavailableWithoutRP(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, "http://10.0.0.5:8080")
	rec := e.call(t, "POST", "/api/auth/passkeys/login/begin", "", map[string]string{})
	if rec.Code != http.StatusConflict || decode(t, rec)["reason"] != "ip_host" {
		t.Fatalf("begin = %d %s", rec.Code, rec.Body)
	}
}

// The login page offers the passkey button only where this page may use passkeys.
func TestAuthMethodsReportPasskeyAvailability(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		publicURL string
		want      bool
	}{{pkOrigin, true}, {"http://10.0.0.5:8080", false}} {
		e := passkeyStack(t, tc.publicURL)
		rec := e.call(t, "GET", "/api/auth/methods", "", nil)
		if rec.Code != 200 || decode(t, rec)["passkey"] != tc.want {
			t.Errorf("%s: methods = %d %s", tc.publicURL, rec.Code, rec.Body)
		}
	}
}

// A storage failure while looking up the credential is a 500, not a refused passkey charged to the client.
func TestPasskeySignInStorageFailureIsNotACredentialFailure(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	id, opts := e.loginBegin(t)
	if _, err := e.db.ExecContext(t.Context(), "DROP TABLE webauthn_user_handles"); err != nil {
		t.Fatal(err)
	}
	if rec := e.loginFinish(t, id, a.get(t, opts)); rec.Code != http.StatusInternalServerError {
		t.Fatalf("finish with a broken store = %d %s", rec.Code, rec.Body)
	}
}
