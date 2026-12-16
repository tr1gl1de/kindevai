package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
)

// KIN-445: the passkey ceremonies (registration, sign-in, step-up: begin and finish) and the step-up replay matrix,
// end to end through the served Control Plane behind a trusted proxy. Handler-level edge cases (an expired step-up
// challenge with a fake clock: TestStepUpPasskeyChallengeBoundToSessionAndSingleUse) stay in the identity package.

// probeN makes every probe's login new: a taken login is refused before the step-up.
var probeN atomic.Uint32

// stepUpProbe is a dangerous Owner action used to see whether a grant exists: creating an account (user_create:new).
func stepUpProbe(c *secClient) secResp {
	c.t.Helper()
	return c.call("POST", "/api/users", map[string]string{"login": fmt.Sprintf("probe%d", probeN.Add(1))})
}

func wantNoGrant(t *testing.T, c *secClient, what string) {
	t.Helper()
	if r := stepUpProbe(c); r.code != 403 || r.body["error"] != "step_up_required" {
		t.Fatalf("%s: probe = %d %s, want 403 step_up_required (no grant)", what, r.code, r.raw)
	}
}

// crossSite are the request headers of a cross-site POST from a browser: with Fetch Metadata, Origin only (older
// browsers), an opaque origin, and a sibling subdomain (same-site is not same-origin).
var crossSite = []map[string]string{
	{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
	{"Origin": "https://evil.example"},
	{"Origin": "null"},
	{"Sec-Fetch-Site": "same-site", "Origin": "https://sub." + secRPID},
}

// AC (KIN-445): every passkey ceremony endpoint refuses a cross-site POST without a matching Origin (403
// cross_origin) before doing anything: no challenge, no passkey, no grant, no session; a GET has no side effects;
// the session cookie of a passkey sign-in is HttpOnly and SameSite=Strict; same-origin requests pass.
func TestPasskeyCeremoniesRefuseCrossSiteAndGet(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, true)
	key := newSoftKey(t)
	register(t, s.owner, key)
	keys := func() int {
		var l struct{ Passkeys []any }
		_ = json.Unmarshal([]byte(s.owner.must(200, "GET", "/api/auth/passkeys", nil).raw), &l)
		return len(l.Passkeys)
	}

	// Valid ceremony payloads, begun same-origin, finished cross-site: a cross-site page cannot complete them.
	b := s.owner.must(200, "POST", "/api/auth/passkeys/register/begin", map[string]string{})
	regOpts, _ := json.Marshal(b.body["options"])
	regFinish := map[string]any{"challengeId": b.body["challengeId"], "name": "Evil", "credential": newSoftKey(t).create(t, regOpts)}
	loginID, loginOpts := loginBegin(t, s.client(t))
	loginFinishBody := map[string]any{"challengeId": loginID, "credential": key.assert(t, loginOpts)}
	stepID, stepOpts := stepUpBegin(t, s.owner, "user_create:new")
	stepFinish := map[string]any{"method": "passkey", "scope": "user_create:new", "challengeId": stepID, "credential": key.assert(t, stepOpts)}

	for _, c := range []struct {
		path string
		body any
	}{
		{"/api/auth/passkeys/register/begin", map[string]string{}},
		{"/api/auth/passkeys/register/finish", regFinish},
		{"/api/auth/passkeys/login/begin", map[string]string{}},
		{"/api/auth/passkeys/login/finish", loginFinishBody},
		{"/api/auth/step-up", map[string]string{"method": "passkey", "scope": "user_create:new"}},
		{"/api/auth/step-up", stepFinish},
	} {
		for _, h := range crossSite {
			// The Owner's own browser (its session cookie) sends the forged request.
			forged := &secClient{t: t, base: s.base, c: s.owner.c, hdr: maps.Clone(s.owner.hdr)}
			maps.Copy(forged.hdr, h)
			r := forged.call("POST", c.path, c.body)
			r.refused(t, fmt.Sprintf("cross-site POST %s %v", c.path, h), 403, "cross_origin")
		}
	}
	if n := keys(); n != 1 {
		t.Fatalf("cross-site registration added a passkey: %d", n)
	}
	wantNoGrant(t, s.owner, "after cross-site step-up")

	// GET never starts or finishes a ceremony: the POST-only routes do not answer it, and GET /api/auth/step-up only
	// lists the methods, whatever the query asks for.
	for _, path := range []string{"/api/auth/passkeys/register/begin", "/api/auth/passkeys/register/finish",
		"/api/auth/passkeys/login/begin", "/api/auth/passkeys/login/finish"} {
		if r := s.owner.call("GET", path+"?challengeId="+stepID, nil); r.code/100 != 4 || r.body["challengeId"] != nil {
			t.Errorf("GET %s = %d %s, want a refusal", path, r.code, r.raw)
		}
	}
	q := "/api/auth/step-up?method=passkey&scope=user_create:new&challengeId=" + stepID
	if r := s.owner.must(200, "GET", q, nil); r.body["methods"] == nil || r.body["options"] != nil || r.body["id"] != nil {
		t.Fatalf("GET step-up = %s, want only the methods", r.raw)
	}
	wantNoGrant(t, s.owner, "after GET step-up")
	if n := keys(); n != 1 {
		t.Fatalf("GET registration added a passkey: %d", n)
	}

	// The challenges refused above are still unspent: the same-origin finish works (so the refusal happened before
	// any handler), and the passkey sign-in sets only a Strict, HttpOnly session cookie.
	if r := s.owner.call("POST", "/api/auth/step-up", stepFinish); r.code != 200 {
		t.Fatalf("same-origin step-up finish = %d %s", r.code, r.raw)
	}
	browser := s.client(t)
	r := browser.must(200, "POST", "/api/auth/passkeys/login/finish", loginFinishBody)
	r.sessionCookie(t, "kd_session")
	same := s.client(t)
	same.host = secRPID
	maps.Copy(same.hdr, map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": secPublicURL})
	if r := same.call("POST", "/api/auth/passkeys/login/begin", map[string]string{}); r.code != 200 {
		t.Fatalf("same-origin login begin = %d %s", r.code, r.raw)
	}
}

// passkeyOwner is a served Control Plane behind a trusted proxy whose Owner has a passkey. Each replay test has its own
// server: passkey step-up attempts (begin and finish) are limited to 20 a minute per user.
func passkeyOwner(t *testing.T) (*secServer, *softKey) {
	t.Helper()
	s := startSecServer(t, true)
	key := newSoftKey(t)
	register(t, s.owner, key)
	return s, key
}

const probeScope = "user_create:new"

func probeFinish(c *secClient, id string, cred json.RawMessage) secResp {
	c.t.Helper()
	return stepUpFinish(c, probeScope, id, cred)
}

// AC (KIN-445): a passkey step-up refuses broken assertions — wrong origin (including the address actually used and
// the spoofed forwarded host), wrong RP ID hash, no user verification — and a counter that did not advance; a passkey
// that sign-in then flags as a suspected clone confirms nothing, whatever counter it shows. X-Forwarded-Host /
// X-Forwarded-Proto never move the RP ID of a step-up or a registration away from --public-url.
func TestStepUpPasskeyAssertionMatrixEndToEnd(t *testing.T) {
	t.Parallel()
	s, key := passkeyOwner(t)
	spoof := &secClient{t: t, base: s.base, c: s.owner.c, hdr: maps.Clone(s.owner.hdr)} // the Owner's session
	spoof.hdr["X-Forwarded-Host"], spoof.hdr["X-Forwarded-Proto"] = "evil.example", "https"
	if _, opts := stepUpBegin(t, spoof, probeScope); !strings.Contains(string(opts), `"rpId":"`+secRPID+`"`) {
		t.Fatalf("step-up RP ID followed forwarded headers: %s", opts)
	}
	if b := spoof.must(200, "POST", "/api/auth/passkeys/register/begin", map[string]string{}); !strings.Contains(b.raw, `"id":"`+secRPID+`"`) {
		t.Fatalf("registration RP ID followed forwarded headers: %s", b.raw)
	}

	for _, c := range []struct {
		name   string
		break_ func(k *softKey)
	}{
		{"wrong origin", func(k *softKey) { k.origin = "https://evil.example" }},
		{"origin of the address actually used", func(k *softKey) { k.origin = s.base }},
		{"wrong RP ID hash (the spoofed forwarded host)", func(k *softKey) { k.rpID = "evil.example" }},
		{"parent domain RP ID hash", func(k *softKey) { k.rpID = "example.com" }},
		{"no user verification", func(k *softKey) { k.flags &^= 0x04 }},
	} {
		id, opts := stepUpBegin(t, s.owner, probeScope)
		k := *key
		c.break_(&k)
		probeFinish(s.owner, id, k.assert(t, opts)).refused(t, c.name, 403, "passkey_invalid")
	}
	wantNoGrant(t, s.owner, "after broken assertions")

	// Counter that did not advance: refused, no grant.
	key.count = 10
	id, opts := stepUpBegin(t, s.owner, probeScope)
	s.owner.must(200, "POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": probeScope, "challengeId": id,
		"credential": key.assert(t, opts)})
	if r := stepUpProbe(s.owner); r.code != 201 { // uses the grant up
		t.Fatalf("create with grant = %d %s", r.code, r.raw)
	}
	id, opts = stepUpBegin(t, s.owner, probeScope)
	probeFinish(s.owner, id, key.assert(t, opts)).refused(t, "counter that did not advance", 403, "passkey_invalid")
	wantNoGrant(t, s.owner, "cloned counter")
	// A sign-in with that counter flags the passkey as a suspected clone; from then on it confirms nothing.
	browser := s.client(t)
	lid, lopts := loginBegin(t, browser)
	loginFinish(browser, lid, key.assert(t, lopts)).refused(t, "sign-in with a stale counter", 401, "passkey_invalid")
	if l := s.owner.must(200, "GET", "/api/auth/passkeys", nil); !strings.Contains(l.raw, `"suspectedClone":true`) {
		t.Fatalf("passkey not flagged: %s", l.raw)
	}
	key.count = 20
	id, opts = stepUpBegin(t, s.owner, probeScope)
	probeFinish(s.owner, id, key.assert(t, opts)).refused(t, "suspected clone", 403, "passkey_invalid")
	wantNoGrant(t, s.owner, "suspected clone")
}

// AC (KIN-445): a step-up challenge and its grant belong to one session and one use: another session of the same
// Owner can neither finish the challenge nor use the grant; a replayed assertion, a reused or unknown challenge and an
// old assertion for a new challenge grant nothing; a dangerous grant is used up by one action. Grants do not cross
// scopes or tiers: a sensitive grant opens no dangerous action, a dangerous one no sensitive action, and a sensitive
// grant of another family (approval) does not open autonomy.
func TestStepUpGrantReplayMatrixEndToEnd(t *testing.T) {
	t.Parallel()
	s, key := passkeyOwner(t)
	other := s.client(t)
	other.must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})

	id, opts := stepUpBegin(t, s.owner, probeScope)
	probeFinish(other, id, key.assert(t, opts)).refused(t, "challenge of another session", 403, "step_up_required")
	wantNoGrant(t, other, "foreign challenge")
	wantNoGrant(t, s.owner, "challenge finished by another session")

	id, opts = stepUpBegin(t, s.owner, probeScope)
	cred := key.assert(t, opts)
	s.owner.must(200, "POST", "/api/auth/step-up", map[string]any{"method": "passkey", "scope": probeScope, "challengeId": id, "credential": cred})
	probeFinish(s.owner, id, cred).refused(t, "replayed assertion", 403, "step_up_required")
	probeFinish(s.owner, "not-a-challenge", cred).refused(t, "unknown challenge", 403, "step_up_required")
	id2, _ := stepUpBegin(t, s.owner, probeScope)
	probeFinish(s.owner, id2, cred).refused(t, "old assertion for a new challenge", 403, "passkey_invalid")
	wantNoGrant(t, other, "grant of another session")
	if r := stepUpProbe(s.owner); r.code != 201 {
		t.Fatalf("create with grant = %d %s", r.code, r.raw)
	}
	wantNoGrant(t, s.owner, "used grant")

	project := s.owner.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"}).body["id"].(string)
	task := nestedID(t, s.owner.must(201, "POST", "/api/tasks", map[string]string{"projectId": project, "title": "T"}), "task")
	loosen := func(c *secClient) secResp {
		return c.call("PUT", "/api/tasks/"+task+"/autonomy", map[string]bool{"askMe": false})
	}
	if r := loosen(s.owner); r.code != 403 || r.body["scope"] != "autonomy_task:"+task || r.body["tier"] != "sensitive" {
		t.Fatalf("loosening without a grant = %d %s", r.code, r.raw)
	}
	password := func(c *secClient, scope string) {
		c.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "password", "scope": scope, "password": secOwnerPass})
	}
	password(other, probeScope)          // dangerous
	password(other, "approval:"+project) // sensitive, another family
	if r := loosen(other); r.code != 403 || r.body["error"] != "step_up_required" {
		t.Fatalf("a dangerous or another family's grant opened autonomy: %d %s", r.code, r.raw)
	}
	password(s.owner, "autonomy:"+project) // sensitive, the autonomy family
	wantNoGrant(t, s.owner, "sensitive grant for a dangerous action")
	if r := loosen(s.owner); r.code/100 != 2 {
		t.Fatalf("the autonomy family's grant did not cover task autonomy: %d %s", r.code, r.raw)
	}
}
