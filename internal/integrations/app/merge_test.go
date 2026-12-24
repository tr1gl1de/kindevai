package app_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func (g *githubAPI) CheckRuns(_ context.Context, tok domain.Secret, owner, name, sha string) ([]domain.CheckRun, int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "checks "+owner+"/"+name+" "+sha+" "+tok.Reveal())
	return g.runs, len(g.runs), nil
}

func (g *githubAPI) CombinedStatus(_ context.Context, _ domain.Secret, owner, name, sha string) (domain.CommitStatus, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "status "+owner+"/"+name+" "+sha)
	return g.status, nil
}

func (g *githubAPI) HasWorkflows(_ context.Context, _ domain.Secret, _, _, branch string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.workflows == branch, nil
}

func (g *githubAPI) PullRequest(_ context.Context, _ domain.Secret, owner, name string, number int) (domain.PullRequestState, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "read "+owner+"/"+name+" #"+strconv.Itoa(number))
	return g.pr, nil
}

func (g *githubAPI) SetPullRequestSection(_ context.Context, _ domain.Secret, owner, name string, number int, text string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "section "+owner+"/"+name+" #"+strconv.Itoa(number)+" "+text)
	return nil
}

func (g *githubAPI) MergePullRequest(_ context.Context, tok domain.Secret, owner, name string, number int, sha, base string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "merge "+owner+"/"+name+" #"+strconv.Itoa(number)+" "+sha+"->"+base+" "+tok.Reveal())
	if g.mergeErr != nil {
		g.pr = g.prAfterMerge
		return "", g.mergeErr
	}
	return "m-" + sha, nil
}

// KIN-301: GitHub refuses a merge that lost to another one of the same pull request. If it is merged at the checked
// commit, that is the result; any other refusal stays one.
func TestARefusedMergeOfAMergedPullRequestIsItsMerge(t *testing.T) {
	t.Parallel()
	open := domain.PullRequestState{Number: 9, State: "open", HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev"}
	merged := open
	merged.State, merged.Merged, merged.MergeCommitSHA = "closed", true, "m0"
	for name, c := range map[string]struct {
		refusal error
		after   domain.PullRequestState
		sha     string
	}{
		"not mergeable, merged":       {domain.ErrNotMergeable, merged, "m0"},
		"conflict, merged":            {domain.ErrHeadMoved, merged, "m0"},
		"not mergeable, still open":   {domain.ErrNotMergeable, open, ""},
		"GitHub fails, not an answer": {errors.New("503"), merged, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newGitHubEnv(t)
			e.configure(t)
			e.addRepo(t, "p1", "acme", "api")
			e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
			e.deliver(t, app.TopicRepositorySync)
			e.api.pr, e.api.mergeErr, e.api.prAfterMerge = open, c.refusal, c.after
			sha, err := e.gh.MergePullRequest(t.Context(), app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9, HeadSHA: "h1"})
			if sha != c.sha || (c.sha == "") != errors.Is(err, c.refusal) {
				t.Fatalf("%q %v", sha, err)
			}
		})
	}
}

// KIN-37: CI status combines the head's check runs with a token of that repository; a merge reads the pull request
// first and merges only an open feature/ pull request into the integration branch at the expected head; a moved
// head, another base or main/master are refused before any merge is sent, and an already merged one is reused.
func TestCIStatusAndMergeOfAPlatformPullRequest(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	ctx := t.Context()
	e.api.runs = []domain.CheckRun{{Name: "test", Status: "completed", Conclusion: "success"}}
	if res, err := e.gh.CIStatus(ctx, "p1", "acme/api", "h1"); err != nil || res.State != domain.CIStatePassed || res.Output != "" {
		t.Fatalf("CI %+v %v", res, err)
	}
	// KIN-106: a failed check's output comes with the result, apart from the names.
	e.api.runs = []domain.CheckRun{{Name: "test", Status: "completed", Conclusion: "failure", Title: "1 failed", Summary: "FAIL x"}}
	if res, err := e.gh.CIStatus(ctx, "p1", "acme/api", "h1"); err != nil || res.State != domain.CIStateFailed ||
		res.Detail != "failed checks: test (failure)" || res.Output != "### test (failure): 1 failed\nFAIL x" {
		t.Fatalf("CI %+v %v", res, err)
	}
	// KIN-436: commit statuses count as CI only where no check run is: then the head is not "no CI".
	e.api.runs = nil
	for _, c := range []struct {
		status domain.CommitStatus
		want   string
	}{
		{domain.CommitStatus{}, domain.CIStateNone},
		{domain.CommitStatus{State: "pending", Total: 1}, domain.CIStatePending},
		{domain.CommitStatus{State: "success", Total: 2}, domain.CIStatePassed},
		{domain.CommitStatus{State: "failure", Total: 1}, domain.CIStateFailed},
		{domain.CommitStatus{State: "error", Total: 1}, domain.CIStateFailed},
	} {
		e.api.status = c.status
		if res, err := e.gh.CIStatus(ctx, "p1", "acme/api", "h1"); err != nil || res.State != c.want ||
			c.want == domain.CIStateFailed && res.Detail != "failed commit statuses" {
			t.Fatalf("status %+v: CI %+v %v, want %s", c.status, res, err, c.want)
		}
	}
	// An App installed before it asked for commit statuses cannot read them: no check run stays "none", and the pull
	// request's own state (a status that is not green makes it "unstable") still holds a merge without CI.
	e.api.status, e.api.statusTokenErr = domain.CommitStatus{State: "pending", Total: 1}, domain.ErrGitHubPermissionMissing
	if res, err := e.gh.CIStatus(ctx, "p1", "acme/api", "h1"); err != nil || res.State != domain.CIStateNone {
		t.Fatalf("without the permission: CI %+v %v", res, err)
	}
	e.api.statusTokenErr = errors.New("GitHub is down")
	if _, err := e.gh.CIStatus(ctx, "p1", "acme/api", "h1"); err == nil {
		t.Fatal("another failure must be retried, not taken for no CI")
	}
	e.api.statusTokenErr = nil
	if _, err := e.gh.CIStatus(ctx, "p2", "acme/api", "h1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another project's repository: %v", err)
	}
	open := domain.PullRequestState{Number: 9, State: "open", HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev"}
	in := app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9, HeadSHA: "h1"}
	e.api.pr = open
	if sha, err := e.gh.MergePullRequest(ctx, in); err != nil || sha != "m-h1" {
		t.Fatalf("merge %q %v", sha, err)
	}
	if last := e.api.calls[len(e.api.calls)-1]; last != "merge acme/api #9 h1->dev ghs_token-for-api" {
		t.Fatalf("call %q", last)
	}
	merges := 1
	for name, tc := range map[string]struct {
		pr     func(p *domain.PullRequestState)
		want   error
		reason domain.MergeRefusalReason // KIN-528
	}{
		"head moved":    {func(p *domain.PullRequestState) { p.HeadSHA = "h2" }, domain.ErrHeadMoved, ""},
		"base main":     {func(p *domain.PullRequestState) { p.Base = "main" }, domain.ErrProtectedBranch, ""},
		"other base":    {func(p *domain.PullRequestState) { p.Base = "release" }, domain.ErrNotMergeable, domain.MergeRefusedBaseChanged},
		"closed":        {func(p *domain.PullRequestState) { p.State = "closed" }, domain.ErrNotMergeable, domain.MergeRefusedClosed},
		"not a feature": {func(p *domain.PullRequestState) { p.HeadRef = "hotfix" }, domain.ErrNotMergeable, ""},
	} {
		p := open
		tc.pr(&p)
		e.api.pr = p
		_, err := e.gh.MergePullRequest(ctx, in)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		if ref, ok := domain.MergeRefusalOf(err); ok != (tc.reason != "") || ok && ref.Reason != tc.reason {
			t.Errorf("%s: refusal %+v, want %q", name, ref, tc.reason)
		}
	}
	e.api.pr = domain.PullRequestState{Number: 9, State: "closed", Merged: true, MergeCommitSHA: "m0", HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev"}
	if sha, err := e.gh.MergePullRequest(ctx, in); err != nil || sha != "m0" {
		t.Fatalf("already merged: %q %v", sha, err)
	}
	n := 0
	for _, c := range e.api.calls {
		if len(c) > 5 && c[:5] == "merge" {
			n++
		}
	}
	if n != merges {
		t.Fatalf("merges sent %d, want %d: %v", n, merges, e.api.calls)
	}
}

// KIN-291: GitHub's own view of a pull request before a merge nobody approved.
func TestCheckPullRequest(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	public := true
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7,
		DefaultBranch: "dev", Public: &public}}
	e.deliver(t, app.TopicRepositorySync)
	ctx := t.Context()
	if r, err := e.gh.Store.RepositoryByFullName(ctx, "acme/api"); err != nil || r.GitHub.Public == nil || !*r.GitHub.Public {
		t.Fatalf("visibility not stored: %+v %v", r.GitHub, err)
	}
	in := app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9, HeadSHA: "h1"}
	for state, want := range map[string]app.PullRequestCheck{
		"clean": {Clean: true}, "has_hooks": {Clean: true}, "unstable": {NotGreen: true},
		"blocked": {Blocked: true}, "behind": {Behind: true}, "draft": {Draft: true}, "dirty": {Conflict: true},
		"unknown": {Unknown: true}, "": {Unknown: true},
	} {
		e.api.pr = domain.PullRequestState{Number: 9, HeadSHA: "h1", MergeableState: state}
		if got, err := e.gh.CheckPullRequest(ctx, in); err != nil || got != want {
			t.Errorf("%q: %+v %v", state, got, err)
		}
	}
	// CI on pull requests only: no check run on dev, but its workflow files are there, whatever the pull request did.
	e.api.workflows = "dev"
	if got, err := e.gh.CheckPullRequest(ctx, in); err != nil || !got.HasCI {
		t.Errorf("dev's workflows: %+v %v", got, err)
	}
	e.api.workflows, e.api.runs = "", []domain.CheckRun{{Name: "test", Status: "completed", Conclusion: "success"}}
	if got, err := e.gh.CheckPullRequest(ctx, in); err != nil || !got.HasCI {
		t.Errorf("dev's checks: %+v %v", got, err)
	}
	in.HeadSHA = "h0"
	if _, err := e.gh.CheckPullRequest(ctx, in); !errors.Is(err, domain.ErrHeadMoved) {
		t.Errorf("moved head: %v", err)
	}
	in.ProjectID, in.HeadSHA = "p2", "h1"
	if _, err := e.gh.CheckPullRequest(ctx, in); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another project: %v", err)
	}
}

// KIN-528 review: GitHub's view of a pull request says when it is closed or targets another branch now.
func TestCheckPullRequestSaysClosedAndRetargeted(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	public := true
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7,
		DefaultBranch: "dev", Public: &public}}
	e.deliver(t, app.TopicRepositorySync)
	in := app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9, HeadSHA: "h1"}
	open := domain.PullRequestState{Number: 9, State: "open", HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev"}
	for name, c := range map[string]struct {
		change           func(*domain.PullRequestState)
		closed, retarget bool
	}{
		"open":   {func(*domain.PullRequestState) {}, false, false},
		"closed": {func(p *domain.PullRequestState) { p.State = "closed" }, true, false},
		"merged": {func(p *domain.PullRequestState) { p.State, p.Merged = "closed", true }, false, false},
		"main":   {func(p *domain.PullRequestState) { p.Base = "main" }, false, true},
	} {
		p := open
		c.change(&p)
		e.api.pr = p
		got, err := e.gh.CheckPullRequest(t.Context(), in)
		if err != nil || got.Closed != c.closed || got.BaseChanged != c.retarget {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// KIN-611: who merged what is told apart. Only GitHub's own merged state with its merge commit counts; the platform's App
// at the asked commit and base is the platform's merge, anything else is a merge on GitHub, whatever its base is.
func TestAMergeSomebodyElseMadeIsToldApart(t *testing.T) {
	t.Parallel()
	person := domain.PullRequestState{Number: 9, State: "closed", Merged: true, MergeCommitSHA: "m0", MergedBy: "alice",
		HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev", URL: "u"}
	with := func(fn func(p *domain.PullRequestState)) domain.PullRequestState { p := person; fn(&p); return p }
	for name, c := range map[string]struct {
		pr               domain.PullRequestState
		merged, platform bool
		commit           string // MergePullRequest's answer; "" with merged: *domain.MergedOnGitHub
	}{
		"a person":              {person, true, false, ""},
		"the App":               {with(func(p *domain.PullRequestState) { p.MergedBy, p.MergedByBot = "kindevai[bot]", true }), true, true, "m0"},
		"another bot":           {with(func(p *domain.PullRequestState) { p.MergedBy, p.MergedByBot = "other[bot]", true }), true, false, ""},
		"a person of its name":  {with(func(p *domain.PullRequestState) { p.MergedBy = "kindevai[bot]" }), true, false, ""},
		"GitHub does not say":   {with(func(p *domain.PullRequestState) { p.MergedBy = "" }), true, false, "m0"},
		"another commit":        {with(func(p *domain.PullRequestState) { p.HeadSHA = "h2" }), true, false, ""},
		"into a protected base": {with(func(p *domain.PullRequestState) { p.Base = "main" }), true, false, ""},
		"no merge commit yet":   {with(func(p *domain.PullRequestState) { p.MergeCommitSHA = "" }), false, false, ""},
	} {
		for _, refused := range []bool{false, true} { // seen before the merge, or after GitHub refused it
			t.Run(name+" refused="+strconv.FormatBool(refused), func(t *testing.T) {
				t.Parallel()
				e := newGitHubEnv(t)
				e.configure(t)
				if a, err := e.store.GitHubApp(t.Context()); err != nil {
					t.Fatal(err)
				} else if a.Slug = "kindevai"; e.store.SaveGitHubApp(t.Context(), a) != nil {
					t.Fatal("saving the app")
				}
				e.addRepo(t, "p1", "acme", "api")
				e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
				e.deliver(t, app.TopicRepositorySync)
				in := app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9, HeadSHA: "h1"}
				e.api.pr = c.pr
				m, err := e.gh.MergedPullRequest(t.Context(), in)
				if err != nil || m.Merged != c.merged || m.ByPlatform != c.platform || m.HeadSHA != c.pr.HeadSHA || m.Base != c.pr.Base ||
					m.Integration != "dev" || c.merged && (m.Commit != "m0" || m.By != c.pr.MergedBy) {
					t.Fatalf("%+v %v", m, err)
				}
				if refused {
					e.api.pr = domain.PullRequestState{Number: 9, State: "open", HeadRef: "feature/t1--s1", HeadSHA: "h1", Base: "dev"}
					e.api.mergeErr, e.api.prAfterMerge = domain.ErrNotMergeable, c.pr
				}
				sha, err := e.gh.MergePullRequest(t.Context(), in)
				var by *domain.MergedOnGitHub
				if sha != c.commit || errors.As(err, &by) != (c.merged && c.commit == "") || c.commit == "" && err == nil {
					t.Fatalf("merge %q %v", sha, err)
				}
				if by != nil && by.Merge != m {
					t.Fatalf("merge %+v, read %+v", by.Merge, m)
				}
			})
		}
	}
	// KIN-613: GitHub merged as the App that was replaced before its answer arrived: still the platform's merge.
	old := workingApp(t)
	old.enter(t, "43", "")
	old.api.installations = []domain.Installation{{ID: 70, Permissions: full}}
	old.api.reaches = map[string]int64{"acme/api": 70}
	old.accept(t)
	for bot, platform := range map[string]bool{"old-app[bot]": true, "new-app[bot]": true, "other[bot]": false} {
		old.api.pr = with(func(p *domain.PullRequestState) { p.MergedBy, p.MergedByBot = bot, true })
		if m, err := old.gh.MergedPullRequest(t.Context(), app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9}); err != nil || m.ByPlatform != platform {
			t.Fatalf("merged by %s: %+v %v", bot, m, err)
		}
	}
	// A closed pull request is not merged.
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	e.api.pr = with(func(p *domain.PullRequestState) { p.Merged = false })
	if m, err := e.gh.MergedPullRequest(t.Context(), app.MergeInput{ProjectID: "p1", Repository: "acme/api", Number: 9}); err != nil || m.Merged {
		t.Fatalf("closed: %+v %v", m, err)
	}
}

// KIN-611: only the webhook of a merged pull request goes to the workflow, without a call to GitHub.
func TestAMergedPullRequestWebhookGoesToTheWorkflow(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	var seen []string
	e.gh.PullRequestMerged = func(_ context.Context, repository, branch string, number int, delivery string) error {
		seen = append(seen, repository+" "+branch+" #"+strconv.Itoa(number)+" "+delivery)
		return nil
	}
	repo := domain.Repository{ID: "r1", ProjectID: "p1", Owner: "acme", Name: "api", IntegrationBranch: "dev"}
	ev := domain.GitHubEvent{Event: domain.EventPullRequest, Action: "closed", Merged: true, Branch: "feature/t1--s1", PullRequest: 9, Delivery: "d1"}
	closed, opened := ev, ev
	closed.Merged, opened.Action = false, "opened"
	for _, x := range []domain.GitHubEvent{closed, opened, ev} {
		if err := e.gh.PullMerged(t.Context(), repo, x); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 1 || seen[0] != "acme/api feature/t1--s1 #9 d1" || len(e.api.calls) != 0 {
		t.Fatalf("seen %q calls %q", seen, e.api.calls)
	}
}
