package app

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-630: the dead letters of the sync are one per cause, however long GitHub says to wait and however many
// repositories fail alike.
func TestFailedSyncsKeepOneDeadLetterPerCause(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true},
		{ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}, {ID: 3, InstallationID: 9, FullName: "acme/oss", Private: true}}
	for _, repo := range f.gh.repos {
		if err := f.repo.SaveRepository(t.Context(), repo); err != nil {
			t.Fatal(err)
		}
		r := f.deploy(t, repo.ID, 1, "nodea")[0]
		r.Registration, r.GitHubRunnerID = domain.RegistrationRegistered, repo.ID*10
		f.gh.runners[repo.ID] = []GitHubRunner{{ID: r.GitHubRunnerID, Name: r.Name}}
		if err := f.repo.SaveRunner(t.Context(), r); err != nil {
			t.Fatal(err)
		}
	}
	now := t0
	o := messaging.NewOutbox(dbtest.Open(t), messaging.Config{MaxAttempts: 1, Now: func() time.Time { return now }})
	o.Handle(TopicSync, f.svc.HandleSync)
	o.Coalesce(TopicSync, SyncCause)
	limited := func(seconds int) error {
		return fmt.Errorf("%w: rate_limited: retry in %ds", ErrGitHubRateLimited, seconds)
	}
	sync := func(errs map[int64]error) []messaging.DeadMessage {
		t.Helper()
		f.gh.runnerErr = errs
		now = now.Add(SyncInterval)
		if err := o.Enqueue(t.Context(), messaging.Message{Adapter: AdapterGitHub, Topic: TopicSync,
			Key: now.String(), Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
		if _, err := o.Poll(t.Context()); err != nil {
			t.Fatal(err)
		}
		dead, err := o.Dead(t.Context(), 10)
		if err != nil {
			t.Fatal(err)
		}
		return dead
	}
	sync(map[int64]error{1: limited(3600), 2: limited(3000)})
	dead := sync(map[int64]error{1: limited(2400), 2: limited(1800), 3: limited(1200)})
	if len(dead) != 1 || dead[0].Attempts != 2 {
		t.Fatalf("2 and then 3 repositories with one cause: %+v", dead)
	}
	down := fmt.Errorf("%w: unreachable: timeout", ErrGitHubUnavailable)
	if dead = sync(map[int64]error{1: down}); len(dead) != 2 {
		t.Fatalf("another cause: %+v", dead)
	}
	// Two causes at once are one more record, the same whichever repository has which.
	sync(map[int64]error{1: down, 2: limited(900), 3: limited(800)})
	if dead = sync(map[int64]error{1: limited(700), 2: down}); len(dead) != 3 || dead[0].Attempts != 2 {
		t.Fatalf("both causes: %+v", dead)
	}
	if dead = sync(nil); len(dead) != 0 {
		t.Fatalf("a sync that works: %+v", dead)
	}
	if got := SyncCause(errors.Join(down, limited(1)).Error()); got != SyncCause(errors.Join(limited(2), down, limited(3)).Error()) {
		t.Fatalf("not a fixed order: %q", got)
	}
}
