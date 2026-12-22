package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-619: while an installation is suspended nothing is registered there, nothing drops a registration, and what was
// queued is audited with the reason; the next sync after the suspension ends lifts all of it.
func TestSuspendedInstallation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	registered, pending := rs[0], rs[1]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: registered.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 11})
	f.gh.suspended = domain.Suspensions{{InstallationID: 9, Account: "acme"}}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	stored, _ := f.repo.Repository(t.Context(), 1)
	if stored.Gone || !f.svc.Suspended(stored) {
		t.Fatalf("repository %+v", stored)
	}
	if contains(f.gh.calls, "runners ") {
		t.Fatalf("GitHub was asked about a suspended installation: %v", f.gh.calls)
	}

	_, err := f.svc.Deploy(t.Context(), owner, DeployInput{NodeIDs: []string{"nodea"}, Count: 1, RepositoryID: 1,
		Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30}})
	if !errors.Is(err, domain.ErrInstallationSuspended) {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := f.svc.Operate(t.Context(), owner, registered.ID, "reregister"); !errors.Is(err, domain.ErrInstallationSuspended) {
		t.Fatalf("reregister: %v", err)
	}

	// A registration already asked for, and a delete already queued: both end in the audit log with the reason.
	f.gh.err = ErrGitHubSuspended
	if err := f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: "t1", RunnerID: pending.ID,
		Kind: protocol.TokenRegistration}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleToken(t.Context(), delivery(f.out.topic(TopicToken)[0])); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.HandleDeleteRunner(t.Context(), messaging.Delivery{Topic: TopicDeleteRunner,
		Payload: []byte(`{"runnerId":"` + registered.ID + `","name":"` + registered.Name + `","repoId":1,"githubRunnerId":11}`)}); err != nil {
		t.Fatalf("the queued delete did not end: %v", err)
	}
	var calls []string
	for _, e := range f.audit.entries {
		if e.Kind == KindGitHubCallFailed {
			calls = append(calls, e.Details["call"]+" "+e.Details["code"]+" "+e.Details["reason"])
		}
	}
	want := "token_registration not_permitted installation_suspended, runner_delete not_permitted installation_suspended"
	if got := strings.Join(calls, ", "); got != want {
		t.Fatalf("audit %q", got)
	}

	f.gh.err, f.gh.suspended = nil, nil
	f.gh.repos = []domain.Repository{stored}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if f.svc.Suspended(stored) {
		t.Fatal("still suspended")
	}
	if _, err := f.svc.Operate(t.Context(), owner, registered.ID, "reregister"); err != nil {
		t.Fatal(err)
	}
}
