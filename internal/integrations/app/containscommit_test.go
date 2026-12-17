package app_test

import (
	"errors"
	"strings"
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
	if _, err := e.gh.CommitEvidence(ctx, "p1", "acme/api", "abc", false); !errors.Is(err, domain.ErrNotInstalled) {
		t.Fatalf("not installed: %v", err)
	}
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	e.api.contains = map[string]bool{"acme/api@dev:abc": true}
	e.api.messages = map[string]string{"acme/api:abc": "KIN-12: add it\n\n" + strings.Repeat("x", domain.MaxTrackerCommitMessage)}
	ev, err := e.gh.CommitEvidence(ctx, "p1", "acme/api", "abc", true)
	if err != nil || !ev.OnBranch || ev.Branch != "dev" || !strings.HasPrefix(ev.Message, "KIN-12: add it") ||
		len(ev.Message) > domain.MaxTrackerCommitMessage {
		t.Fatalf("on dev = %+v %v", ev, err)
	}
	if ev, err := e.gh.CommitEvidence(ctx, "p1", "acme/api", "def", true); err != nil || ev.OnBranch || ev.Message != "" {
		t.Fatalf("unknown commit = %+v %v", ev, err)
	}
	for _, name := range []string{"acme/secret", "acme/unregistered", ""} {
		if _, err := e.gh.CommitEvidence(ctx, "p1", name, "abc", false); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%q: %v", name, err)
		}
	}
}
