package sqlite_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func TestGitHubAppRoundTrip(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	if _, err := r.GitHubApp(ctx); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("missing app: %v", err)
	}
	a := domain.NewGitHubApp(42, t0)
	a.Check.Start("c1", t0)
	a.Check.Finish("c1", domain.CheckResult{OK: true, Detail: "kindev-bot"}, t0)
	a.Delivered("ping", t0)
	a.ReplacedSlug = "old-bot"
	if err := r.SaveGitHubApp(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, err := r.GitHubApp(ctx)
	if err != nil || got.AppID != 42 || got.Check.Status != domain.CheckOK || got.Check.Detail != "kindev-bot" ||
		got.LastEvent != "ping" || got.ReplacedSlug != "old-bot" || got.LastDeliveryAt == nil || !got.LastDeliveryAt.Equal(t0) || !got.UpdatedAt.Equal(t0) {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	if err := r.DeleteGitHubApp(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GitHubApp(ctx); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("deleted app: %v", err)
	}
}

// KIN-613: a new App waits beside the one in use; neither touches the other.
func TestGitHubCandidateStandsApart(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	if _, err := r.GitHubCandidate(ctx); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("missing: %v", err)
	}
	if err := r.SaveGitHubApp(ctx, domain.NewGitHubApp(42, t0)); err != nil {
		t.Fatal(err)
	}
	c := domain.GitHubCandidate{App: domain.NewGitHubApp(43, t0)}
	c.App.Check.Start("c1", t0)
	if err := r.SaveGitHubCandidate(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GitHubCandidate(ctx); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("testing: %+v %v", got, err)
	}
	c.Finish("c1", domain.CheckResult{OK: true, Detail: "new-app"}, t0)
	c.Wait(t0)
	c.ClearWebhook, c.App.Slug = true, "new-app"
	c.Consent = &domain.Consent{By: "u1", Losses: []domain.AcceptedLoss{{FullName: "acme/web", Reason: domain.LossPermission, Missing: []string{"checks"}}}, Outdated: true}
	c.App.Installations = []domain.InstallationState{{ID: 70, Account: "acme", Missing: []string{"checks"}}}
	c.Access = []domain.RepositoryAccess{{FullName: "acme/api", Installation: c.App.Installations[0]}, {FullName: "acme/web", Unknown: true}}
	if err := r.SaveGitHubCandidate(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GitHubCandidate(ctx); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("waiting: %+v %v", got, err)
	}
	if err := r.DeleteGitHubCandidate(ctx); err != nil {
		t.Fatal(err)
	}
	if a, err := r.GitHubApp(ctx); err != nil || a.AppID != 42 {
		t.Fatalf("app: %+v %v", a, err)
	}
	if _, err := r.GitHubCandidate(ctx); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestRepositoryGitHubState(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	repo, _ := domain.NewRepository("r1", "p1", "Acme", "API", "", t0)
	if err := r.CreateRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	other, _ := domain.NewRepository("r2", "p2", "acme", "web", "", t0)
	if err := r.CreateRepository(ctx, other); err != nil {
		t.Fatal(err)
	}
	got, err := r.RepositoryByFullName(ctx, "acme/api")
	if err != nil || got.ID != "r1" || got.GitHub.Protection != domain.ProtectionUnknown || got.GitHub.Sync.Status != domain.CheckNone {
		t.Fatalf("by full name: %+v %v", got, err)
	}
	got.StartSync("s1", t0)
	got.FinishSync("s1", domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{RepositoryID: 4711, InstallationID: 9,
		DefaultBranch: "main", Description: "From GitHub", Branches: []domain.BranchProtection{{Branch: "main", Exists: true}, {Branch: "master", Exists: true}}}}, t0)
	if err := r.SaveRepository(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, err := r.RepositoryByID(ctx, "r1")
	if err != nil || back.GitHub.RepositoryID != 4711 || back.GitHub.InstallationID != 9 || back.GitHub.DefaultBranch != "main" ||
		back.GitHub.Protection != domain.ProtectionUnprotected || len(back.GitHub.Unprotected) != 2 ||
		back.GitHub.Sync.Status != domain.CheckOK || back.GitHub.Sync.CheckedAt == nil || back.IntegrationBranch != "dev" {
		t.Fatalf("by id: %+v %v", back, err)
	}
	// KIN-323: GitHub's description, then the Owner's, also an empty one.
	if back.Description() != "From GitHub" || back.OwnDescription != nil || back.Role != "" || back.Main {
		t.Fatalf("role and description: %+v", back)
	}
	_ = back.SetRole("backend", t0)
	_ = back.SetDescription("", t0)
	back.Main = true
	if err := r.SaveRepository(ctx, back); err != nil {
		t.Fatal(err)
	}
	if back, err = r.RepositoryByID(ctx, "r1"); err != nil || back.Role != "backend" || back.OwnDescription == nil || back.Description() != "" || !back.Main {
		t.Fatalf("role and own description: %+v %v", back, err)
	}
	if err := r.ClearMainRepository(ctx, "p2"); err != nil {
		t.Fatal(err)
	}
	if x, _ := r.RepositoryByID(ctx, "r1"); !x.Main {
		t.Fatal("another project's main repository was cleared")
	}
	if back.GitHub.NoBranchRules {
		t.Fatal("a plan limit nobody reported")
	}
	// KIN-319: the plan has no branch rules; a later read that is pending or failed does not forget it.
	for _, branches := range [][]domain.BranchProtection{{{Branch: "main", Exists: true}}, nil} {
		back.StartSync("s2", t0)
		back.FinishSync("s2", domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 9,
			DefaultBranch: "main", NoBranchRules: true, Branches: branches}}, t0)
		back.StartSync("s3", t0)
		if err := r.SaveRepository(ctx, back); err != nil {
			t.Fatal(err)
		}
		if back, err = r.RepositoryByID(ctx, "r1"); err != nil || !back.GitHub.NoBranchRules ||
			back.GitHub.Protection != domain.ProtectionUnprotected || len(back.GitHub.Unprotected) != len(branches) {
			t.Fatalf("plan without branch rules: %+v %v", back.GitHub, err)
		}
	}
	all, err := r.AllRepositories(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("all: %d %v", len(all), err)
	}
	for _, name := range []string{"acme/none", "acme", ""} {
		if _, err := r.RepositoryByFullName(ctx, name); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
