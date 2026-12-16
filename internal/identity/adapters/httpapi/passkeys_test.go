package httpapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/passkeys"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

const (
	pkOrigin = "https://kindev.example.com"
	pkPass   = "correct horse battery"
)

// authenticator is a software passkey: it answers navigator.credentials.create() like a platform authenticator
// with "none" attestation and an ES256 key. Fields let a test break one thing at a time.
type authenticator struct {
	key    *ecdsa.PrivateKey
	credID []byte
	aaguid []byte
	origin string // clientDataJSON origin
	rpID   string // whose SHA-256 goes into authenticatorData
	flags  byte
	handle []byte // user handle from the creation options (returned in assertions, as discoverable sign-in needs)
	count  uint32 // signature counter put into assertions (0 = an authenticator that does not count)
}

func newAuthenticator(t *testing.T) *authenticator {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	_, _ = rand.Read(id)
	return &authenticator{key: k, credID: id, aaguid: bytes.Repeat([]byte{0xAD}, 16), origin: pkOrigin,
		rpID: "kindev.example.com", flags: 0x01 | 0x04 | 0x08 | 0x10 | 0x40} // UP, UV, BE, BS, AT
}

var b64 = base64.RawURLEncoding

// create answers the creation options from register/begin with a PublicKeyCredential JSON.
func (a *authenticator) create(t *testing.T, options json.RawMessage) json.RawMessage {
	t.Helper()
	var opts struct {
		PublicKey struct {
			Challenge string `json:"challenge"`
			User      struct {
				ID string `json:"id"`
			} `json:"user"`
		} `json:"publicKey"`
	}
	if err := json.Unmarshal(options, &opts); err != nil || opts.PublicKey.Challenge == "" {
		t.Fatalf("options %s: %v", options, err)
	}
	a.handle, _ = b64.DecodeString(opts.PublicKey.User.ID)
	clientData, _ := json.Marshal(map[string]any{"type": "webauthn.create", "challenge": opts.PublicKey.Challenge,
		"origin": a.origin, "crossOrigin": false})
	x, y := a.key.X.FillBytes(make([]byte, 32)), a.key.Y.FillBytes(make([]byte, 32))
	cose, err := webauthncbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	if err != nil {
		t.Fatal(err)
	}
	rpHash := sha256.Sum256([]byte(a.rpID))
	var auth bytes.Buffer
	auth.Write(rpHash[:])
	auth.WriteByte(a.flags)
	_ = binary.Write(&auth, binary.BigEndian, uint32(0))
	auth.Write(a.aaguid)
	_ = binary.Write(&auth, binary.BigEndian, uint16(len(a.credID)))
	auth.Write(a.credID)
	auth.Write(cose)
	att, err := webauthncbor.Marshal(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": auth.Bytes()})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credID), "rawId": b64.EncodeToString(a.credID), "type": "public-key",
		"authenticatorAttachment": "platform", "clientExtensionResults": map[string]any{},
		"response": map[string]any{"clientDataJSON": b64.EncodeToString(clientData),
			"attestationObject": b64.EncodeToString(att), "transports": []string{"internal", "hybrid"}},
	})
	return out
}

// assert answers request options from a passkey step-up (or sign-in) begin with a PublicKeyCredential JSON signed
// by this authenticator's key over authenticatorData || SHA-256(clientDataJSON).
func (a *authenticator) assert(t *testing.T, options json.RawMessage) json.RawMessage {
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
	signed := sha256.Sum256(append(auth.Bytes(), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, signed[:])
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

type pkEnv struct {
	h      http.Handler
	db     *sql.DB
	clock  *clock
	users  *sqlite.UserRepository
	guard  *refuseGuard
	outbox *memOutbox
	// KIN-443: passkey-only accounts and Owner recovery with a passkey share this stack.
	recovery *app.RecoveryService
	stepUp   *app.StepUpService
}

// refuseGuard wraps KIN-149's real guard; refuse forces a refusal to test the hook itself.
type refuseGuard struct {
	inner  *app.SignInGuard
	refuse bool
}

func (g *refuseGuard) CheckRemoval(ctx context.Context, userID string, k domain.SignInMethod) error {
	if g.refuse {
		return domain.ErrLastSignInMethod
	}
	return g.inner.CheckRemoval(ctx, userID, k)
}

func passkeyStack(t *testing.T, publicURL string) *pkEnv {
	t.Helper()
	return passkeyStackWith(t, publicURL, 1000)
}

// passkeyStackWith uses loginBurst for the per-address sign-in limiter shared by password and passkey sign-in.
func passkeyStackWith(t *testing.T, publicURL string, loginBurst int) *pkEnv {
	t.Helper()
	d := dbtest.Open(t)
	hasher := password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 4})
	users := sqlite.NewUserRepository(d)
	sessions := sqlite.NewSessionRepository(d)
	hash, _ := hasher.Hash(t.Context(), pkPass)
	for _, u := range []domain.User{
		{ID: "u-alice", Login: "alice", PasswordHash: hash, Role: domain.RoleUser, CreatedAt: time.Now()},
		{ID: "u-bob", Login: "bob", PasswordHash: hash, Role: domain.RoleUser, CreatedAt: time.Now()},
	} {
		if err := users.Create(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	rp, err := domain.NewRelyingParty(publicURL)
	if err != nil {
		t.Fatal(err)
	}
	pkRepo := sqlite.NewPasskeyRepository(d)
	e := &pkEnv{db: d, clock: newClock(), users: users, outbox: &memOutbox{}, guard: &refuseGuard{inner: &app.SignInGuard{Users: users,
		Telegram: sqlite.NewTelegramRepository(d), Passkeys: pkRepo}}}
	audit := &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}
	tx := db.Transactor{DB: d}
	lim := func() *ratelimit.Limiter {
		return ratelimit.New(ratelimit.Config{Burst: 1000, Every: time.Minute, MaxKeys: 100}, time.Now)
	}
	ipLimiter := ratelimit.New(ratelimit.Config{Burst: loginBurst, Every: time.Minute, MaxKeys: 100}, time.Now)
	authn := &AuthHandler{
		Service: &app.AuthService{Users: users, Sessions: sessions, Passwords: hasher, Now: e.clock.Now, Rand: rand.Reader,
			Tx: tx, Audit: audit},
		IPLimiter: ipLimiter, LoginLimiter: lim(),
	}
	svc := &app.PasskeyService{Repo: pkRepo, Ceremony: passkeys.Ceremony{}, Users: users,
		Sessions: sessions, Passwords: hasher, Guard: e.guard, Tx: tx, Audit: audit, Outbox: e.outbox, Now: e.clock.Now,
		Rand: rand.Reader, NewID: rand.Text}
	mux := http.NewServeMux()
	authn.Register(mux)
	pk := &PasskeysHandler{Service: svc, RP: rp, Limiter: lim(), LoginLimiter: ipLimiter,
		Logger: slog.New(slog.DiscardHandler)}
	pk.Register(mux)
	(&MethodsHandler{Passkeys: pk}).Register(mux)
	// Step-up with passkeys (KIN-152) guards a test action, as the runner terminal does.
	stepUp := &StepUpHandler{
		Service: &app.StepUpService{Repo: sqlite.NewStepUpRepository(d), Users: users, Passwords: hasher, Passkeys: pkRepo,
			Assertions: passkeys.Ceremony{}, Tx: tx, Audit: audit, Now: e.clock.Now, Rand: rand.Reader},
		RP: rp, IPLimiter: lim(), LoginLimiter: lim(), TelegramLimiter: lim(), PasskeyLimiter: lim(),
	}
	svc.StepUp = stepUp.Service                      // KIN-171: a step-up grant re-authenticates a passkey registration
	svc.GrantRevoker = sqlite.NewStepUpRepository(d) // KIN-440: a passkey removal revokes the user's grants
	pk.StepUp = stepUp                               // KIN-177: answers step_up_required for a Mini App passkey removal
	stepUp.Register(mux)
	// KIN-176: the sessions list shares this stack (Mini App sessions, step-up).
	(&SessionsHandler{Service: &app.SessionsService{Sessions: sessions, Users: users, StepUp: stepUp.Service, Tx: tx,
		Audit: audit, Now: e.clock.Now}, StepUp: stepUp}).Register(mux)
	mux.Handle("/api/test/danger/{id}", stepUp.RequireStepUp(func(r *http.Request) string { return "terminal:" + r.PathValue("id") },
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })))
	// KIN-443: password removal and re-enabling (step-up account:password), and recovery with a passkey.
	e.stepUp = stepUp.Service
	accounts := &app.AccountsService{Accounts: users, Sessions: sessions, Hasher: hasher, Rand: rand.Reader, Now: e.clock.Now,
		NewID: rand.Text, Tx: tx, Audit: audit, Guard: e.guard.inner, StepUp: stepUp.Service,
		GrantRevoker: sqlite.NewStepUpRepository(d)}
	(&AccountsHandler{Service: accounts, Limiter: lim(), Logger: slog.New(slog.DiscardHandler), StepUp: stepUp}).Register(mux)
	e.recovery = &app.RecoveryService{Recoveries: sqlite.NewRecoveryRepository(d), Accounts: users, Sessions: sessions,
		Hasher: hasher, Passkeys: recoveryPasskeyStore{pkRepo}, StepUp: sqlite.NewStepUpRepository(d),
		Telegram: sqlite.NewTelegramRepository(d), Tx: tx, Audit: audit, Rand: rand.Reader, Now: e.clock.Now,
		NewID: rand.Text, Enrolment: svc}
	(&RecoveryHandler{Service: e.recovery, Limiter: lim(), RP: rp}).Register(mux)
	e.h = authn.Middleware(mux)
	return e
}

// recoveryPasskeyStore gives Owner recovery the real passkey store (as cmd/ai-platform does).
type recoveryPasskeyStore struct{ repo *sqlite.PasskeyRepository }

func (r recoveryPasskeyStore) ListByUser(ctx context.Context, userID string) ([]app.PasskeyInfo, error) {
	keys, err := r.repo.ListByUser(ctx, userID)
	out := make([]app.PasskeyInfo, 0, len(keys))
	for _, k := range keys {
		out = append(out, app.PasskeyInfo{ID: k.ID, Name: string(k.Name), CreatedAt: k.CreatedAt})
	}
	return out, err
}

func (r recoveryPasskeyStore) DeleteByUser(ctx context.Context, userID string) (int, error) {
	return r.repo.DeleteByUser(ctx, userID)
}

func (e *pkEnv) call(t *testing.T, method, target, cookie string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var s string
	if body != nil {
		b, _ := json.Marshal(body)
		s = string(b)
	}
	return doCall(t, e.h, call{method: method, target: target, cookie: cookie, body: s})
}

// begin starts a registration and returns the challenge id and options.
func (e *pkEnv) begin(t *testing.T, cookie string, body any) (string, json.RawMessage) {
	t.Helper()
	rec := e.call(t, "POST", "/api/auth/passkeys/register/begin", cookie, body)
	if rec.Code != 200 {
		t.Fatalf("begin = %d %s", rec.Code, rec.Body)
	}
	var out RegisterBeginResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.ChallengeID, out.Options
}

func (e *pkEnv) finish(t *testing.T, cookie, challengeID, name string, cred json.RawMessage) *httptest.ResponseRecorder {
	t.Helper()
	return e.call(t, "POST", "/api/auth/passkeys/register/finish", cookie,
		RegisterFinishRequest{ChallengeID: challengeID, Name: name, Credential: cred})
}

// register runs a full registration with a new authenticator and returns the passkey's API id.
func (e *pkEnv) register(t *testing.T, cookie, name string) string {
	t.Helper()
	return e.registerWith(t, cookie, name, newAuthenticator(t))
}

func (e *pkEnv) list(t *testing.T, cookie string) PasskeyList {
	t.Helper()
	rec := e.call(t, "GET", "/api/auth/passkeys", cookie, nil)
	if rec.Code != 200 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	var l PasskeyList
	_ = json.Unmarshal(rec.Body.Bytes(), &l)
	return l
}

func auditKinds(t *testing.T, d *sql.DB) []string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), "SELECT kind, details FROM audit_events WHERE kind LIKE 'auth.passkey_%' ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k, details string
		_ = rows.Scan(&k, &details)
		if strings.Contains(details, "publicKey") || strings.Contains(details, "credential") {
			t.Errorf("audit details carry key material: %s", details)
		}
		out = append(out, k+" "+details)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPasskeyRegisterListRenameRevoke(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	auth := newAuthenticator(t)
	id, opts := e.begin(t, alice, map[string]string{})
	var o struct {
		PublicKey struct {
			RP struct {
				ID string `json:"id"`
			} `json:"rp"`
			User struct {
				ID string `json:"id"`
			} `json:"user"`
			Challenge   string `json:"challenge"`
			Attestation string `json:"attestation"`
			Selection   struct {
				ResidentKey      string `json:"residentKey"`
				UserVerification string `json:"userVerification"`
			} `json:"authenticatorSelection"`
			Params []struct {
				Alg int `json:"alg"`
			} `json:"pubKeyCredParams"`
		} `json:"publicKey"`
	}
	_ = json.Unmarshal(opts, &o)
	pk := o.PublicKey
	handle, _ := b64.DecodeString(pk.User.ID)
	challenge, _ := b64.DecodeString(pk.Challenge)
	if pk.RP.ID != "kindev.example.com" || len(handle) != 64 || bytes.Contains(handle, []byte("alice")) ||
		len(challenge) != 32 || pk.Attestation != "none" || pk.Selection.ResidentKey != "required" ||
		pk.Selection.UserVerification != "required" || len(pk.Params) != 3 ||
		pk.Params[0].Alg != -7 || pk.Params[1].Alg != -8 || pk.Params[2].Alg != -257 {
		t.Fatalf("creation options = %s", opts)
	}
	if strings.Contains(id, pk.Challenge) {
		t.Fatal("the challenge id must be opaque")
	}
	rec := e.finish(t, alice, id, "  MacBook  ", auth.create(t, opts))
	if rec.Code != 201 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	created := decode(t, rec)
	pkID := created["id"].(string)
	if created["name"] != "MacBook" || created["aaguid"] != "adadadad-adad-adad-adad-adadadadadad" || created["backedUp"] != true {
		t.Fatalf("created = %v", created)
	}

	l := e.list(t, alice)
	if len(l.Passkeys) != 1 || l.Passkeys[0].ID != pkID || !l.Available || l.Max != 10 {
		t.Fatalf("list = %+v", l)
	}
	// excludeCredentials names the registered authenticator so it is not registered twice.
	_, opts2 := e.begin(t, alice, map[string]string{})
	if !strings.Contains(string(opts2), b64.EncodeToString(auth.credID)) {
		t.Fatalf("excludeCredentials misses the registered credential: %s", opts2)
	}

	rec = e.call(t, "PATCH", "/api/auth/passkeys/"+pkID, alice, map[string]string{"name": "Work laptop"})
	if rec.Code != 200 || decode(t, rec)["name"] != "Work laptop" {
		t.Fatalf("rename = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.call(t, "PATCH", "/api/auth/passkeys/"+pkID, alice, map[string]string{"name": strings.Repeat("x", 65)}),
		422, "validation")
	wantError(t, e.call(t, "PATCH", "/api/auth/passkeys/"+pkID, alice, map[string]string{"name": " "}), 422, "validation")

	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+pkID, alice, nil); rec.Code != 204 {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if l := e.list(t, alice); len(l.Passkeys) != 0 {
		t.Fatalf("after revoke = %+v", l)
	}
	events := auditKinds(t, e.db)
	if len(events) != 3 || !strings.HasPrefix(events[0], "auth.passkey_registered") ||
		!strings.Contains(events[0], "adadadad-adad") || !strings.Contains(events[0], "MacBook") ||
		!strings.HasPrefix(events[1], "auth.passkey_renamed") || !strings.HasPrefix(events[2], "auth.passkey_revoked") {
		t.Fatalf("audit = %v", events)
	}
}

func TestPasskeyRegistrationRejectsWrongOriginAndRPID(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	for name, breakIt := range map[string]func(a *authenticator){
		"wrong origin":       func(a *authenticator) { a.origin = "https://evil.example.org" },
		"subdomain origin":   func(a *authenticator) { a.origin = "https://x.kindev.example.com" },
		"wrong RP ID hash":   func(a *authenticator) { a.rpID = "evil.example.org" },
		"no user verified":   func(a *authenticator) { a.flags &^= 0x04 },
		"no user present":    func(a *authenticator) { a.flags &^= 0x01 },
		"backup state alone": func(a *authenticator) { a.flags &^= 0x08 },
	} {
		a := newAuthenticator(t)
		breakIt(a)
		id, opts := e.begin(t, alice, map[string]string{})
		rec := e.finish(t, alice, id, "x", a.create(t, opts))
		if rec.Code != 400 || decode(t, rec)["error"] != "passkey_invalid" {
			t.Errorf("%s: %d %s, want 400 passkey_invalid", name, rec.Code, rec.Body)
		}
	}
	if l := e.list(t, alice); len(l.Passkeys) != 0 {
		t.Fatalf("stored after failures: %+v", l)
	}
}

func TestPasskeyChallengeReplayExpiryAndBinding(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)

	// Replay: a second finish with the same challenge fails even with a fresh authenticator.
	id, opts := e.begin(t, alice, map[string]string{})
	if rec := e.finish(t, alice, id, "a", newAuthenticator(t).create(t, opts)); rec.Code != 201 {
		t.Fatalf("first finish = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.finish(t, alice, id, "b", newAuthenticator(t).create(t, opts)), 400, "challenge_invalid")

	// A failed verification still uses up the challenge.
	id, opts = e.begin(t, alice, map[string]string{})
	bad := newAuthenticator(t)
	bad.origin = "https://evil.example.org"
	wantError(t, e.finish(t, alice, id, "c", bad.create(t, opts)), 400, "passkey_invalid")
	wantError(t, e.finish(t, alice, id, "c", newAuthenticator(t).create(t, opts)), 400, "challenge_invalid")

	// Foreign session: another session of the same user, and another user, cannot finish it.
	id, opts = e.begin(t, alice, map[string]string{})
	cred := newAuthenticator(t).create(t, opts)
	bob, _ := login(t, e.h, "bob", pkPass)
	wantError(t, e.finish(t, bob, id, "d", cred), 400, "challenge_invalid")
	alice2, _ := login(t, e.h, "alice", pkPass) // a new login revokes nothing here: no cookie was sent
	wantError(t, e.finish(t, alice2, id, "d", cred), 400, "challenge_invalid")

	// Expired after 5 minutes.
	id, opts = e.begin(t, alice2, map[string]string{})
	e.clock.add(domain.RegisterChallengeTTL + time.Second)
	wantError(t, e.finish(t, alice2, id, "e", newAuthenticator(t).create(t, opts)), 400, "challenge_invalid")
	wantError(t, e.finish(t, alice2, "not-a-challenge", "e", cred), 400, "challenge_invalid")
}

func TestPasskeyDuplicateCredential(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	bob, _ := login(t, e.h, "bob", pkPass)
	a := newAuthenticator(t)
	id, opts := e.begin(t, alice, map[string]string{})
	if rec := e.finish(t, alice, id, "a", a.create(t, opts)); rec.Code != 201 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	id, opts = e.begin(t, alice, map[string]string{})
	wantError(t, e.finish(t, alice, id, "again", a.create(t, opts)), 409, "passkey_exists")
	id, opts = e.begin(t, bob, map[string]string{})
	wantError(t, e.finish(t, bob, id, "stolen", a.create(t, opts)), 409, "passkey_exists")
}

func TestPasskeyOtherUsersCredentialIsNotFound(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	bob, _ := login(t, e.h, "bob", pkPass)
	pkID := e.register(t, alice, "alice key")
	wantError(t, e.call(t, "PATCH", "/api/auth/passkeys/"+pkID, bob, map[string]string{"name": "mine"}), 404, "passkey_not_found")
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+pkID, bob, nil), 404, "passkey_not_found")
	if l := e.list(t, bob); len(l.Passkeys) != 0 {
		t.Fatalf("bob sees %+v", l)
	}
	if l := e.list(t, alice); len(l.Passkeys) != 1 || l.Passkeys[0].Name != "alice key" {
		t.Fatalf("alice's passkey changed: %+v", l)
	}
	wantError(t, e.call(t, "GET", "/api/auth/passkeys", "", nil), 401, "unauthenticated")
}

func TestPasskeyLimitTen(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	for i := range domain.MaxPasskeysPerUser {
		e.register(t, alice, "key "+string(rune('a'+i)))
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 409, "passkey_limit")
}

func TestPasskeyLimitIsRecheckedAtFinish(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	for i := range domain.MaxPasskeysPerUser - 1 {
		e.register(t, alice, "key "+string(rune('a'+i)))
	}
	// Two ceremonies started at 9 passkeys: only one may complete.
	id1, opts1 := e.begin(t, alice, map[string]string{})
	id2, opts2 := e.begin(t, alice, map[string]string{})
	if rec := e.finish(t, alice, id1, "tenth", newAuthenticator(t).create(t, opts1)); rec.Code != 201 {
		t.Fatalf("tenth = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.finish(t, alice, id2, "eleventh", newAuthenticator(t).create(t, opts2)), 409, "passkey_limit")
}

func TestPasskeyRegistrationNeedsRecentSignInOrPassword(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	e.clock.add(domain.RecentSignInWindow + time.Minute)
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{"password": "wrong password!"}),
		403, "reauth_failed")
	if id, _ := e.begin(t, alice, map[string]string{"password": pkPass}); id == "" {
		t.Fatal("password re-entry must allow registration")
	}
	// An account without a password re-authenticates by signing in again (passwordless accounts are allowed).
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{"password": pkPass}),
		403, "reauth_failed")
}

func TestPasskeyRegistrationAcceptsAStepUpGrant(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	e.clock.add(domain.RecentSignInWindow + time.Minute) // the session is no longer fresh
	stepUp := func(scope string) {
		t.Helper()
		rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "password", "scope": scope, "password": pkPass})
		if rec.Code != 200 {
			t.Fatalf("step-up %s = %d %s", scope, rec.Code, rec.Body)
		}
	}
	rec := e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{})
	wantError(t, rec, 403, "reauth_required")
	if decode(t, rec)["scope"] != app.ScopePasskeyRegister {
		t.Fatalf("reauth_required must name the step-up scope: %s", rec.Body)
	}
	stepuptest.Covers(t, "POST /api/auth/passkeys/register/begin", "passkey:register")

	// A grant for another action does not count, and stays usable for that action.
	stepUp("terminal:r1")
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")
	if c := e.danger(t, alice, "r1"); c != http.StatusNoContent {
		t.Fatalf("terminal grant consumed by registration: %d", c)
	}

	// A fresh grant for passkey registration re-authenticates once.
	stepUp(app.ScopePasskeyRegister)
	id, opts := e.begin(t, alice, map[string]string{})
	if rec := e.finish(t, alice, id, "via step-up", newAuthenticator(t).create(t, opts)); rec.Code != 201 {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")

	// An expired grant does not.
	stepUp(app.ScopePasskeyRegister)
	e.clock.add(domain.StepUpGrantTTL)
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")

	// Another session's grant does not either.
	other, _ := login(t, e.h, "alice", pkPass)
	if rec := e.call(t, "POST", "/api/auth/step-up", other, map[string]string{"method": "password", "scope": app.ScopePasskeyRegister,
		"password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d", rec.Code)
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")
}

func TestPasskeyLimitDoesNotUseUpTheStepUpGrant(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	for i := range domain.MaxPasskeysPerUser {
		e.register(t, alice, "key "+string(rune('a'+i)))
	}
	e.clock.add(domain.RecentSignInWindow + time.Minute)
	if rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "password", "scope": app.ScopePasskeyRegister,
		"password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d", rec.Code)
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 409, "passkey_limit")
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants WHERE used_at IS NULL"); n != 1 {
		t.Fatalf("unused grants = %d: the grant must still be usable after the refused attempt", n)
	}
	// Removing a passkey revokes the user's grants (KIN-440), so the next registration asks for a fresh step-up.
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+e.list(t, alice).Passkeys[0].ID, alice, nil); rec.Code != 204 {
		t.Fatalf("revoke = %d", rec.Code)
	}
	wantError(t, e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{}), 403, "reauth_required")
	if rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "password", "scope": app.ScopePasskeyRegister,
		"password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d", rec.Code)
	}
	if id, _ := e.begin(t, alice, map[string]string{}); id == "" {
		t.Fatal("a fresh grant must allow the registration")
	}
}

func TestPasskeyRevokeHonoursLastSignInMethodGuard(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	pkID := e.register(t, alice, "only key")
	e.guard.refuse = true
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+pkID, alice, nil), 409, "last_sign_in_method")
	if l := e.list(t, alice); len(l.Passkeys) != 1 {
		t.Fatalf("passkey removed despite the guard: %+v", l)
	}
}

// A passwordless account cannot revoke its last passkey, but can once it has another way to sign in.
func TestPasskeyRevokeKeepsTheLastSignInMethod(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	first := e.register(t, alice, "first")
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET password_hash = '' WHERE id = 'u-alice'"); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+first, alice, nil), 409, "last_sign_in_method")
	second := e.register(t, alice, "second") // the session is still recent
	// KIN-443: a passkey-only account keeps at least two passkeys.
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+first, alice, nil), 409, "passkey_only_needs_two")
	e.register(t, alice, "third")
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+first, alice, nil); rec.Code != 204 {
		t.Fatalf("revoke with two more passkeys = %d %s", rec.Code, rec.Body)
	}
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+second, alice, nil), 409, "passkey_only_needs_two")
	if l := e.list(t, alice); len(l.Passkeys) != 2 {
		t.Fatalf("passkeys = %+v, want two left", l)
	}
}

func TestPasskeysKeptWhenUserDisabled(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	e.register(t, alice, "key")
	if err := e.users.SetDisabled(t.Context(), "u-alice", true); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.db.QueryRowContext(t.Context(), "SELECT count(*) FROM webauthn_credentials WHERE user_id = 'u-alice'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("passkeys after disabling = %d, %v", n, err)
	}
	// A disabled user has no session, so cannot manage (or later use) them.
	wantError(t, e.call(t, "GET", "/api/auth/passkeys", alice, nil), 401, "unauthenticated")
}

func TestPasskeysWithoutPublicURL(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, "")
	alice, _ := login(t, e.h, "alice", pkPass)
	// httptest requests come from 192.0.2.1 to example.com: not a localhost page.
	rec := e.call(t, "POST", "/api/auth/passkeys/register/begin", alice, map[string]string{})
	wantError(t, rec, 409, "passkeys_unavailable")
	if decode(t, rec)["reason"] != domain.PasskeyUnavailableNoPublicURL {
		t.Fatalf("reason = %s", rec.Body)
	}
	if l := e.list(t, alice); l.Available || l.UnavailableReason != domain.PasskeyUnavailableNoPublicURL {
		t.Fatalf("list = %+v", l)
	}
	// A forged Host does not help a remote client.
	rec = doCall(t, e.h, call{method: "POST", target: "http://localhost:8080/api/auth/passkeys/register/begin", cookie: alice, body: "{}"})
	wantError(t, rec, 409, "passkeys_unavailable")

	// http://localhost from this host works, with RP ID localhost and that exact origin.
	rec = doCall(t, e.h, call{method: "POST", target: "http://localhost:8247/api/auth/passkeys/register/begin", cookie: alice,
		body: "{}", remote: "127.0.0.1:50000"})
	if rec.Code != 200 {
		t.Fatalf("localhost begin = %d %s", rec.Code, rec.Body)
	}
	var out RegisterBeginResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	a := newAuthenticator(t)
	a.origin, a.rpID = "http://localhost:8247", "localhost"
	body, _ := json.Marshal(RegisterFinishRequest{ChallengeID: out.ChallengeID, Name: "local", Credential: a.create(t, out.Options)})
	rec = doCall(t, e.h, call{method: "POST", target: "http://localhost:8247/api/auth/passkeys/register/finish", cookie: alice,
		body: string(body), remote: "127.0.0.1:50000"})
	if rec.Code != 201 {
		t.Fatalf("localhost finish = %d %s", rec.Code, rec.Body)
	}
	// 127.0.0.1 is no valid RP ID: the reason tells the user to open localhost instead.
	rec = doCall(t, e.h, call{method: "POST", target: "http://127.0.0.1:8247/api/auth/passkeys/register/begin", cookie: alice,
		body: "{}", remote: "127.0.0.1:50000"})
	wantError(t, rec, 409, "passkeys_unavailable")
	if decode(t, rec)["reason"] != domain.PasskeyUnavailableIPHost {
		t.Fatalf("reason = %s", rec.Body)
	}
}

func TestPasskeyRPIgnoresHostAndForwardedHeaders(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	rec := doCall(t, e.h, call{method: "POST", target: "http://evil.example.org/api/auth/passkeys/register/begin", cookie: alice,
		body: "{}", headers: map[string]string{"X-Forwarded-Host": "evil.example.org", "X-Forwarded-Proto": "https"}})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"kindev.example.com"`) || strings.Contains(rec.Body.String(), "evil") {
		t.Fatalf("begin = %d %s", rec.Code, rec.Body)
	}
}

// miniAppSession opens a Telegram Mini App session (via=telegram, as initData sign-in does) for userID.
func (e *pkEnv) miniAppSession(t *testing.T, userID string) string {
	t.Helper()
	token, s, err := domain.NewSession(rand.Reader, userID, e.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.Via = domain.ViaTelegram
	if err := sqlite.NewSessionRepository(e.db).Create(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	return token
}

// KIN-177: a Mini App session (Telegram on a phone, possibly borrowed or left open) removes a passkey only with a
// fresh step-up grant for passkey:revoke, used up by the removal. Website sessions remove passkeys as before.
func TestPasskeyRevokeFromMiniAppNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	first, second := e.register(t, alice, "laptop"), e.register(t, alice, "phone")
	mini := e.miniAppSession(t, "u-alice")

	rec := e.call(t, "DELETE", "/api/auth/passkeys/"+first, mini, nil)
	wantError(t, rec, 403, "step_up_required")
	if decode(t, rec)["scope"] != app.ScopePasskeyRevoke {
		t.Fatalf("step_up_required must name the scope: %s", rec.Body)
	}
	stepuptest.Covers(t, "DELETE /api/auth/passkeys/{id}", "passkey:revoke")
	// A grant for another action does not count.
	stepUp := func(scope string) {
		t.Helper()
		if rec := e.call(t, "POST", "/api/auth/step-up", mini, map[string]string{"method": "password", "scope": scope,
			"password": pkPass}); rec.Code != 200 {
			t.Fatalf("step-up %s = %d %s", scope, rec.Code, rec.Body)
		}
	}
	stepUp("terminal:r1")
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+first, mini, nil), 403, "step_up_required")
	stepUp(app.ScopePasskeyRevoke)
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+first, mini, nil); rec.Code != 204 {
		t.Fatalf("revoke with a grant = %d %s", rec.Code, rec.Body)
	}
	// The grant is used up.
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+second, mini, nil), 403, "step_up_required")
	if l := e.list(t, alice); len(l.Passkeys) != 1 {
		t.Fatalf("passkeys = %+v", l)
	}
	// Positive control: the website session needs no step-up.
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+second, alice, nil); rec.Code != 204 {
		t.Fatalf("website revoke = %d %s", rec.Code, rec.Body)
	}
}

// KIN-177: a refused removal (last sign-in method) does not use up the Mini App session's step-up grant.
func TestPasskeyRevokeFromMiniAppKeepsGrantWhenGuardRefuses(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	pk := e.register(t, alice, "laptop")
	mini := e.miniAppSession(t, "u-alice")
	if rec := e.call(t, "POST", "/api/auth/step-up", mini, map[string]string{"method": "password",
		"scope": app.ScopePasskeyRevoke, "password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d %s", rec.Code, rec.Body)
	}
	e.guard.refuse = true
	wantError(t, e.call(t, "DELETE", "/api/auth/passkeys/"+pk, mini, nil), 409, "last_sign_in_method")
	e.guard.refuse = false
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+pk, mini, nil); rec.Code != 204 {
		t.Fatalf("revoke after refusal = %d %s", rec.Code, rec.Body)
	}
}

// KIN-440: removing a passkey revokes the user's step-up grants, including a reusable sensitive one.
func TestPasskeyRevokeRevokesStepUpGrants(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	pk := e.register(t, alice, "laptop")
	if rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "password",
		"scope": "autonomy:p1", "password": pkPass}); rec.Code != 200 {
		t.Fatalf("step-up = %d %s", rec.Code, rec.Body)
	}
	if rec := e.call(t, "DELETE", "/api/auth/passkeys/"+pk, alice, nil); rec.Code != 204 {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if n := countRows(t, e.db, "SELECT COUNT(*) FROM step_up_grants WHERE user_id = 'u-alice'"); n != 0 {
		t.Fatalf("%d grants survived the passkey removal", n)
	}
}
