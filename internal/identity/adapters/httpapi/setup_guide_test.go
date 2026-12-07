package httpapi

import (
	"crypto/rand"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// guideStack serves the setup guide API behind the session middleware, with an Owner and a regular user.
func guideStack(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	hasher := password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 4})
	users := sqlite.NewUserRepository(d)
	hash, _ := hasher.Hash(t.Context(), "correct horse battery")
	for _, u := range []domain.User{
		{ID: "u-owner", Login: "owner", PasswordHash: hash, Role: domain.RoleOwner, CreatedAt: time.Now()},
		{ID: "u-bob", Login: "bob", PasswordHash: hash, Role: domain.RoleUser, CreatedAt: time.Now()},
	} {
		if err := users.Create(t.Context(), u); err != nil {
			t.Fatal(err)
		}
	}
	audit := &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}
	lim := ratelimit.New(ratelimit.Config{Burst: 100, Every: time.Minute, MaxKeys: 100}, time.Now)
	authn := &AuthHandler{
		Service: &app.AuthService{Users: users, Sessions: sqlite.NewSessionRepository(d), Passwords: hasher, Now: time.Now,
			Rand: rand.Reader, Tx: db.Transactor{DB: d}, Audit: audit},
		IPLimiter: lim, LoginLimiter: lim,
	}
	mux := http.NewServeMux()
	authn.Register(mux)
	(&SetupGuideHandler{Service: &app.SetupGuideService{Store: sqlite.NewSetupGuideStore(d), Tx: db.Transactor{DB: d},
		Audit: audit, Now: time.Now}}).Register(mux)
	return authn.Middleware(mux), d
}

func TestSetupGuideDismissIsOwnerOnlyPersistentAndAudited(t *testing.T) {
	t.Parallel()
	h, d := guideStack(t)
	owner, _ := login(t, h, "owner", "correct horse battery")
	bob, _ := login(t, h, "bob", "correct horse battery")

	if rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide"}); rec.Code != 401 {
		t.Fatalf("anonymous = %d", rec.Code)
	}
	for _, c := range []call{
		{method: "GET", target: "/api/setup/guide", cookie: bob},
		{method: "POST", target: "/api/setup/guide/dismiss", cookie: bob},
	} {
		if rec := doCall(t, h, c); rec.Code != 403 {
			t.Fatalf("member %s = %d %s", c.method, rec.Code, rec.Body)
		}
	}

	rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner})
	if rec.Code != 200 || decode(t, rec)["dismissed"] != false {
		t.Fatalf("initial = %d %s", rec.Code, rec.Body)
	}
	rec = doCall(t, h, call{method: "POST", target: "/api/setup/guide/dismiss", cookie: owner})
	if rec.Code != 200 || decode(t, rec)["dismissed"] != true || decode(t, rec)["dismissedAt"] == nil {
		t.Fatalf("dismiss = %d %s", rec.Code, rec.Body)
	}
	// Repeating is a no-op: still dismissed, one audit event.
	if rec := doCall(t, h, call{method: "POST", target: "/api/setup/guide/dismiss", cookie: owner}); rec.Code != 200 {
		t.Fatalf("repeat = %d", rec.Code)
	}
	if rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner}); decode(t, rec)["dismissed"] != true {
		t.Fatalf("after dismiss = %s", rec.Body)
	}
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM audit_events WHERE kind = ?", app.KindSetupGuideDismissed).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("audit events = %d, want 1", n)
	}
}
