package app

import (
	"context"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-613: the repositories another GitHub App has to reach: each once, without those that are gone or lost their runner.
func TestServedRepositories(t *testing.T) {
	t.Parallel()
	m := newMemRepo()
	for id, r := range map[string]domain.Runner{
		"a": {Repo: domain.Repository{ID: 1, FullName: "acme/api"}},
		"b": {Repo: domain.Repository{ID: 1, FullName: "acme/api"}},
		"c": {Repo: domain.Repository{ID: 2, FullName: "acme/gone", Gone: true}},
		"d": {Repo: domain.Repository{ID: 3, FullName: "acme/web"}, Desired: domain.DesiredRemoved},
	} {
		r.ID = id
		m.runners[id] = r
	}
	got, err := (&Service{Repo: m}).ServedRepositories(t.Context())
	if err != nil || len(got) != 1 || got[0].FullName != "acme/api" {
		t.Fatalf("%+v %v", got, err)
	}
}

// KIN-613: another App takes over while the deletion of a registration is queued: the runners' repositories get its
// installations in the same transaction, and until one is known the deletion waits instead of counting as done.
func TestQueuedDeleteSurvivesAnotherApp(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 55})
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRemove); err != nil {
		t.Fatal(err)
	}
	applies := f.cmds.applies(t, "nodea")
	f.status(t, "nodea", applies[len(applies)-1].Generation)
	msg := delivery(f.out.topic(TopicDeleteRunner)[0])
	repo, _ := f.repo.Repository(t.Context(), 1)
	replace := func(id int64) {
		t.Helper()
		if err := f.svc.AppReplaced(t.Context(), func(name string) int64 {
			if name != repo.FullName {
				return 0
			}
			return id
		}); err != nil {
			t.Fatal(err)
		}
	}
	replace(0)
	f.gh.err = messaging.NotReady(ErrGitHubUnavailable) // what the adapter says of an installation it does not know
	if err := f.svc.HandleDeleteRunner(t.Context(), msg); !messaging.IsNotReady(err) {
		t.Fatalf("the deletion does not wait: %v", err)
	}
	replace(70)
	if got, _ := f.repo.Repository(t.Context(), 1); got.InstallationID != 70 {
		t.Fatalf("installation %d", got.InstallationID)
	}
	f.gh.err = nil
	f.gh.runners[1] = []GitHubRunner{{ID: 55, Name: r.Name}}
	if err := f.svc.HandleDeleteRunner(t.Context(), msg); err != nil || !contains(f.gh.calls, "delete runner 55") {
		t.Fatalf("not deleted: %v %v", err, f.gh.calls)
	}
	// The new App does not reach the repository: the registration stays on GitHub, and the audit log says so.
	got, _ := f.repo.Repository(t.Context(), 1)
	got.Gone = true
	_ = f.repo.SaveRepository(t.Context(), got)
	if err := f.svc.HandleDeleteRunner(t.Context(), msg); err != nil || f.audit.count(KindGitHubCallFailed) != 1 {
		t.Fatalf("a registration left behind is not audited: %v", err)
	}
}

func TestAppReplacedMovesTheRunners(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	if err := f.svc.AppReplaced(t.Context(), func(string) int64 { return 70 }); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.repo.Runner(t.Context(), r.ID); got.Repo.InstallationID != 70 {
		t.Fatalf("the runner's tokens still come from installation %d", got.Repo.InstallationID)
	}
}

// switchingGitHub has another App take over while the old one's repositories are listed.
type switchingGitHub struct {
	*fakeGitHub
	during func()
}

func (g switchingGitHub) Repositories(ctx context.Context) ([]domain.Repository, domain.Suspensions, error) {
	rs, suspended, err := g.fakeGitHub.Repositories(ctx)
	g.during()
	return rs, suspended, err
}

func TestAListingOfTheReplacedAppIsDropped(t *testing.T) {
	t.Parallel()
	for name, during := range map[string]func(*fixture){
		"replaced":     func(f *fixture) { f.gh.app = 43 },
		"disconnected": func(f *fixture) { f.gh.appErr = ErrGitHubNotSetUp },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			r := f.deploy(t, 1, 1, "nodea")[0]
			f.gh.app, f.gh.repos = 42, []domain.Repository{} // the old App was taken off everything
			f.svc.GitHub = switchingGitHub{f.gh, func() { during(f) }}
			if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
				t.Fatal(err)
			}
			if got, _ := f.repo.Runner(t.Context(), r.ID); got.Repo.Gone || got.Desired == domain.DesiredDisabled {
				t.Fatalf("an old listing disabled the runner: %+v", got)
			}
		})
	}
	f := newFixture(t)
	f.gh.appErr = errors.New("database is locked")
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err == nil {
		t.Fatal("a failed read counts as done")
	}
}
