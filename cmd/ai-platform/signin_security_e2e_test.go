package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

// KIN-153: the security acceptance matrix of every sign-in method, end to end through the served Control Plane
// (real wiring, limiters, middleware and SQLite). Handler-level edge cases stay with the identity package tests;
// these tests prove the same refusals hold in the assembled server and across methods.

const (
	secPublicURL = "https://cp.example.com" // the only RP ID / origin; the tests talk to 127.0.0.1 instead
	secRPID      = "cp.example.com"
	secBotToken  = "123456789:TEST_token-for-e2e-tests_only_0000"
	secOwnerPass = "correct horse battery"
	secUserPass  = "carol staple battery horse"
)

// secClient is one browser: its own cookie jar and request headers (e.g. the X-Forwarded-For a trusted proxy adds).
type secClient struct {
	t    *testing.T
	base string
	c    *http.Client
	hdr  map[string]string
	host string // Host header override ("" = the listener's)
	// stepUpPass, when set, lets must confirm a 403 step_up_required with this password and retry once, as the web
	// UI does (KIN-441/KIN-442); tests of the refusal itself use call.
	stepUpPass string
}

func newSecClient(t *testing.T, base string, hdr map[string]string) *secClient {
	t.Helper()
	return &secClient{t: t, base: base, c: newClient(t), hdr: hdr}
}

// secIP hands out distinct client addresses, so behind the trusted proxy every browser has its own rate limits.
var secIP atomic.Uint32

func viaProxy(t *testing.T, base string) *secClient {
	t.Helper()
	n := secIP.Add(1)
	return newSecClient(t, base, map[string]string{"X-Forwarded-For": fmt.Sprintf("198.18.%d.%d", n/250, n%250+1)})
}

type secResp struct {
	code    int
	body    map[string]any
	raw     string
	cookies []*http.Cookie
}

func (c *secClient) call(method, path string, body any) secResp {
	c.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		r = bytes.NewReader(j)
	}
	req, _ := http.NewRequestWithContext(c.t.Context(), method, c.base+path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.hdr {
		req.Header.Set(k, v)
	}
	if c.host != "" {
		req.Host = c.host
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := secResp{code: resp.StatusCode, raw: string(raw), cookies: resp.Cookies()}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func (c *secClient) must(want int, method, path string, body any) secResp {
	c.t.Helper()
	r := c.call(method, path, body)
	if scope, _ := r.body["scope"].(string); r.code == http.StatusForbidden && want != r.code && c.stepUpPass != "" &&
		r.body["error"] == "step_up_required" && scope != "" {
		c.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "password", "scope": scope, "password": c.stepUpPass})
		r = c.call(method, path, body)
	}
	if r.code != want {
		c.t.Fatalf("%s %s = %d %s, want %d", method, path, r.code, r.raw, want)
	}
	return r
}

// refused asserts an error answer with code and that it opened no session.
func (r secResp) refused(t *testing.T, what string, status int, code string) {
	t.Helper()
	if r.code != status || r.body["error"] != code {
		t.Fatalf("%s = %d %s, want %d %s", what, r.code, r.raw, status, code)
	}
	for _, c := range r.cookies {
		if c.Value != "" {
			t.Fatalf("%s set cookie %s", what, c.Name)
		}
	}
}

// sessionCookie returns the named cookie of r and checks the attributes every session cookie must have over plain
// HTTP: HttpOnly, SameSite=Strict, path /.
func (r secResp) sessionCookie(t *testing.T, name string) *http.Cookie {
	t.Helper()
	var found *http.Cookie
	for _, c := range r.cookies {
		if c.Value == "" {
			continue
		}
		if c.Name != name {
			t.Fatalf("unexpected cookie %s (want only %s)", c.Name, name)
		}
		found = c
	}
	if found == nil || !found.HttpOnly || found.SameSite != http.SameSiteStrictMode || found.Path != "/" {
		t.Fatalf("cookie %s = %+v, want HttpOnly SameSite=Strict", name, found)
	}
	return found
}

// secServer is a served Control Plane with an Owner signed in.
type secServer struct {
	dir, base string
	owner     *secClient
	proxied   bool
}

func startSecServer(t *testing.T, proxied bool, extra ...string) *secServer {
	t.Helper()
	dir := t.TempDir()
	args := append([]string{"--public-url", secPublicURL}, extra...)
	if proxied {
		args = append(args, "--trusted-proxies", "127.0.0.1/32,::1/128")
	}
	base, stop := startServe(t, dir, args...)
	t.Cleanup(stop)
	tok, err := os.ReadFile(filepath.Join(dir, "secrets", "setup-token"))
	if err != nil {
		t.Fatal(err)
	}
	s := &secServer{dir: dir, base: base, proxied: proxied}
	s.owner = s.client(t)
	s.owner.must(201, "POST", "/api/setup", map[string]string{"token": strings.TrimSpace(string(tok)), "login": "owner",
		"password": secOwnerPass, "platformName": "Acme"})
	s.owner.must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	s.owner.stepUpPass = secOwnerPass // KIN-441: account and bot-token changes need a step-up
	return s
}

func (s *secServer) client(t *testing.T) *secClient {
	if s.proxied {
		return viaProxy(t, s.base)
	}
	return newSecClient(t, s.base, nil)
}

// user creates a member account with its own password and returns its id and a signed-in browser.
func (s *secServer) user(t *testing.T, login string) (string, *secClient) {
	t.Helper()
	r := s.owner.must(201, "POST", "/api/users", map[string]string{"login": login})
	id, _ := r.body["user"].(map[string]any)["id"].(string)
	c := s.client(t)
	c.must(200, "POST", "/api/auth/login", map[string]string{"login": login, "password": r.body["temporaryPassword"].(string)})
	if r := c.call("POST", "/api/auth/password", map[string]string{"currentPassword": r.body["temporaryPassword"].(string),
		"newPassword": secUserPass}); r.code/100 != 2 {
		t.Fatalf("password change = %d %s", r.code, r.raw)
	}
	return id, c
}

// ---- software passkey ----

// softKey is a software platform authenticator ("none" attestation, ES256). Fields break one thing at a time.
type softKey struct {
	key    *ecdsa.PrivateKey
	credID []byte
	origin string // clientDataJSON origin
	rpID   string // hashed into authenticatorData
	flags  byte
	handle []byte // user handle from the creation options
	count  uint32
}

var b64url = base64.RawURLEncoding

func newSoftKey(t *testing.T) *softKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &softKey{key: k, credID: id, origin: secPublicURL, rpID: secRPID, flags: 0x01 | 0x04 | 0x08 | 0x10 | 0x40}
}

func challengeOf(t *testing.T, options json.RawMessage) (challenge, rpID, userID string) {
	t.Helper()
	var o struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			RPID      string `json:"rpId"`
			RP        struct {
				ID string `json:"id"`
			} `json:"rp"`
			User struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &o); err != nil || o.PublicKey.Challenge == "" {
		t.Fatalf("options %s: %v", options, err)
	}
	return o.PublicKey.Challenge, o.PublicKey.RPID + o.PublicKey.RP.ID, o.PublicKey.User.ID
}

func (a *softKey) create(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()
	ch, _, user := challengeOf(t, options)
	a.handle, _ = b64url.DecodeString(user)
	clientData, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": ch, "origin": a.origin, "crossOrigin": false})
	x, y := a.key.X.FillBytes(make([]byte, 32)), a.key.Y.FillBytes(make([]byte, 32))
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		t.Fatal(err)
	}
	rpHash := sha256.Sum256([]byte(a.rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(a.flags)
	_ = binary.Write(&auth, binary.BigEndian, a.count)
	auth.Write(bytes.Repeat([]byte{0xAD}, 16))
	_ = binary.Write(&auth, binary.BigEndian, uint16(len(a.credID)))
	auth.Write(a.credID)
	auth.Write(cose)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{"id": b64url.EncodeToString(a.credID), "rawId": b64url.EncodeToString(a.credID),
		"type": "public-key", "authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{"clientDataJSON": b64url.EncodeToString(clientData),
			"attestationObject": b64url.EncodeToString(att), "transports": []string{"internal"}}})
	return out
}

func (a *softKey) assert(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()
	ch, _, _ := challengeOf(t, options)
	clientData, _ := json.Marshal(map[string]any{"type": "webauthn.get", "challenge": ch, "origin": a.origin, "crossOrigin": false})
	rpHash := sha256.Sum256([]byte(a.rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(a.flags &^ 0x40)
	_ = binary.Write(&auth, binary.BigEndian, a.count)
	cd := sha256.Sum256(clientData)
	digest := sha256.Sum256(append(auth.Bytes(), cd[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{"id": b64url.EncodeToString(a.credID), "rawId": b64url.EncodeToString(a.credID),
		"type": "public-key", "authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{"clientDataJSON": b64url.EncodeToString(clientData),
			"authenticatorData": b64url.EncodeToString(auth.Bytes()), "signature": b64url.EncodeToString(sig),
			"userHandle": b64url.EncodeToString(a.handle)}})
	return out
}

// register adds a passkey to c's account (a fresh sign-in needs no re-entered password) and returns its id.
func register(t *testing.T, c *secClient, a *softKey) string {
	t.Helper()
	b := c.must(200, "POST", "/api/auth/passkeys/register/begin", map[string]string{})
	opts, _ := json.Marshal(b.body["options"])
	r := c.must(201, "POST", "/api/auth/passkeys/register/finish", map[string]any{"challengeId": b.body["challengeId"],
		"name": "Laptop", "credential": a.create(t, opts)})
	return r.body["id"].(string)
}

// loginBegin returns a passkey sign-in challenge id and its request options.
func loginBegin(t *testing.T, c *secClient) (string, json.RawMessage) {
	t.Helper()
	b := c.must(200, "POST", "/api/auth/passkeys/login/begin", map[string]string{})
	opts, _ := json.Marshal(b.body["options"])
	return b.body["challengeId"].(string), opts
}

func loginFinish(c *secClient, id string, cred json.RawMessage) secResp {
	c.t.Helper()
	return c.call("POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": cred})
}

func stepUpBegin(t *testing.T, c *secClient, scope string) (string, json.RawMessage) {
	t.Helper()
	b := c.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "passkey", "scope": scope})
	opts, _ := json.Marshal(b.body["options"])
	return b.body["id"].(string), opts
}

func stepUpFinish(c *secClient, scope, id string, cred json.RawMessage) secResp {
	c.t.Helper()
	return c.call("POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": scope, "challengeId": id, "credential": cred})
}

// AC (KIN-153): passkey sign-in through the served Control Plane refuses replayed assertions and challenges, the
// wrong origin (including the address the browser actually used) and RP ID hash, a missing UV flag, challenges of
// another purpose (registration, step-up), another user's key and an unknown key — all with the same 401
// passkey_invalid body and no cookie; success opens only kd_session (HttpOnly, SameSite=Strict); a counter that does
// not advance is refused and flags the passkey; Host and X-Forwarded-* never change the RP ID.
func TestSignInSecurityPasskeyMatrix(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	_, carol := s.user(t, "carol")
	_, bob := s.user(t, "bob")
	carolKey, bobKey := newSoftKey(t), newSoftKey(t)
	register(t, carol, carolKey)
	register(t, bob, bobKey)

	// Spoofed host headers (Host, X-Forwarded-Host/Proto) do not move the RP ID away from --public-url.
	spoof := s.client(t)
	spoof.host = "evil.example"
	spoof.hdr["X-Forwarded-Host"], spoof.hdr["X-Forwarded-Proto"] = "evil.example", "https"
	if _, opts := loginBegin(t, spoof); !strings.Contains(string(opts), `"rpId":"`+secRPID+`"`) {
		t.Fatalf("RP ID followed request headers: %s", opts)
	}

	browser := s.client(t)
	var firstBody string
	for _, c := range []struct {
		name string
		cred func(t *testing.T) (string, json.RawMessage)
	}{
		{"wrong origin", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *carolKey
			k.origin = "https://evil.example"
			return id, k.assert(t, opts)
		}},
		{"origin of the address actually used", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *carolKey
			k.origin = s.base
			return id, k.assert(t, opts)
		}},
		{"wrong RP ID hash", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *carolKey
			k.rpID = "evil.example"
			return id, k.assert(t, opts)
		}},
		{"parent domain RP ID hash", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *carolKey
			k.rpID = "example.com"
			return id, k.assert(t, opts)
		}},
		{"no user verification", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *carolKey
			k.flags &^= 0x04
			return id, k.assert(t, opts)
		}},
		{"assertion for another challenge", func(t *testing.T) (string, json.RawMessage) {
			_, old := loginBegin(t, browser)
			id, _ := loginBegin(t, browser)
			return id, carolKey.assert(t, old)
		}},
		{"registration challenge", func(t *testing.T) (string, json.RawMessage) {
			b := carol.must(200, "POST", "/api/auth/passkeys/register/begin", map[string]string{})
			opts, _ := json.Marshal(b.body["options"])
			return b.body["challengeId"].(string), carolKey.assert(t, opts)
		}},
		{"step-up challenge", func(t *testing.T) (string, json.RawMessage) {
			id, opts := stepUpBegin(t, carol, "passkey:register")
			return id, carolKey.assert(t, opts)
		}},
		{"another user's key with this user's handle", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := *bobKey
			k.handle = carolKey.handle
			return id, k.assert(t, opts)
		}},
		{"unknown key", func(t *testing.T) (string, json.RawMessage) {
			id, opts := loginBegin(t, browser)
			k := newSoftKey(t)
			k.handle = carolKey.handle
			return id, k.assert(t, opts)
		}},
		{"unknown challenge", func(t *testing.T) (string, json.RawMessage) {
			_, opts := loginBegin(t, browser)
			return "not-a-challenge", carolKey.assert(t, opts)
		}},
	} {
		// One server, so the cases run in turn; each from its own address, as together they exceed one address's
		// sign-in budget.
		browser = s.client(t)
		id, cred := c.cred(t)
		r := loginFinish(browser, id, cred)
		r.refused(t, "passkey sign-in, "+c.name, 401, "passkey_invalid")
		if firstBody == "" {
			firstBody = r.raw
		} else if r.raw != firstBody {
			t.Fatalf("%s: failure answers differ: %s vs %s", c.name, r.raw, firstBody)
		}
	}
	if code := browser.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Fatalf("refused sign-ins left a session: %d", code)
	}

	// Success, then replay of the same challenge and assertion.
	id, opts := loginBegin(t, browser)
	cred := carolKey.assert(t, opts)
	r := browser.must(200, "POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": cred})
	r.sessionCookie(t, "kd_session")
	if me := browser.must(200, "GET", "/api/auth/me", nil); me.body["login"] != "carol" {
		t.Fatalf("me = %s", me.raw)
	}
	loginFinish(s.client(t), id, cred).refused(t, "replayed assertion", 401, "passkey_invalid")

	// Cloned key: bob's counter goes 5 → 5; the second use is refused and the passkey flagged.
	bobKey.count = 5
	id, opts = loginBegin(t, browser)
	browser.must(200, "POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": bobKey.assert(t, opts)})
	clone := s.client(t)
	id, opts = loginBegin(t, clone)
	loginFinish(clone, id, bobKey.assert(t, opts)).refused(t, "cloned key", 401, "passkey_invalid")
	list := bob.must(200, "GET", "/api/auth/passkeys", nil)
	if !strings.Contains(list.raw, `"suspectedClone":true`) {
		t.Fatalf("passkey not flagged: %s", list.raw)
	}
}

// AC (KIN-153): a passkey step-up grant is bound to the scope it was asked for, to the session that asked, and is
// used once — checked through a real consumer (setting the first password of a passwordless account,
// account:password). The last-sign-in-method guard keeps one method under concurrent removals.
func TestSignInSecurityStepUpAndLastMethodGuard(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	_, carol := s.user(t, "carol")
	key := newSoftKey(t)
	pk := register(t, carol, key)
	// KIN-443: with a single passkey the account cannot go passkey-only; a second one makes it possible.
	carol.call("DELETE", "/api/auth/password", map[string]string{"currentPassword": secUserPass}).
		refused(t, "passkey-only with one passkey", 409, "passkey_only_needs_two")
	register(t, carol, newSoftKey(t))
	if r := carol.call("DELETE", "/api/auth/password", map[string]string{"currentPassword": secUserPass}); r.code != 204 {
		t.Fatalf("remove password = %d %s", r.code, r.raw)
	}
	// A second session of the same (now passwordless) account.
	other := s.client(t)
	id, opts := loginBegin(t, other)
	other.must(200, "POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": key.assert(t, opts)})
	setPassword := func(c *secClient) secResp {
		return c.call("POST", "/api/auth/password", map[string]string{"newPassword": secUserPass})
	}

	// Challenge of another session.
	id, opts = stepUpBegin(t, carol, "account:password")
	stepUpFinish(other, "account:password", id, key.assert(t, opts)).refused(t, "foreign session's challenge", 403, "step_up_required")
	// Assertion for one scope offered for another.
	id, opts = stepUpBegin(t, carol, "passkey:register")
	stepUpFinish(carol, "account:password", id, key.assert(t, opts)).refused(t, "other scope", 403, "step_up_required")
	// A sign-in challenge is no step-up challenge.
	id, opts = loginBegin(t, carol)
	stepUpFinish(carol, "account:password", id, key.assert(t, opts)).refused(t, "sign-in challenge", 403, "step_up_required")
	// A grant for another scope does not unlock account:password.
	id, opts = stepUpBegin(t, carol, "passkey:register")
	carol.must(200, "POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": "passkey:register",
		"challengeId": id, "credential": key.assert(t, opts)})
	r := setPassword(carol)
	r.refused(t, "grant of another scope", 403, "step_up_required")
	if r.body["scope"] != "account:password" {
		t.Fatalf("step_up_required names the scope %v, want account:password", r.body["scope"])
	}
	stepuptest.Covers(t, "POST /api/auth/password", "account:password")
	// The right grant, replayed, and used from another session.
	id, opts = stepUpBegin(t, carol, "account:password")
	cred := key.assert(t, opts)
	carol.must(200, "POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": "account:password",
		"challengeId": id, "credential": cred})
	stepUpFinish(carol, "account:password", id, cred).refused(t, "replayed step-up", 403, "step_up_required")
	setPassword(other).refused(t, "grant of another session", 403, "step_up_required")
	if r := setPassword(carol); r.code/100 != 2 {
		t.Fatalf("set password with grant = %d %s", r.code, r.raw)
	}
	carol.must(204, "DELETE", "/api/auth/password", map[string]string{"currentPassword": secUserPass})
	setPassword(carol).refused(t, "used grant", 403, "step_up_required")

	// Password + two passkeys, the password and one passkey removed at once: exactly one removal wins, since either
	// order would leave a passkey-only account with a single passkey (KIN-443).
	id, opts = stepUpBegin(t, carol, "account:password")
	carol.must(200, "POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": "account:password",
		"challengeId": id, "credential": key.assert(t, opts)})
	if r := setPassword(carol); r.code/100 != 2 {
		t.Fatalf("set password = %d %s", r.code, r.raw)
	}
	var wg sync.WaitGroup
	var pw, pkr secResp
	start := make(chan struct{})
	wg.Go(func() {
		<-start
		pw = carol.call("DELETE", "/api/auth/password", map[string]string{"currentPassword": secUserPass})
	})
	wg.Go(func() { <-start; pkr = carol.call("DELETE", "/api/auth/passkeys/"+pk, nil) })
	close(start)
	wg.Wait()
	ok := 0
	for _, r := range []secResp{pw, pkr} {
		switch {
		case r.code == 204:
			ok++
		case r.code == 409 && r.body["error"] == "passkey_only_needs_two":
		default:
			t.Fatalf("concurrent removal = %d %s", r.code, r.raw)
		}
	}
	me := carol.must(200, "GET", "/api/auth/me", nil)
	keys := carol.must(200, "GET", "/api/auth/passkeys", nil)
	if ok != 1 || (me.body["hasPassword"] != true && !strings.Contains(keys.raw, pk)) {
		t.Fatalf("removals succeeded %d; me %s; passkeys %s", ok, me.raw, keys.raw)
	}
}

func recoverOwner(t *testing.T, dir string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := run(t.Context(), []string{"recover-owner", "--data", dir, "--public-url", secPublicURL}, &out, &errOut, nil); err != nil {
		t.Fatalf("recover-owner: %v (%s)", err, errOut.String())
	}
	m := recoveryLink.FindStringSubmatch(out.String())
	if m == nil {
		t.Fatalf("no link in %q", out.String())
	}
	return m[1]
}

// AC (KIN-153): an Owner recovery link works once; an older link is revoked by a newer one and an expired link is
// refused, each without a session; success opens only kd_session. A disabled account cannot sign in with a password
// or a passkey, its sessions end, and the refusal looks like a wrong password; the Owner cannot be disabled.
func TestSignInSecurityRecoveryAndDisabledAccount(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	bobID, bob := s.user(t, "bob")
	key := newSoftKey(t)
	register(t, bob, key)
	// Positive control: this key signs bob in while the account is enabled.
	pc := s.client(t)
	id, opts := loginBegin(t, pc)
	pc.must(200, "POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": key.assert(t, opts)})

	wrong := s.client(t).call("POST", "/api/auth/login", map[string]string{"login": "bob", "password": "not the password at all"})
	s.owner.must(204, "POST", "/api/users/"+bobID+"/disable", nil)
	if code := bob.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Fatalf("disabled user's session = %d", code)
	}
	r := s.client(t).call("POST", "/api/auth/login", map[string]string{"login": "bob", "password": secUserPass})
	r.refused(t, "disabled password sign-in", 401, "invalid_credentials")
	if r.raw != wrong.raw {
		t.Fatalf("disabled answer %s differs from a wrong password %s", r.raw, wrong.raw)
	}
	c := s.client(t)
	id, opts = loginBegin(t, c)
	loginFinish(c, id, key.assert(t, opts)).refused(t, "disabled passkey sign-in", 401, "passkey_invalid")
	me := s.owner.must(200, "GET", "/api/auth/me", nil)
	if r := s.owner.must(422, "POST", "/api/users/"+me.body["id"].(string)+"/disable", nil); r.body["message"] != "owner_cannot_be_disabled" {
		t.Fatalf("disabling the Owner = %d %s", r.code, r.raw)
	}
	s.owner.must(200, "GET", "/api/auth/me", nil)

	// Recovery: link 1 revoked by link 2, link 2 single-use, link 3 expired.
	first, second := recoverOwner(t, s.dir), recoverOwner(t, s.dir)
	redeem := func(tok string) secResp {
		return s.client(t).call("POST", "/api/auth/recover", map[string]any{"token": tok, "password": "a brand new owner secret"})
	}
	redeem(first).refused(t, "revoked link", 410, "recovery_revoked")
	ok := redeem(second)
	if ok.code != 200 {
		t.Fatalf("recover = %d %s", ok.code, ok.raw)
	}
	ok.sessionCookie(t, "kd_session")
	redeem(second).refused(t, "used link", 410, "recovery_used")
	s.client(t).call("POST", "/api/auth/recover/preview", map[string]string{"token": second}).refused(t, "used link preview", 410, "recovery_used")
	third := recoverOwner(t, s.dir)
	d, err := db.Open(t.Context(), bootstrap.DBPath(s.dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	// Expiry without waiting 15 minutes: move the pending link's expiry to its creation time.
	if _, err := d.ExecContext(t.Context(), "UPDATE owner_recovery_tokens SET expires_at = created_at WHERE consumed_at IS NULL AND revoked_at IS NULL"); err != nil {
		t.Fatal(err)
	}
	redeem(third).refused(t, "expired link", 410, "recovery_expired")
	redeem("0123456789abcdefghijklmnopqrstuvwxyzABCDEFG").refused(t, "unknown link", 404, "recovery_invalid")
}

// AC (KIN-443): a passkey-only Owner recovers through `ai-platform recover-owner` by enrolling a new passkey on the
// recovery page, not a password; all sessions end and the new passkey signs in.
func TestSignInSecurityRecoveryEnrolsPasskeyForPasskeyOnlyOwner(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	register(t, s.owner, newSoftKey(t))
	register(t, s.owner, newSoftKey(t))
	s.owner.must(204, "DELETE", "/api/auth/password", map[string]string{"currentPassword": secOwnerPass})

	tok := recoverOwner(t, s.dir)
	holder := s.client(t)
	prev := holder.must(200, "POST", "/api/auth/recover/preview", map[string]string{"token": tok})
	if prev.body["hasPassword"] != false || prev.body["passkeyEnrolment"] != true {
		t.Fatalf("preview = %s", prev.raw)
	}
	b := holder.must(200, "POST", "/api/auth/recover/passkey/begin", map[string]any{"token": tok})
	opts, _ := json.Marshal(b.body["options"])
	fresh := newSoftKey(t)
	r := holder.must(200, "POST", "/api/auth/recover/passkey/finish", map[string]any{"token": tok,
		"challengeId": b.body["challengeId"], "name": "Recovered", "credential": fresh.create(t, opts)})
	r.sessionCookie(t, "kd_session")
	if code := s.owner.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Fatalf("the old Owner session survived recovery: %d", code)
	}
	if me := holder.must(200, "GET", "/api/auth/me", nil); me.body["hasPassword"] != false {
		t.Fatalf("me = %s: no password is set by a passkey recovery", me.raw)
	}
	c := s.client(t)
	id, lo := loginBegin(t, c)
	c.must(200, "POST", "/api/auth/passkeys/login/finish", map[string]any{"challengeId": id, "credential": fresh.assert(t, lo)})
	holder.call("POST", "/api/auth/recover/passkey/begin", map[string]any{"token": tok}).refused(t, "used link", 410, "recovery_used")
}

// ---- Telegram ----

// tgWebAuth builds a tgAuthResult like oauth.telegram.org (HMAC-SHA256 keyed with SHA-256 of the bot token).
func tgWebAuth(token string, tgID int64, at time.Time) string {
	members := [][2]string{{"id", strconv.FormatInt(tgID, 10)}, {"first_name", `"Ann"`}, {"auth_date", strconv.FormatInt(at.Unix(), 10)}}
	lines, parts := []string{}, []string{}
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

// tamperedID changes the Telegram user id of a signed tgAuthResult and keeps its hash.
func tamperedID(t *testing.T, raw string, id int64) string {
	t.Helper()
	js, err := b64url.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(js, &m); err != nil {
		t.Fatal(err)
	}
	m["id"] = id
	out, _ := json.Marshal(m)
	return b64url.EncodeToString(out)
}

// tgInitData signs Mini App launch data like Telegram (key HMAC("WebAppData", bot token)).
func tgInitData(token string, tgID int64, at time.Time) string {
	fields := map[string]string{"auth_date": strconv.FormatInt(at.Unix(), 10), "query_id": "AAQ",
		"user": `{"id":` + strconv.FormatInt(tgID, 10) + `,"first_name":"Ann"}`}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, len(keys))
	v := url.Values{}
	for i, k := range keys {
		lines[i] = k + "=" + fields[k]
		v.Set(k, fields[k])
	}
	sk := hmac.New(sha256.New, []byte("WebAppData"))
	sk.Write([]byte(token))
	m := hmac.New(sha256.New, sk.Sum(nil))
	m.Write([]byte(strings.Join(lines, "\n")))
	v.Set("hash", hex.EncodeToString(m.Sum(nil)))
	return v.Encode()
}

// AC (KIN-153): Telegram Login on the website and in the Mini App sign in only an already linked, enabled account:
// a replayed result (also the one used to link), a stale or future auth_date, a forged signature and an unlinked
// Telegram id are refused without a session, and nothing creates an account or a link. The website opens only
// kd_session, the Mini App only kd_tg_session (both HttpOnly, SameSite=Strict over HTTP). Disabling the account ends
// both sessions and refuses both methods. (Same-tab binding of /login/telegram is a browser-side check:
// web/src/features/telegram/telegramWeb.test.tsx "never posts a result this tab did not ask for".)
func TestSignInSecurityTelegramMatrix(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	s.owner.must(200, "PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_test_bot",
		"appShortName": "app", "botToken": secBotToken})
	carolID, carol := s.user(t, "carol")
	now := time.Now()
	linkWith := tgWebAuth(secBotToken, 4242, now)
	carol.must(200, "POST", "/api/telegram/link/web", map[string]string{"tgAuthResult": linkWith, "password": secUserPass})
	users := len(s.owner.must(200, "GET", "/api/users", nil).raw)

	web := func(c *secClient, raw string) secResp {
		return c.call("POST", "/api/auth/telegram-web/login", map[string]string{"tgAuthResult": raw})
	}
	mini := func(c *secClient, raw string) secResp {
		return c.call("POST", "/api/telegram/login", map[string]string{"initData": raw})
	}
	for _, c := range []struct {
		name, raw, code string
		status          int
	}{
		{"result already used to link", linkWith, "telegram_auth_used", 401},
		{"stale auth_date", tgWebAuth(secBotToken, 4242, now.Add(-11*time.Minute)), "telegram_auth_expired", 401},
		{"future auth_date", tgWebAuth(secBotToken, 4242, now.Add(3*time.Minute)), "telegram_auth_expired", 401},
		{"signed with another bot token", tgWebAuth("987654321:ANOTHER_token-for-e2e-tests_only_00", 4242, now), "telegram_auth_invalid", 401},
		{"tampered user id", tamperedID(t, tgWebAuth(secBotToken, 4242, now.Add(-5*time.Second)), 1), "telegram_auth_invalid", 401},
		{"unlinked Telegram id", tgWebAuth(secBotToken, 999, now), "telegram_not_linked", 401},
	} {
		// Sequential on purpose: the cases share one server.
		t.Run(c.name, func(t *testing.T) {
			web(s.client(t), c.raw).refused(t, "website sign-in", c.status, c.code)
		})
	}
	// Mini App launch data (initData) is accepted again within its window by design: Telegram hands the same data to
	// every relaunch of the app, so only the signature and auth_date window (1 h past, 5 min future) bind it.
	forged := strings.Replace(tgInitData(secBotToken, 4242, now), "%22id%22%3A4242", "%22id%22%3A4243", 1)
	if !strings.Contains(tgInitData(secBotToken, 4242, now), "%22id%22%3A4242") {
		t.Fatal("tampering helper no longer matches the encoded user")
	}
	for _, c := range []struct{ name, raw, code string }{
		{"unlinked Telegram id", tgInitData(secBotToken, 999, now), "telegram_not_linked"},
		{"stale auth_date", tgInitData(secBotToken, 4242, now.Add(-2*time.Hour)), "telegram_auth_expired"},
		{"future auth_date", tgInitData(secBotToken, 4242, now.Add(10*time.Minute)), "telegram_auth_expired"},
		{"signed with another bot token", tgInitData("987654321:ANOTHER_token-for-e2e-tests_only_00", 4242, now), "telegram_auth_invalid"},
		{"tampered user, hash kept", forged, "telegram_auth_invalid"},
	} {
		mini(s.client(t), c.raw).refused(t, "Mini App sign-in, "+c.name, 401, c.code)
	}
	if n := len(s.owner.must(200, "GET", "/api/users", nil).raw); n != users {
		t.Fatal("a Telegram sign-in changed the accounts")
	}
	if r := web(s.client(t), tgWebAuth(secBotToken, 999, now.Add(-time.Second))); r.body["error"] != "telegram_not_linked" {
		t.Fatalf("an unlinked id became linked: %s", r.raw)
	}

	// Website: kd_session only; the same result again is a replay.
	wb := s.client(t)
	fresh := tgWebAuth(secBotToken, 4242, now.Add(-time.Second))
	web(wb, fresh).sessionCookie(t, "kd_session")
	web(s.client(t), fresh).refused(t, "replayed result", 401, "telegram_auth_used")
	// Mini App: kd_tg_session only.
	mb := s.client(t)
	r := mini(mb, tgInitData(secBotToken, 4242, now))
	if r.code != 200 {
		t.Fatalf("Mini App sign-in = %d %s", r.code, r.raw)
	}
	r.sessionCookie(t, "kd_tg_session")
	for _, b := range []*secClient{wb, mb} {
		if me := b.must(200, "GET", "/api/auth/me", nil); me.body["login"] != "carol" {
			t.Fatalf("me = %s", me.raw)
		}
	}

	s.owner.must(204, "POST", "/api/users/"+carolID+"/disable", nil)
	for name, b := range map[string]*secClient{"website": wb, "Mini App": mb, "password": carol} {
		if code := b.call("GET", "/api/auth/me", nil).code; code != 401 {
			t.Fatalf("%s session of a disabled account = %d", name, code)
		}
	}
	web(s.client(t), tgWebAuth(secBotToken, 4242, now.Add(-2*time.Second))).refused(t, "disabled website", 403, "account_disabled")
	mini(s.client(t), tgInitData(secBotToken, 4242, now.Add(-2*time.Second))).refused(t, "disabled Mini App", 403, "account_disabled")
}

// AC (KIN-177): with Telegram as the account's last sign-in method, unlinking it is refused from the website and the
// Mini App alike and keeps the link and the Mini App session; a Mini App session removes a passkey only after
// step-up (scope passkey:revoke); unlinking Telegram and removing the last passkey at once leave exactly one method.
func TestSignInSecurityTelegramLastMethodGuard(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	s.owner.must(200, "PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_test_bot",
		"appShortName": "app", "botToken": secBotToken})
	_, carol := s.user(t, "carol")
	carol.must(200, "POST", "/api/telegram/link/web", map[string]string{"tgAuthResult": tgWebAuth(secBotToken, 4343, time.Now()),
		"password": secUserPass})
	linked := func() bool {
		return carol.must(200, "GET", "/api/telegram/link", nil).body["identity"] != nil
	}

	// Telegram is the only method left once the password is gone (which ends the account's other sessions).
	carol.must(204, "DELETE", "/api/auth/password", map[string]string{"currentPassword": secUserPass})
	mb := s.client(t)
	mb.must(200, "POST", "/api/telegram/login", map[string]string{"initData": tgInitData(secBotToken, 4343, time.Now())})
	carol.call("DELETE", "/api/telegram/link", nil).refused(t, "website unlink of the last method", 409, "last_sign_in_method")
	mb.call("DELETE", "/api/telegram/link", nil).refused(t, "Mini App unlink of the last method", 409, "last_sign_in_method")
	if !linked() {
		t.Fatal("the last sign-in method was removed")
	}
	mb.must(200, "GET", "/api/auth/me", nil)

	// Telegram + one passkey. The Mini App session may not remove the passkey without step-up.
	pk := register(t, carol, newSoftKey(t))
	r := mb.call("DELETE", "/api/auth/passkeys/"+pk, nil)
	r.refused(t, "Mini App passkey removal without step-up", 403, "step_up_required")
	if r.body["scope"] != "passkey:revoke" {
		t.Fatalf("step_up_required scope = %v", r.body["scope"])
	}

	// Both removals at once: exactly one wins and one method remains (KIN-443: the unlink alone would already leave a
	// passkey-only account with one passkey, so it is refused either way).
	var wg sync.WaitGroup
	var unlink, revoke secResp
	start := make(chan struct{})
	wg.Go(func() { <-start; unlink = carol.call("DELETE", "/api/telegram/link", nil) })
	wg.Go(func() { <-start; revoke = carol.call("DELETE", "/api/auth/passkeys/"+pk, nil) })
	close(start)
	wg.Wait()
	ok := 0
	for _, r := range []secResp{unlink, revoke} {
		switch {
		case r.code == 204:
			ok++
		case r.code == 409 && (r.body["error"] == "last_sign_in_method" || r.body["error"] == "passkey_only_needs_two"): // KIN-443
		default:
			t.Fatalf("concurrent removal = %d %s", r.code, r.raw)
		}
	}
	hasKey := strings.Contains(carol.must(200, "GET", "/api/auth/passkeys", nil).raw, pk)
	if ok != 1 || linked() == hasKey {
		t.Fatalf("removals succeeded %d; Telegram linked %v; passkey kept %v", ok, linked(), hasKey)
	}
	// The Mini App session lives exactly as long as the Telegram link.
	if code := mb.call("GET", "/api/auth/me", nil).code; (code == 200) != linked() {
		t.Fatalf("Mini App session = %d with Telegram linked %v", code, linked())
	}
}

// ---- rate limits and proxy headers ----

// AC (KIN-153, KIN-129): without --trusted-proxies, X-Forwarded-For/Forwarded/X-Real-IP from the peer are ignored:
// password and passkey sign-in share one budget of 20 attempts per address, Telegram website and Mini App sign-in have
// 20 each and Owner recovery 10 (token buckets regaining one attempt per minute); a spoofed X-Forwarded-Proto does not make cookies Secure and a spoofed host does
// not move the RP ID.
func TestSignInSecurityRateLimitsIgnoreSpoofedForwardedHeaders(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false) // one password sign-in of the Owner already counted against 127.0.0.1
	n := 0
	spoofed := func() *secClient {
		n++
		ip := fmt.Sprintf("203.0.113.%d", n)
		c := newSecClient(t, s.base, map[string]string{"X-Forwarded-For": ip, "X-Real-IP": ip, "Forwarded": "for=" + ip,
			"X-Forwarded-Proto": "https", "X-Forwarded-Host": "evil.example"})
		c.host = "evil.example"
		return c
	}
	r := spoofed().must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	if c := r.sessionCookie(t, "kd_session"); c.Secure {
		t.Fatal("a spoofed X-Forwarded-Proto made the cookie Secure")
	}
	if _, opts := loginBegin(t, spoofed()); !strings.Contains(string(opts), `"rpId":"`+secRPID+`"`) {
		t.Fatalf("RP ID followed spoofed headers: %s", opts)
	}
	for used := 3; used < 20; used++ { // setup login + the two above
		if c := spoofed().call("POST", "/api/auth/login", "{}").code; c == 429 {
			t.Fatalf("limited after %d attempts", used)
		}
	}
	spoofed().call("POST", "/api/auth/login", "{}").refused(t, "21st password attempt", 429, "rate_limited")
	spoofed().call("POST", "/api/auth/passkeys/login/begin", "{}").refused(t, "passkey after password budget", 429, "rate_limited")
	spoofed().call("POST", "/api/auth/passkeys/login/finish", "{}").refused(t, "passkey finish after budget", 429, "rate_limited")

	for _, c := range []struct {
		path  string
		limit int
	}{{"/api/auth/telegram-web/login", 20}, {"/api/telegram/login", 20}, {"/api/auth/recover/preview", 10}} {
		for i := range c.limit {
			if code := spoofed().call("POST", c.path, "{}").code; code == 429 {
				t.Fatalf("%s limited after %d attempts", c.path, i)
			}
		}
		spoofed().call("POST", c.path, "{}").refused(t, c.path+" over the limit", 429, "rate_limited")
	}
}

// AC (KIN-153, KIN-129): behind a trusted reverse proxy the forwarded client address keys the limits (one client's
// exhausted budget leaves another's intact, and an address the client prepends itself is not believed), the
// proxy's X-Forwarded-Proto: https makes the cookie Secure, and the RP ID still comes only from --public-url.
// Cross-site posts to every sign-in endpoint are refused (login CSRF) while same-origin ones pass. IPv6 clients are
// limited per /64 (regression: rotating addresses inside one's own /64 reset the budget). X-Forwarded-For is parsed
// strictly (KIN-177): "address:port" hops key their client, unusable ones share a separate unknown-client bucket.
func TestSignInSecurityRateLimitsBehindTrustedProxy(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	from := func(xff string) *secClient {
		return newSecClient(t, s.base, map[string]string{"X-Forwarded-For": xff, "X-Forwarded-Proto": "https",
			"X-Forwarded-Host": "evil.example"})
	}
	r := from("192.0.2.1").must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	if c := r.sessionCookie(t, "kd_session"); !c.Secure {
		t.Fatal("cookie not Secure behind an HTTPS proxy")
	}
	if _, opts := loginBegin(t, from("192.0.2.2")); !strings.Contains(string(opts), `"rpId":"`+secRPID+`"`) {
		t.Fatalf("RP ID followed forwarded headers: %s", opts)
	}
	for range 20 {
		from("192.0.2.7").call("POST", "/api/auth/login", "{}")
	}
	from("192.0.2.7").call("POST", "/api/auth/login", "{}").refused(t, "exhausted client", 429, "rate_limited")
	from("192.0.2.7").call("POST", "/api/auth/passkeys/login/begin", "{}").refused(t, "exhausted client's passkey", 429, "rate_limited")
	// The client prepends a fresh address; the proxy appends the real one, which is what counts.
	from("192.0.2.99, 192.0.2.7").call("POST", "/api/auth/login", "{}").refused(t, "prepended address", 429, "rate_limited")
	if c := from("192.0.2.8").call("POST", "/api/auth/login", "{}").code; c == 429 {
		t.Fatal("another client was limited by the first one's attempts")
	}

	// Login CSRF: a cross-site page cannot post a sign-in (e.g. an attacker's Telegram result or recovery link) into
	// the victim's browser through any method.
	for _, path := range []string{"/api/auth/login", "/api/auth/passkeys/login/finish", "/api/auth/telegram-web/login",
		"/api/telegram/login", "/api/auth/recover", "/api/auth/recover/passkey/begin", "/api/auth/recover/passkey/finish"} {
		for _, h := range []map[string]string{
			{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
			{"Origin": "https://evil.example"}, // a browser without Fetch Metadata
			{"Origin": "null"},                 // sandboxed frame or opaque origin
		} {
			c := from("192.0.2.9")
			maps.Copy(c.hdr, h)
			c.call("POST", path, "{}").refused(t, fmt.Sprintf("cross-site %s %v", path, h), 403, "cross_origin")
		}
	}
	// Positive control: the dashboard's own same-origin posts pass the check.
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "same-origin", "Origin": secPublicURL}, {"Origin": secPublicURL}} {
		c := from("192.0.2.10")
		c.host = secRPID
		maps.Copy(c.hdr, h)
		if r := c.call("POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass}); r.code != 200 {
			t.Fatalf("same-origin sign-in %v = %d %s", h, r.code, r.raw)
		}
	}

	// IPv6: one client rotating addresses inside its /64 shares one budget; another /64 does not.
	for i := range 20 {
		from(fmt.Sprintf("2001:db8:1:2::%x", i+1)).call("POST", "/api/auth/login", "{}")
	}
	from("2001:db8:1:2:ffff::1").call("POST", "/api/auth/login", "{}").refused(t, "same /64", 429, "rate_limited")
	if c := from("2001:db8:1:3::1").call("POST", "/api/auth/login", "{}").code; c == 429 {
		t.Fatal("another /64 was limited")
	}

	// KIN-177: a proxy that appends "address:port" still keys each client separately (regression: such hops were
	// rejected and every client fell into the proxy's own bucket), and requests without a usable client address
	// share one bucket of their own that does not limit well-formed clients.
	for range 20 {
		from("192.0.2.60:1111").call("POST", "/api/auth/login", "{}")
	}
	from("192.0.2.60:2222").call("POST", "/api/auth/login", "{}").refused(t, "same client, other port", 429, "rate_limited")
	for _, xff := range []string{"192.0.2.61:3333", "[2001:db8:9::1]:443"} {
		if c := from(xff).call("POST", "/api/auth/login", "{}").code; c == 429 {
			t.Fatalf("client %s was limited by another client's attempts", xff)
		}
	}
	for range 20 {
		from("garbage").call("POST", "/api/auth/login", "{}")
	}
	from("not-an-ip").call("POST", "/api/auth/login", "{}").refused(t, "unknown client", 429, "rate_limited")
	if c := from("192.0.2.62").call("POST", "/api/auth/login", "{}").code; c == 429 {
		t.Fatal("a well-formed client was limited by requests without a client address")
	}
}

// AC (KIN-196, regression): an attacker who linked their own Telegram account during a takeover loses it on Owner
// recovery. The preview shows the link; after recovery the attacker's Mini App session is gone, Mini App and website
// Telegram sign-in answer telegram_not_linked without a session, Telegram is no longer a step-up method, the audit
// entry records the removal and the owner_recovered alert is not sent to the removed chat.
func TestSignInSecurityRecoveryRemovesAttackerTelegram(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	s.owner.must(200, "PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_test_bot",
		"appShortName": "app", "botToken": secBotToken})
	const attacker = 4747
	linkedAt := time.Now().Add(-30 * time.Second) // distinct auth_dates: a repeated one would be a replay
	s.owner.must(200, "POST", "/api/telegram/link/web", map[string]string{"tgAuthResult": tgWebAuth(secBotToken, attacker, linkedAt),
		"password": secOwnerPass})
	mini := func(c *secClient) secResp {
		return c.call("POST", "/api/telegram/login", map[string]string{"initData": tgInitData(secBotToken, attacker, time.Now())})
	}
	// Positive controls: the attacker's Telegram signs in as the Owner and confirms step-up.
	mb := s.client(t)
	if r := mini(mb); r.code != 200 {
		t.Fatalf("attacker Mini App sign-in = %d %s", r.code, r.raw)
	}
	if m := s.owner.must(200, "GET", "/api/auth/step-up", nil).raw; !strings.Contains(m, `"telegram"`) {
		t.Fatalf("step-up methods before recovery = %s", m)
	}

	tok := recoverOwner(t, s.dir)
	pv := s.client(t).must(200, "POST", "/api/auth/recover/preview", map[string]string{"token": tok})
	if tg, _ := pv.body["telegram"].(map[string]any); tg == nil || tg["id"] != float64(attacker) || tg["linkedAt"] == nil {
		t.Fatalf("preview = %s", pv.raw)
	}
	owner := s.client(t)
	owner.must(200, "POST", "/api/auth/recover", map[string]any{"token": tok, "password": "a brand new owner secret"})

	if code := mb.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Fatalf("attacker's Mini App session after recovery = %d", code)
	}
	again := s.client(t)
	r := mini(again)
	r.refused(t, "attacker Mini App sign-in after recovery", 401, "telegram_not_linked")
	if code := again.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Fatalf("refused Mini App sign-in opened a session: %d", code)
	}
	s.client(t).call("POST", "/api/auth/telegram-web/login", map[string]string{"tgAuthResult": tgWebAuth(secBotToken, attacker,
		linkedAt.Add(10*time.Second))}).refused(t, "attacker website sign-in after recovery", 401, "telegram_not_linked")
	if m := owner.must(200, "GET", "/api/auth/step-up", nil).raw; strings.Contains(m, `"telegram"`) {
		t.Fatalf("step-up methods after recovery = %s", m)
	}
	if owner.must(200, "GET", "/api/telegram/link", nil).body["identity"] != nil {
		t.Fatal("the Owner still has Telegram linked")
	}

	d, err := db.Open(t.Context(), bootstrap.DBPath(s.dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	var details string
	if err := d.QueryRowContext(t.Context(), "SELECT details FROM audit_events WHERE kind = 'auth.owner_recovered'").Scan(&details); err != nil ||
		!strings.Contains(details, `"telegramUnlinked":"true"`) {
		t.Fatalf("auth.owner_recovered details = %s (%v)", details, err)
	}
	// The alert is raised from the outbox after the recovery commits; its Telegram messages are queued with it.
	var alertID string
	deadline := time.Now().Add(e2eWait)
	for {
		err := d.QueryRowContext(t.Context(), "SELECT id FROM alerts WHERE kind = 'owner_recovered'").Scan(&alertID)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no owner_recovered alert: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var sent int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM outbox_events WHERE topic = 'telegram.send' AND idempotency_key LIKE ?",
		"alert/"+alertID+"/%").Scan(&sent); err != nil || sent != 0 {
		t.Fatalf("owner_recovered alert queued for Telegram %d times (%v)", sent, err)
	}
}
