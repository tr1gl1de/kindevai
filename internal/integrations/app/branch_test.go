package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// missingBranch is a registered repository whose integration branch the last read did not find.
func missingBranch(t *testing.T) (*ghEnv, domain.Repository) {
	t.Helper()
	e := newGitHubEnv(t)
	e.configure(t)
	r := e.addRepo(t, "p1", "acme", "api")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7,
		DefaultBranch: "main", BranchMissing: true}}
	e.deliver(t, app.TopicRepositorySync)
	return e, e.repo(t, r.ID)
}

func (e *ghEnv) repo(t *testing.T, id string) domain.Repository {
	t.Helper()
	r, err := e.store.RepositoryByID(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (e *ghEnv) creations() int {
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	n := 0
	for _, c := range e.api.calls {
		if c == "create acme/api dev" {
			n++
		}
	}
	return n
}

// branchAudit is the details of the last audit entry of kind.
func (e *ghEnv) branchAudit(t *testing.T, kind string) map[string]string {
	t.Helper()
	e.audit.mu.Lock()
	defer e.audit.mu.Unlock()
	for _, x := range slices.Backward(e.audit.entries) {
		if x.Kind == kind {
			return x.Details
		}
	}
	t.Fatalf("no %s", kind)
	return nil
}

// AC (KIN-308): the Owner's request goes through the outbox, creates the branch once and is audited with its outcome.
func TestCreateIntegrationBranch(t *testing.T) {
	t.Parallel()
	e, r := missingBranch(t)
	got, err := e.gh.CreateIntegrationBranch(t.Context(), owner, "p1", r.ID, "dev")
	if err != nil || got.GitHub.Sync.Status != domain.CheckPending {
		t.Fatalf("request: %+v %v", got.GitHub, err)
	}
	if e.creations() != 0 {
		t.Fatal("GitHub was called inside the request")
	}
	if d := e.branchAudit(t, app.KindBranchRequested); d["repository"] != "acme/api" || d["branch"] != "dev" {
		t.Fatalf("request audited as %v", d)
	}
	if _, err := e.gh.CreateIntegrationBranch(t.Context(), owner, "p1", r.ID, "dev"); !errors.Is(err, domain.ErrBranchChanged) {
		t.Fatalf("a second request while the first runs: %v", err)
	}
	e.api.made = domain.BranchCreation{CheckResult: domain.CheckResult{OK: true}, Created: true, From: "main", SHA: "c1"}
	e.deliver(t, app.TopicBranchCreate) // the read still says "missing": GitHub may lag behind its own write
	if got := e.repo(t, r.ID).GitHub; got.BranchMissing || got.BranchError != "" || got.Sync.Status != domain.CheckOK {
		t.Fatalf("after the creation: %+v", got)
	}
	if d := e.branchAudit(t, app.KindBranchCreated); d["result"] != "created" || d["from"] != "main" || d["sha"] != "c1" || d["branch"] != "dev" {
		t.Fatalf("outcome audited as %v", d)
	}
	e.deliver(t, app.TopicBranchCreate) // delivered again
	if e.creations() != 1 {
		t.Fatalf("%d creations", e.creations())
	}
}

// AC (KIN-308): only the Owner, only the branch the Owner saw, only while it is known to be missing, never main/master.
func TestCreateIntegrationBranchRefused(t *testing.T) {
	t.Parallel()
	e, r := missingBranch(t)
	ctx := t.Context()
	if _, err := e.gh.CreateIntegrationBranch(ctx, bob, "p1", r.ID, "dev"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("not the owner: %v", err)
	}
	if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p2", r.ID, "dev"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("another project: %v", err)
	}
	for _, b := range []string{"", "develop"} {
		if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p1", r.ID, b); !errors.Is(err, domain.ErrBranchChanged) {
			t.Errorf("branch %q: %v", b, err)
		}
	}
	for _, b := range []string{"main", "MASTER"} {
		if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p1", r.ID, b); !errors.Is(err, domain.ErrProtectedBranch) {
			t.Errorf("branch %q: %v", b, err)
		}
	}
	e.api.read.State.BranchMissing = false
	if _, err := e.gh.SyncRepository(ctx, owner, "p1", r.ID); err != nil {
		t.Fatal(err)
	}
	e.deliver(t, app.TopicRepositorySync)
	if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p1", r.ID, "dev"); !errors.Is(err, domain.ErrBranchChanged) {
		t.Errorf("the branch exists: %v", err)
	}
	e.deliver(t, app.TopicBranchCreate)
	if e.creations() != 0 {
		t.Fatal("a refused request reached GitHub")
	}
}

// AC (KIN-308): a failure is kept with its reason, next to the way by hand, and is not tried again without the Owner.
func TestCreateIntegrationBranchFailure(t *testing.T) {
	t.Parallel()
	e, r := missingBranch(t)
	ctx := t.Context()
	if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p1", r.ID, "dev"); err != nil {
		t.Fatal(err)
	}
	e.api.made = domain.BranchCreation{CheckResult: domain.CheckResult{Code: "permission_missing"}}
	e.deliver(t, app.TopicBranchCreate)
	e.deliver(t, app.TopicBranchCreate)
	if got := e.repo(t, r.ID).GitHub; !got.BranchMissing || got.BranchError != "permission_missing" || got.Sync.Status != domain.CheckOK {
		t.Fatalf("after the failure: %+v", got)
	}
	if d := e.branchAudit(t, app.KindBranchCreated); d["result"] != "failed" || d["code"] != "permission_missing" || e.creations() != 1 {
		t.Fatalf("audited as %v after %d creations", d, e.creations())
	}
	// The Owner tries again, and this time someone else has made the branch: that is no failure.
	if _, err := e.gh.CreateIntegrationBranch(ctx, owner, "p1", r.ID, "dev"); err != nil {
		t.Fatal(err)
	}
	e.api.made = domain.BranchCreation{CheckResult: domain.CheckResult{OK: true}}
	e.api.read.State.BranchMissing = false
	e.deliver(t, app.TopicBranchCreate)
	if got := e.repo(t, r.ID).GitHub; got.BranchMissing || got.BranchError != "" {
		t.Fatalf("after the second try: %+v", got)
	}
	if d := e.branchAudit(t, app.KindBranchCreated); d["result"] != "exists" {
		t.Fatalf("audited as %v", d)
	}
}

// KIN-308: a request that waited too long (GitHub or the panel was down) or whose branch was changed meanwhile is
// dropped: the Owner was told it timed out, so nothing is written behind their back.
func TestLateBranchCreationIsDropped(t *testing.T) {
	t.Parallel()
	for name, meanwhile := range map[string]func(t *testing.T, e *ghEnv, r domain.Repository){
		"timed out": func(_ *testing.T, e *ghEnv, _ domain.Repository) {
			e.now = e.now.Add(domain.CheckTimeout + time.Second)
		},
		"another branch": func(t *testing.T, e *ghEnv, r domain.Repository) {
			t.Helper()
			if _, err := e.svc.UpdateRepository(t.Context(), owner, "p1", r.ID, app.RepositoryChange{IntegrationBranch: "develop"}); err != nil {
				t.Fatal(err)
			}
		},
		"repository removed": func(t *testing.T, e *ghEnv, r domain.Repository) {
			t.Helper()
			if err := e.svc.RemoveRepository(t.Context(), owner, "p1", r.ID); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, r := missingBranch(t)
			if _, err := e.gh.CreateIntegrationBranch(t.Context(), owner, "p1", r.ID, "dev"); err != nil {
				t.Fatal(err)
			}
			meanwhile(t, e, r)
			e.deliver(t, app.TopicBranchCreate)
			if e.creations() != 0 {
				t.Fatal("the branch was created")
			}
			if name == "repository removed" {
				return // gone with everything about it; the request stays in the log
			}
			if d := e.branchAudit(t, app.KindBranchCreated); d["result"] != "dropped" {
				t.Fatalf("audited as %v", d)
			}
		})
	}
}

// KIN-308: the panel died after GitHub had created the branch and before that was recorded. The next delivery finds the
// branch; the audit log does not claim that someone else made it.
func TestInterruptedBranchCreationIsAudited(t *testing.T) {
	t.Parallel()
	e, r := missingBranch(t)
	if _, err := e.gh.CreateIntegrationBranch(t.Context(), owner, "p1", r.ID, "dev"); err != nil {
		t.Fatal(err)
	}
	e.api.made = domain.BranchCreation{CheckResult: domain.CheckResult{OK: true}}
	e.api.read.State.BranchMissing = false
	for _, m := range e.out.msgs {
		if m.Topic != app.TopicBranchCreate {
			continue
		}
		if err := e.gh.HandleBranchCreate(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if d := e.branchAudit(t, app.KindBranchCreated); d["result"] != "unconfirmed" {
		t.Fatalf("audited as %v", d)
	}
	if e.repo(t, r.ID).GitHub.BranchMissing {
		t.Fatal("still missing")
	}
}
