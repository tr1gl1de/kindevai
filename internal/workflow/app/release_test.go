package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeReleases struct {
	u      Unreleased
	err    error
	bodies []string
}

func (f *fakeReleases) Unreleased(context.Context, string, string) (Unreleased, error) {
	return f.u, f.err
}

func (f *fakeReleases) SaveReleasePullRequest(_ context.Context, _, repo, base, title, body string) (PullRequest, error) {
	f.bodies = append(f.bodies, repo+" "+base+" "+title+"\n"+body)
	return PullRequest{Number: 40, URL: "u40", Base: base}, nil
}

func releaseEnv(t *testing.T) (ciEnv, *fakeReleases, *fakeNotifier) {
	t.Helper()
	e, n := newCIEnv(), &fakeNotifier{}
	r := &fakeReleases{u: Unreleased{Head: "dev", Base: "main", Ahead: 3, Commits: []string{"x", "merge-h1"}}}
	e.svc.Releases, e.svc.Notifier = r, n
	e.gate.change(func(g *fakeGate) { g.release = &Allowance{By: "max", At: t0} })
	return e, r, n
}

func (e ciEnv) mergeGreen(t *testing.T) (domain.Task, error) {
	t.Helper()
	task, _ := e.opened(t)
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	if err := e.svc.ReconcileCI(t.Context()); err != nil {
		t.Fatal(err)
	}
	return task, e.drain(t)
}

func TestAMergeOpensThePullRequestIntoMain(t *testing.T) {
	t.Parallel()
	e, r, n := releaseEnv(t)
	task, err := e.mergeGreen(t)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.bodies) != 1 || !strings.HasPrefix(r.bodies[0], "api main Release: dev → main\n") || !strings.Contains(r.bodies[0], "`"+task.Title+"`") {
		t.Fatalf("%q", r.bodies)
	}
	if !slices.Contains(e.gate.recorded, "release_pr api h1 max") {
		t.Errorf("recorded %v", e.gate.recorded)
	}
	if ev := n.of(EventReleasePR); len(ev) != 1 || ev[0].PullRequest != 40 || ev[0].Base != "main" {
		t.Errorf("events %+v", ev)
	}
	for _, m := range e.ci.merged() { // the pull request into main is nobody's to merge but a person's
		if domain.IsProtectedBranch(m.Base) {
			t.Errorf("merge %+v", m)
		}
	}
}

func TestNoPullRequestIntoMainUnlessAllowedAtThatMoment(t *testing.T) {
	t.Parallel()
	t.Run("off", func(t *testing.T) {
		t.Parallel()
		e, r, _ := releaseEnv(t)
		e.gate.release = nil
		if _, err := e.mergeGreen(t); err != nil || len(r.bodies) != 0 || slices.Contains(e.topics(), TopicReleasePullRequest) {
			t.Fatalf("%v %q", err, r.bodies)
		}
	})
	t.Run("tightened after the merge", func(t *testing.T) {
		t.Parallel()
		e, r, _ := releaseEnv(t)
		e.ci.onMerge = func() { e.gate.change(func(g *fakeGate) { g.releaseOnce = true }) }
		if _, err := e.mergeGreen(t); err != nil || len(r.bodies) != 0 {
			t.Fatalf("%v %q", err, r.bodies)
		}
		if !slices.Contains(e.topics(), TopicReleasePullRequest) {
			t.Error("the case needs a queued message")
		}
	})
	t.Run("nothing unreleased", func(t *testing.T) {
		t.Parallel()
		e, r, _ := releaseEnv(t)
		r.u.Ahead = 0
		if _, err := e.mergeGreen(t); err != nil || len(r.bodies) != 0 {
			t.Fatalf("%v %q", err, r.bodies)
		}
	})
}

func TestAReleasePullRequestThatCannotOpenIsTold(t *testing.T) {
	t.Parallel()
	e, r, n := releaseEnv(t)
	r.err = messaging.Permanent(errors.New("the repository has no main or master branch"))
	task, err := e.mergeGreen(t)
	if !messaging.IsPermanent(err) {
		t.Fatalf("%v", err)
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Errorf("the merged task is %s", tk.State)
	}
	if _, ok := e.auditEntry(KindReleasePRFailed); !ok || len(n.of(EventReleasePRFailed)) != 1 {
		t.Errorf("audit %v events %v", e.audit.kinds(), n.kinds())
	}
}

// KIN-611: the release pull request says which commits of a merge made on GitHub the platform did not check.
func TestTheReleasePullRequestNamesUncheckedCommits(t *testing.T) {
	t.Parallel()
	e, r, _ := releaseEnv(t)
	_, a := e.opened(t)
	m := byPerson("h9")
	m.Commit = "merge-h1" // the commit the release environment lists as unreleased
	e.onGitHub("api", m)
	e.webhook(t, a, a.PRNumber, "d1")
	if len(r.bodies) != 1 || !strings.Contains(r.bodies[0], "Merged on GitHub at `h9`. Kindevai checked `h1`") {
		t.Fatalf("%q", r.bodies)
	}
}
