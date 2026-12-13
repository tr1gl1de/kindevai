package httpapi

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// guideStack serves the setup guide API behind the session middleware, with an Owner and a regular user.
func guideStack(t *testing.T) (http.Handler, *sql.DB) {
	t.Helper()
	return guideStackWith(t, &fakeRepos{}, "")
}

// fakeRepos answers the setup guide's "any repository registered" question.
type fakeRepos struct {
	any bool
	err error
}

func (f *fakeRepos) GuideRepository(context.Context) (*app.GuideRepository, error) {
	if !f.any || f.err != nil {
		return nil, f.err
	}
	return &app.GuideRepository{ProjectID: "p1", FullName: "acme/web", Branch: "dev", Ready: true}, nil
}

// fakeTrackers answers the setup guide's "any project on YouTrack" question.
type fakeTrackers struct{ any bool }

func (f *fakeTrackers) AnyOnYouTrack(context.Context) (bool, error) { return f.any, nil }

func guideStackWith(t *testing.T, repos app.RepositoryProbe, publicURL string, trackers ...app.TrackerProbe) (http.Handler, *sql.DB) {
	t.Helper()
	d := dbtest.Open(t)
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
	guide := &app.SetupGuideService{Store: sqlite.NewSetupGuideStore(d), Tx: db.Transactor{DB: d},
		Audit: audit, Now: time.Now, Repositories: repos, PublicURL: publicURL}
	if len(trackers) > 0 {
		guide.Trackers = trackers[0]
	}
	(&SetupGuideHandler{Service: guide}).Register(mux)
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

// KIN-268: the Overview warns about a missing YouTrack connection only when some project takes its tasks from there.
func TestSetupGuideReportsWhetherAProjectUsesYouTrack(t *testing.T) {
	t.Parallel()
	trackers := &fakeTrackers{}
	h, _ := guideStackWith(t, &fakeRepos{}, "", trackers)
	owner, _ := login(t, h, "owner", "correct horse battery")
	for _, uses := range []bool{false, true} {
		trackers.any = uses
		rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner})
		if rec.Code != 200 || decode(t, rec)["usesYouTrack"] != uses {
			t.Fatalf("usesYouTrack with %v = %d %s", uses, rec.Code, rec.Body)
		}
	}
}

// KIN-162: the guide reports what the wizard cannot read cheaply itself — whether any repository is registered (in
// any project, however many) and the --public-url origin for the Telegram Mini App address.
func TestSetupGuideReportsRepositoriesAndPublicURL(t *testing.T) {
	t.Parallel()
	repos := &fakeRepos{}
	h, _ := guideStackWith(t, repos, "https://kindevai.example.com")
	owner, _ := login(t, h, "owner", "correct horse battery")

	rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner})
	if body := decode(t, rec); rec.Code != 200 || body["hasRepository"] != false || body["publicUrl"] != "https://kindevai.example.com" {
		t.Fatalf("no repository = %d %s", rec.Code, rec.Body)
	}
	repos.any = true
	rec = doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner})
	body := decode(t, rec)
	repo, _ := body["repository"].(map[string]any)
	if body["hasRepository"] != true || repo["projectId"] != "p1" || repo["fullName"] != "acme/web" || repo["integrationBranch"] != "dev" || repo["ready"] != true {
		t.Fatalf("with repository = %s", rec.Body)
	}
	// Dismissing answers with the same view, so the client cache keeps the facts.
	rec = doCall(t, h, call{method: "POST", target: "/api/setup/guide/dismiss", cookie: owner})
	if body := decode(t, rec); body["hasRepository"] != true || body["publicUrl"] != "https://kindevai.example.com" {
		t.Fatalf("dismiss = %s", rec.Body)
	}
	repos.err = errors.New("disk")
	if rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner}); rec.Code != 500 {
		t.Fatalf("probe failure = %d", rec.Code)
	}
	// A committed dismissal is not reported as failed when only the facts read fails.
	if rec := doCall(t, h, call{method: "POST", target: "/api/setup/guide/dismiss", cookie: owner}); rec.Code != 200 || decode(t, rec)["dismissed"] != true {
		t.Fatalf("dismiss with probe failure = %d %s", rec.Code, rec.Body)
	}
}

func TestSetupGuideWithoutPublicURL(t *testing.T) {
	t.Parallel()
	h, _ := guideStack(t)
	owner, _ := login(t, h, "owner", "correct horse battery")
	rec := doCall(t, h, call{method: "GET", target: "/api/setup/guide", cookie: owner})
	if body := decode(t, rec); body["publicUrl"] != "" {
		t.Fatalf("publicUrl = %s", rec.Body)
	}
}
