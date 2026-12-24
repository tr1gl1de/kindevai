package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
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
	if stored.Gone || f.svc.Blocked(t.Context(), stored) == nil {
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
	// The delete is kept as a dead letter, to be retried once the suspension ends.
	if err := f.svc.HandleDeleteRunner(t.Context(), messaging.Delivery{Topic: TopicDeleteRunner,
		Payload: []byte(`{"runnerId":"` + registered.ID + `","name":"` + registered.Name + `","repoId":1,"githubRunnerId":11}`)}); !messaging.IsPermanent(err) || !errors.Is(err, ErrGitHubSuspended) {
		t.Fatalf("the queued delete: %v", err)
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
	if f.svc.Blocked(t.Context(), stored) != nil {
		t.Fatal("still suspended")
	}
	if _, err := f.svc.Operate(t.Context(), owner, registered.ID, "reregister"); err != nil {
		t.Fatal(err)
	}
}

// KIN-621: a delete refused for the installation is kept like one refused for a suspension, with the reason, also
// before a sync has noticed the refusal.
func TestADeleteRefusedForAnInstallationIsKept(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		listed domain.Suspensions
		err    error
		reason string
	}{
		"listed":     {domain.Suspensions{{InstallationID: 9, Account: "acme", Refusal: domain.RefusalIPAllowList}}, ErrGitHubPermission, "installation_ip_allow_list"},
		"not listed": {nil, ErrGitHubRefused, "installation_forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			r := f.deploy(t, 1, 1, "nodea")[0]
			if f.gh.suspended = c.listed; c.listed != nil {
				if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
					t.Fatal(err)
				}
			}
			f.gh.err = c.err
			err := f.svc.HandleDeleteRunner(t.Context(), messaging.Delivery{Topic: TopicDeleteRunner,
				Payload: []byte(`{"runnerId":"` + r.ID + `","name":"` + r.Name + `","repoId":1,"githubRunnerId":11}`)})
			if !messaging.IsPermanent(err) {
				t.Fatalf("the delete is not kept: %v", err)
			}
			i := slices.IndexFunc(f.audit.entries, func(e auditapp.Entry) bool { return e.Kind == KindGitHubCallFailed })
			if i < 0 || f.audit.entries[i].Details["reason"] != c.reason {
				t.Fatalf("audit %+v", f.audit.entries)
			}
		})
	}
}

// suspendedNow lists the ids of the repositories the service counts as suspended.
func suspendedNow(t *testing.T, f *fixture) string {
	t.Helper()
	repos, err := f.repo.Repositories(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range repos {
		switch {
		case r.Gone:
			out = append(out, fmt.Sprintf("%d gone", r.ID))
		case f.svc.Blocked(t.Context(), r) != nil:
			out = append(out, fmt.Sprintf("%d suspended", r.ID))
		}
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

var (
	acme = domain.Suspension{InstallationID: 9, Account: "acme"}
	beta = domain.Suspension{InstallationID: 10, Account: "beta"}
)

// withBeta adds repository 4, of a second installation.
func withBeta(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.gh.app = 42
	if err := f.repo.SaveRepository(t.Context(), domain.Repository{ID: 4, InstallationID: 10, FullName: "beta/app", Private: true}); err != nil {
		t.Fatal(err)
	}
	return f
}

// A restarted Control Plane knows of no suspension until GitHub told it again, even by a listing that then fails.
func TestSuspensionsAfterARestart(t *testing.T) {
	t.Parallel()
	f := withBeta(t)
	if got := suspendedNow(t, f); got != "" {
		t.Fatalf("before the first sync: %s", got)
	}
	sync := func(found domain.Suspensions) {
		t.Helper()
		f.gh.suspended, f.gh.listErr = found, ErrGitHubUnavailable
		if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); !errors.Is(err, ErrGitHubUnavailable) {
			t.Fatalf("a failed listing: %v", err)
		}
	}
	sync(domain.Suspensions{acme})
	if got, want := suspendedNow(t, f), "1 suspended, 2 suspended, 3 suspended"; got != want {
		t.Fatalf("after a failed listing: %s", got)
	}
	// A partial list adds to what is known and never replaces it.
	sync(domain.Suspensions{beta})
	sync(nil)
	if got, want := suspendedNow(t, f), "1 suspended, 2 suspended, 3 suspended, 4 suspended"; got != want {
		t.Fatalf("after partial lists: %s", got)
	}
}

func TestSuspensionsBelongToTheirApp(t *testing.T) {
	t.Parallel()
	f := withBeta(t)
	f.gh.suspended = domain.Suspensions{acme, beta}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if got, want := suspendedNow(t, f), "1 suspended, 2 suspended, 3 suspended, 4 suspended"; got != want {
		t.Fatalf("all installations suspended: %s", got)
	}
	f.gh.app = 43
	if got := suspendedNow(t, f); got != "" {
		t.Fatalf("another App is in use: %s", got)
	}
	// Its failed listing does not inherit the replaced App's installations.
	f.gh.suspended, f.gh.listErr = domain.Suspensions{beta}, ErrGitHubUnavailable
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err == nil {
		t.Fatal("a failed listing succeeded")
	}
	if got, want := suspendedNow(t, f), "4 suspended"; got != want {
		t.Fatalf("the new App: %s", got)
	}
}

// beta's App is uninstalled while acme's is suspended: only beta's repository is gone.
func TestAnInstallationRemovedWhileAnotherIsSuspended(t *testing.T) {
	t.Parallel()
	f := withBeta(t)
	f.gh.suspended = domain.Suspensions{acme}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	if got, want := suspendedNow(t, f), "1 suspended, 2 suspended, 3 suspended, 4 gone"; got != want {
		t.Fatalf("%s", got)
	}
}

// Syncs are delivered one after another, so an older one never restores an older list; the one at the start has a key
// of its own, whatever the current slot holds.
func TestSyncsAreOrderedAndTheStartOneIsNeverADuplicate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.svc.ScheduleSync(t.Context()); err != nil {
		t.Fatal(err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	f.svc.RunSync(ended)
	if err := f.svc.SyncRepositories(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RefreshRepositories(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	msgs := f.out.topic(TopicSync)
	if len(msgs) != 4 {
		t.Fatalf("%d syncs queued", len(msgs))
	}
	for _, m := range msgs {
		if m.OrderingKey == "" || m.OrderingKey != msgs[0].OrderingKey {
			t.Fatalf("ordering key %q of %+v", m.OrderingKey, m)
		}
	}
}
