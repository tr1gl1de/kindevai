package app_test

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-477: the evidence commit is looked for on the integration branch of a repository of the run's project only,
// with a token that can read that one repository; another project's repository is not found.
func TestContainsCommitStaysInsideTheProject(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	ctx := t.Context()
	e.addRepo(t, "p1", "acme", "api")
	e.addRepo(t, "p2", "acme", "secret")
	if _, _, err := e.gh.ContainsCommit(ctx, "p1", "acme/api", "abc"); !errors.Is(err, domain.ErrNotInstalled) {
		t.Fatalf("not installed: %v", err)
	}
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	e.api.contains = map[string]bool{"acme/api@dev:abc": true}
	branch, ok, err := e.gh.ContainsCommit(ctx, "p1", "acme/api", "abc")
	if err != nil || !ok || branch != "dev" {
		t.Fatalf("on dev = %q %v %v", branch, ok, err)
	}
	if _, ok, err := e.gh.ContainsCommit(ctx, "p1", "acme/api", "def"); err != nil || ok {
		t.Fatalf("elsewhere = %v %v", ok, err)
	}
	for _, name := range []string{"acme/secret", "acme/unregistered", ""} {
		if _, _, err := e.gh.ContainsCommit(ctx, "p1", name, "abc"); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
