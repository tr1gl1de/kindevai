package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

type recClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *recClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *recClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type memOutbox struct {
	mu   sync.Mutex
	msgs []messaging.Message
}

func (o *memOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.msgs = append(o.msgs, m)
	return nil
}

// fakePasskeys stands in for the KIN-147 credential store.
type fakePasskeys struct {
	mu   sync.Mutex
	keys map[string][]app.PasskeyInfo
}

func (f *fakePasskeys) ListByUser(_ context.Context, userID string) ([]app.PasskeyInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]app.PasskeyInfo{}, f.keys[userID]...), nil
}

func (f *fakePasskeys) DeleteByUser(_ context.Context, userID string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.keys[userID])
	delete(f.keys, userID)
	return n, nil
}

type fakeStepUp struct {
	mu      sync.Mutex
	revoked []string
}

func (f *fakeStepUp) RevokeByUser(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, userID)
	return nil
}

type recoveryEnv struct {
	h        http.Handler
	db       *sql.DB
	svc      *app.RecoveryService
	clock    *recClock
	outbox   *memOutbox
	passkeys *fakePasskeys
	stepUp   *fakeStepUp
	telegram *sqlite.TelegramRepository
}

func recoveryStack(t *testing.T, burst int) recoveryEnv {
	t.Helper()
	d := dbtest.Open(t)
	hasher := password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 4})
	users := sqlite.NewUserRepository(d)
	sessions := sqlite.NewSessionRepository(d)
	hash, _ := hasher.Hash(t.Context(), "correct horse battery")
	for _, u := range []domain.User{
		{ID: "u-owner", Login: "owner", PasswordHash: hash, Role: domain.RoleOwner, CreatedAt: time.Now()},
		{ID: "u-alice", Login: "alice", PasswordHash: hash, Role: domain.RoleUser, CreatedAt: time.Now()},
	} {
		if err := users.Create(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	clock := &recClock{now: time.Now()}
	audit := &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}
	e := recoveryEnv{db: d, clock: clock, outbox: &memOutbox{}, stepUp: &fakeStepUp{}, telegram: sqlite.NewTelegramRepository(d),
		passkeys: &fakePasskeys{keys: map[string][]app.PasskeyInfo{"u-owner": {{ID: "pk1", Name: "Laptop", CreatedAt: time.Now()}}}}}
	e.svc = &app.RecoveryService{Recoveries: sqlite.NewRecoveryRepository(d), Accounts: users, Sessions: sessions,
		Hasher: hasher, Passkeys: e.passkeys, StepUp: e.stepUp, Telegram: e.telegram, Outbox: e.outbox, Tx: db.Transactor{DB: d}, Audit: audit,
		Rand: rand.Reader, Now: clock.Now, NewID: rand.Text}
	lim := func(b int) *ratelimit.Limiter {
		return ratelimit.New(ratelimit.Config{Burst: b, Every: time.Minute, MaxKeys: 100}, time.Now)
	}
	authn := &AuthHandler{Service: &app.AuthService{Users: users, Sessions: sessions, Passwords: hasher, Tx: db.Transactor{DB: d},
		Audit: audit, Now: time.Now, Rand: rand.Reader}, IPLimiter: lim(100), LoginLimiter: lim(100)}
	mux := http.NewServeMux()
	authn.Register(mux)
	(&RecoveryHandler{Service: e.svc, Limiter: lim(burst), Logger: slog.New(slog.DiscardHandler)}).Register(mux)
	e.h = authn.Middleware(mux)
	return e
}

func (e recoveryEnv) issue(t *testing.T) string {
	t.Helper()
	tok, _, u, err := e.svc.Issue(t.Context(), "")
	if err != nil || u.ID != "u-owner" {
		t.Fatalf("Issue = %v %v", u, err)
	}
	return tok
}

func (e recoveryEnv) complete(t *testing.T, tok, pw string, revoke bool) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"token":"` + tok + `","password":"` + pw + `","keepPasskeys":` + map[bool]string{true: "false", false: "true"}[revoke] + `}`
	return doCall(t, e.h, call{method: "POST", target: "/api/auth/recover", body: body})
}

const newOwnerPassword = "a brand new owner secret"

// AC: the link sets a new Owner password once, signs the Owner in, revokes every old session and step-up grant,
// keeps passkeys (listed in the preview), is audited and queues the Telegram alert; replay is refused.
func TestOwnerRecoveryResetsAccess(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	oldOwner, _ := login(t, e.h, "owner", "correct horse battery")
	alice, _ := login(t, e.h, "alice", "correct horse battery")
	tok := e.issue(t)
	if countRows(t, e.db, "SELECT count(*) FROM owner_recovery_tokens WHERE token_hash = ?", domain.HashRecoveryToken(tok)) != 1 ||
		countRows(t, e.db, "SELECT count(*) FROM owner_recovery_tokens WHERE instr(token_hash, ?) > 0", []byte(tok)) != 0 {
		t.Fatal("only the token hash must be stored")
	}

	pv := doCall(t, e.h, call{method: "POST", target: "/api/auth/recover/preview", body: `{"token":"` + tok + `"}`})
	if pv.Code != 200 || !strings.Contains(pv.Body.String(), `"login":"owner"`) || !strings.Contains(pv.Body.String(), `"name":"Laptop"`) {
		t.Fatalf("preview = %d %s", pv.Code, pv.Body)
	}
	rec := e.complete(t, tok, newOwnerPassword, false)
	if rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	c := sessionCookie(t, rec)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Fatalf("no session cookie: %+v", c)
	}
	if got := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: c.Value}); got.Code != 200 {
		t.Fatalf("new session = %d", got.Code)
	}
	wantError(t, doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: oldOwner}), 401, "unauthenticated")
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/login", body: goodLogin}), 401, "invalid_credentials")
	login(t, e.h, "owner", newOwnerPassword)
	// AC: a non-Owner is unaffected.
	if got := doCall(t, e.h, call{method: "GET", target: "/api/auth/me", cookie: alice}); got.Code != 200 {
		t.Fatalf("alice's session = %d", got.Code)
	}
	login(t, e.h, "alice", "correct horse battery")
	if len(e.passkeys.keys["u-owner"]) != 1 {
		t.Fatal("passkeys must be kept unless revoked")
	}
	if len(e.stepUp.revoked) != 1 || e.stepUp.revoked[0] != "u-owner" {
		t.Fatalf("step-up grants revoked for %v", e.stepUp.revoked)
	}
	if len(e.outbox.msgs) != 1 || e.outbox.msgs[0].Topic != app.TopicOwnerRecovered {
		t.Fatalf("alert = %+v", e.outbox.msgs)
	}
	if countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind IN ('auth.owner_recovery_issued', 'auth.owner_recovered')") != 2 {
		t.Fatal("recovery not audited")
	}
	// AC: replay.
	wantError(t, e.complete(t, tok, "yet another long password", false), 410, "recovery_used")
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/recover/preview", body: `{"token":"` + tok + `"}`}), 410, "recovery_used")
}

func TestOwnerRecoveryCanRevokeAllPasskeys(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	if rec := e.complete(t, e.issue(t), newOwnerPassword, true); rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	if len(e.passkeys.keys["u-owner"]) != 0 {
		t.Fatal("passkeys not revoked")
	}
	if countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind = 'auth.owner_recovered' AND details LIKE '%\"passkeysRevoked\":\"1\"%'") != 1 {
		t.Fatal("revoked passkeys not audited")
	}
}

// AC: expired; a new link cancels the old one; unknown tokens; weak passwords leave the token usable.
func TestOwnerRecoveryLinkStates(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	first := e.issue(t)
	second := e.issue(t)
	wantError(t, e.complete(t, first, newOwnerPassword, false), 410, "recovery_revoked")
	wantError(t, e.complete(t, "not-a-token", newOwnerPassword, false), 404, "recovery_invalid")
	wantError(t, e.complete(t, "", newOwnerPassword, false), 404, "recovery_invalid")
	if rec := e.complete(t, second, "short", false); rec.Code != 422 || decode(t, rec)["message"] != "password_too_short" {
		t.Fatalf("weak password = %d %s", rec.Code, rec.Body)
	}
	e.clock.add(domain.RecoveryTTL)
	wantError(t, e.complete(t, second, newOwnerPassword, false), 410, "recovery_expired")
	login(t, e.h, "owner", "correct horse battery") // nothing changed
	if len(e.outbox.msgs) != 0 {
		t.Fatal("failed attempts must not alert as recovered")
	}
}

func TestOwnerRecoveryIsOnlyForOwners(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	if _, _, _, err := e.svc.Issue(t.Context(), "alice"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("Issue(alice) = %v", err)
	}
	if _, _, _, err := e.svc.Issue(t.Context(), "nobody"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("Issue(nobody) = %v", err)
	}
	// A demoted Owner's link stops working.
	tok := e.issue(t)
	if _, err := e.db.ExecContext(t.Context(), "UPDATE users SET platform_role = 'user' WHERE id = 'u-owner'"); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.complete(t, tok, newOwnerPassword, false), 404, "recovery_invalid")
}

func TestOwnerRecoveryIsRateLimited(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 2)
	for range 2 {
		wantError(t, e.complete(t, "guess", newOwnerPassword, false), 404, "recovery_invalid")
	}
	wantError(t, doCall(t, e.h, call{method: "POST", target: "/api/auth/recover/preview", body: `{"token":"guess"}`}), 429, "rate_limited")
}

// AC (single use): of two concurrent completions with one link exactly one succeeds.
func TestOwnerRecoveryConcurrentUseSucceedsOnce(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	tok := e.issue(t)
	codes := make(chan int, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { codes <- e.complete(t, tok, newOwnerPassword, false).Code })
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[200] != 1 || got[410] != 1 {
		t.Fatalf("codes = %v, want one 200 and one 410", got)
	}
	if len(e.outbox.msgs) != 1 {
		t.Fatalf("alerts = %d", len(e.outbox.msgs))
	}
}

// AC (KIN-196): the preview shows the Owner's linked Telegram account; recovery removes it unless the Owner keeps it,
// and the audit entry says which.
func TestOwnerRecoveryTelegramLink(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{false, true} {
		t.Run(map[bool]string{false: "removed by default", true: "kept on request"}[keep], func(t *testing.T) {
			t.Parallel()
			e := recoveryStack(t, 100)
			linkedAt := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
			if err := e.telegram.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u-owner", TelegramID: 4747,
				Username: "mallory", LinkedAt: linkedAt}); err != nil {
				t.Fatal(err)
			}
			tok := e.issue(t)
			pv := doCall(t, e.h, call{method: "POST", target: "/api/auth/recover/preview", body: `{"token":"` + tok + `"}`})
			if want := `"telegram":{"id":4747,"username":"mallory","linkedAt":"2026-12-01T10:00:00Z"}`; pv.Code != 200 ||
				!strings.Contains(pv.Body.String(), want) {
				t.Fatalf("preview = %d %s, want %s", pv.Code, pv.Body, want)
			}
			body := `{"token":"` + tok + `","password":"` + newOwnerPassword + `","keepTelegram":` + map[bool]string{true: "true", false: "false"}[keep] + `}`
			if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/recover", body: body}); rec.Code != 200 {
				t.Fatalf("complete = %d %s", rec.Code, rec.Body)
			}
			_, err := e.telegram.IdentityByUser(t.Context(), "u-owner")
			if kept := err == nil; kept != keep {
				t.Fatalf("Telegram link kept = %v (%v), want %v", kept, err, keep)
			}
			want := `%"telegramUnlinked":"` + map[bool]string{true: "false", false: "true"}[keep] + `"%`
			if countRows(t, e.db, "SELECT count(*) FROM audit_events WHERE kind = 'auth.owner_recovered' AND details LIKE ?", want) != 1 {
				t.Fatal("the Telegram decision is not audited")
			}
		})
	}
}

// AC (KIN-196): a request that names no choice revokes the passkeys and unlinks Telegram.
func TestOwnerRecoveryDefaultsRevokeEverything(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	if err := e.telegram.CreateIdentity(t.Context(), domain.TelegramIdentity{UserID: "u-owner", TelegramID: 4747, LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	body := `{"token":"` + e.issue(t) + `","password":"` + newOwnerPassword + `"}`
	if rec := doCall(t, e.h, call{method: "POST", target: "/api/auth/recover", body: body}); rec.Code != 200 {
		t.Fatalf("complete = %d %s", rec.Code, rec.Body)
	}
	if _, err := e.telegram.IdentityByUser(t.Context(), "u-owner"); !errors.Is(err, domain.ErrNotFound) || len(e.passkeys.keys["u-owner"]) != 0 {
		t.Fatalf("kept: Telegram %v, passkeys %v", err, e.passkeys.keys["u-owner"])
	}
}

// Without a linked Telegram account the preview says so with null.
func TestOwnerRecoveryPreviewWithoutTelegram(t *testing.T) {
	t.Parallel()
	e := recoveryStack(t, 100)
	pv := doCall(t, e.h, call{method: "POST", target: "/api/auth/recover/preview", body: `{"token":"` + e.issue(t) + `"}`})
	if pv.Code != 200 || !strings.Contains(pv.Body.String(), `"telegram":null`) {
		t.Fatalf("preview = %d %s", pv.Code, pv.Body)
	}
}
