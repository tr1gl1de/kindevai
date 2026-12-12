package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func intp(n int) *int { return &n }

var member = auth.Principal{UserID: "u2"}

// hostSocketNode is a node that can run every mode whose agent just reported foreign non-Kindevai containers.
func (f *fixture) hostSocketNode(t *testing.T, id string, foreign *int) {
	t.Helper()
	n := workloadsNode(id, 8, 16<<30)
	n.Modes = append(n.Modes, protocol.DockerModeHostSocket)
	f.nodes[id] = n
	if err := f.svc.Status(t.Context(), id, protocol.WorkloadsStatus{ForeignContainers: foreign}); err != nil {
		t.Fatal(err)
	}
}

func hostSocketDeploy(node string, repo int64, confirm bool) DeployInput {
	return DeployInput{NodeIDs: []string{node}, Count: 1, RepositoryID: repo, ConfirmCriticalApps: confirm,
		Spec: SpecInput{DockerMode: protocol.DockerModeHostSocket, TrustedHostSocket: true, CPUMillis: 1000, MemoryBytes: 1 << 30}}
}

// AC (KIN-217): host-socket only as an explicit trusted opt-in, never for a public repository, refused on a node
// hosting third-party applications (Owner flag, foreign containers, or an unknown count) unless confirmed.
func TestHostSocketDeployGuards(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_ = f.repo.SaveRepository(t.Context(), domain.Repository{ID: 7, InstallationID: 9, FullName: "acme/secret", Private: true, SyncedAt: t0})
	f.hostSocketNode(t, "clean", intp(0))
	f.hostSocketNode(t, "busy", intp(4))
	f.hostSocketNode(t, "unknown", nil)
	f.hostSocketNode(t, "flagged", intp(0))
	if err := f.svc.SetCriticalApps(t.Context(), owner, "flagged", true); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   DeployInput
		want error
	}{
		{"public repository", hostSocketDeploy("clean", 3, true), domain.ErrPublicRepository},
		{"foreign containers", hostSocketDeploy("busy", 7, false), domain.ErrCriticalApps},
		{"unknown count", hostSocketDeploy("unknown", 7, false), domain.ErrCriticalApps},
		{"flagged node", hostSocketDeploy("flagged", 7, false), domain.ErrCriticalApps},
	}
	for _, c := range cases {
		if _, err := f.svc.Deploy(t.Context(), owner, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	untrusted := hostSocketDeploy("clean", 7, false)
	untrusted.Spec.TrustedHostSocket = false
	var ve *domain.ValidationError
	if _, err := f.svc.Deploy(t.Context(), owner, untrusted); !errors.As(err, &ve) {
		t.Errorf("host-socket without the trusted opt-in: %v", err)
	}
	if _, err := f.svc.Deploy(t.Context(), owner, hostSocketDeploy("clean", 7, false)); err != nil {
		t.Fatalf("clean node: %v", err)
	}
	// The count is the agent's latest (with every status): a stale one is unknown, so protected.
	f.now = f.now.Add(domain.ForeignFresh + time.Minute)
	if _, err := f.svc.Deploy(t.Context(), owner, hostSocketDeploy("clean", 7, false)); !errors.Is(err, domain.ErrCriticalApps) {
		t.Fatalf("stale count: %v", err)
	}
	f.hostSocketNode(t, "clean", intp(0))
	for _, n := range []string{"busy", "flagged", "unknown"} {
		if _, err := f.svc.Deploy(t.Context(), owner, hostSocketDeploy(n, 7, true)); err != nil {
			t.Fatalf("%s confirmed: %v", n, err)
		}
	}
	// The confirmation is audited with the deploy.
	confirmed := 0
	for _, e := range f.audit.entries {
		if e.Kind == KindDeployed && e.Details["confirmCriticalApps"] == "true" {
			confirmed++
		}
	}
	if confirmed != 3 {
		t.Fatalf("%d confirmed deploys audited", confirmed)
	}
	// Other modes are not gated by the node's applications.
	if _, err := f.svc.Deploy(t.Context(), owner, DeployInput{NodeIDs: []string{"busy"}, Count: 1, RepositoryID: 1,
		Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30}}); err != nil {
		t.Fatalf("dind on a busy node: %v", err)
	}
}

// The Owner's flag is audited and shown with every mode's risk profile.
func TestCriticalAppsFlagAndDockerModes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.hostSocketNode(t, "nodec", intp(0))
	v, err := f.svc.DockerModes(t.Context(), owner, "nodec")
	if err != nil {
		t.Fatal(err)
	}
	if v.CriticalApps || v.ForeignContainers == nil || *v.ForeignContainers != 0 || v.Protected || len(v.Modes) != 3 {
		t.Fatalf("view %+v", v)
	}
	if err := f.svc.SetCriticalApps(t.Context(), owner, "nodec", true); err != nil {
		t.Fatal(err)
	}
	v, _ = f.svc.DockerModes(t.Context(), owner, "nodec")
	if !v.CriticalApps || !v.Protected || v.CriticalAppsBy != owner.UserID || !v.Modes[2].NeedsConfirmation {
		t.Fatalf("flagged view %+v", v)
	}
	if f.audit.count(KindCriticalAppsChanged) != 1 {
		t.Fatalf("audit %v", f.audit.kinds())
	}
	if err := f.svc.SetCriticalApps(t.Context(), owner, "nope", true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}
	if err := f.svc.SetCriticalApps(t.Context(), member, "nodec", false); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := f.svc.DockerModes(t.Context(), member, "nodec"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member view: %v", err)
	}
}

// KIN-213 gap (a): a removed runner whose GitHub registration may survive (the agent gave up unregistering) is
// deleted on GitHub through the outbox; a registration already gone is fine, an outage is retried.
func TestRemovedRunnerRegistrationIsDeletedOnGitHub(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	f.gh.runners[1] = []GitHubRunner{{ID: 55, Name: rs[0].Name}}
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 55},
		protocol.WorkloadRunnerStatus{ID: rs[1].ID, Actual: protocol.ActualIdle})
	for _, r := range rs {
		if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRemove); err != nil {
			t.Fatal(err)
		}
	}
	applies := f.cmds.applies(t, "nodea")
	f.status(t, "nodea", applies[len(applies)-1].Generation)
	msgs := f.out.topic(TopicDeleteRunner)
	if len(msgs) != 1 {
		t.Fatalf("%d delete messages (only the registered runner needs one)", len(msgs))
	}
	if strings.Contains(string(msgs[0].Payload), f.gh.token) {
		t.Fatal("payload carries a token")
	}
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err != nil {
		t.Fatal(err)
	}
	if !contains(f.gh.calls, "delete runner 55") {
		t.Fatalf("calls %v", f.gh.calls)
	}
	// An id that names another runner of the repository (a rewritten .runner file) is never deleted.
	f.gh.runners[1] = []GitHubRunner{{ID: 55, Name: "owners-own-runner"}}
	f.gh.calls = nil
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err != nil || contains(f.gh.calls, "delete runner") {
		t.Fatalf("deleted another runner: %v %v", err, f.gh.calls)
	}
	f.gh.runners[1] = nil // already gone on GitHub
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err != nil || contains(f.gh.calls, "delete runner") {
		t.Fatalf("already gone on GitHub: %v %v", err, f.gh.calls)
	}
	f.gh.runners[1] = []GitHubRunner{{ID: 55, Name: rs[0].Name}}
	f.gh.err = ErrGitHubRateLimited
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err == nil {
		t.Fatal("a rate-limited delete must be retried")
	}
	f.gh.err = ErrGitHubPermission
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err != nil {
		t.Fatalf("a permission failure is audited, not retried: %v", err)
	}
	if f.audit.count(KindGitHubCallFailed) == 0 {
		t.Fatal("failed delete not audited")
	}
}

// KIN-213 gap (b): the agent reports registration_lost (its config volume is gone, or GitHub deleted the runner)
// while the Control Plane still counts the runner registered: the Control Plane sends reregister itself, once.
func TestRegistrationLostReportSendsReregister(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 55})
	lost := protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualFailed, Reason: protocol.ReasonRegistrationLost,
		GitHubRunnerID: 55}
	f.status(t, "nodea", 1, lost)
	f.status(t, "nodea", 1, lost)
	acts := f.cmds.actions("nodea")
	if len(acts) != 1 || acts[0].Op != domain.OpReregister || acts[0].RunnerID != r.ID {
		t.Fatalf("actions %+v", acts)
	}
	got, _ := f.repo.Runner(t.Context(), r.ID)
	if got.Op == nil || got.Op.Kind != domain.OpReregister || !got.TokenAllowed(protocol.TokenRegistration, f.now) {
		t.Fatalf("runner %+v: the reregister must lock it and allow a registration token", got.Op)
	}
	var sys bool
	for _, e := range f.audit.entries {
		if e.Kind == KindOperation && e.Details["op"] == domain.OpReregister && e.Actor == auditapp.System() {
			sys = true
		}
	}
	if !sys {
		t.Fatal("automatic reregister not audited as the system")
	}
	// Done; a new loss within the quiet period does not loop.
	_ = f.svc.Status(t.Context(), "nodea", protocol.WorkloadsStatus{Generation: 1, Runners: []protocol.WorkloadRunnerStatus{
		{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 56}}, Actions: []protocol.WorkloadActionResult{
		{ActionID: acts[0].ActionID, RunnerID: r.ID, Result: protocol.ActionDone}}})
	f.status(t, "nodea", 1, lost)
	if n := len(f.cmds.actions("nodea")); n != 1 {
		t.Fatalf("%d reregisters within the quiet period", n)
	}
	f.now = f.now.Add(AutoReregisterQuiet + time.Minute)
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 56})
	f.status(t, "nodea", 1, lost)
	if n := len(f.cmds.actions("nodea")); n != 2 {
		t.Fatalf("%d reregisters after the quiet period", n)
	}
}

// Review finding: a reregister that cannot be sent never undoes the status it came with, and is tried again.
func TestFailedAutoReregisterKeepsTheStatus(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 55})
	f.cmds.fail = errors.New("command log full")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualFailed,
		Reason: protocol.ReasonRegistrationLost, GitHubRunnerID: 55})
	got, _ := f.repo.Runner(t.Context(), r.ID)
	if got.Status.Reason != protocol.ReasonRegistrationLost {
		t.Fatalf("status lost with the failed reregister: %+v", got.Status)
	}
	// A real transaction rolls the failed operation's lock back; the fake one cannot.
	got.Op = nil
	_ = f.repo.SaveRunner(t.Context(), got)
	f.cmds.fail = nil
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualFailed,
		Reason: protocol.ReasonRegistrationLost, GitHubRunnerID: 55})
	if acts := f.cmds.actions("nodea"); len(acts) != 1 || acts[0].Op != domain.OpReregister {
		t.Fatalf("reregister not retried: %+v", acts)
	}
}

// Review finding: a host-socket runner whose repository turns public is disabled (alert, audit) and cannot be
// started again while it is public.
func TestHostSocketRunnerOfARepositoryTurnedPublicIsDisabled(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	secret := domain.Repository{ID: 7, InstallationID: 9, FullName: "acme/secret", Private: true, SyncedAt: t0}
	_ = f.repo.SaveRepository(t.Context(), secret)
	f.hostSocketNode(t, "nodec", intp(0))
	rs, err := f.svc.Deploy(t.Context(), owner, hostSocketDeploy("nodec", 7, false))
	if err != nil {
		t.Fatal(err)
	}
	public := secret
	public.Private = false
	f.gh.repos = []domain.Repository{public, {ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}, {ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.repo.Runner(t.Context(), rs[0].ID)
	if got.Desired != domain.DesiredDisabled || got.Status.Reason != domain.ReasonPublicRepository {
		t.Fatalf("runner %+v %+v", got.Desired, got.Status)
	}
	if applies := f.cmds.applies(t, "nodec"); applies[len(applies)-1].Runners[0].Desired != protocol.DesiredDisabled {
		t.Fatal("the node was not told")
	}
	if len(f.out.topic(TopicAlertRaised)) == 0 {
		t.Fatal("no alert")
	}
	if _, err := f.svc.Operate(t.Context(), owner, rs[0].ID, domain.OpStart); !errors.Is(err, domain.ErrPublicRepository) {
		t.Fatalf("start while public: %v", err)
	}
}
