package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func intp(n int) *int { return &n }

var member = auth.Principal{UserID: "u2"}

// hostSocketNode is a node that can run every mode, with foreign non-Kindevai containers on its daemon.
func (f *fixture) hostSocketNode(id string, foreign *int) {
	n := workloadsNode(id, 8, 16<<30)
	n.Modes = append(n.Modes, protocol.DockerModeHostSocket)
	n.ForeignContainers = foreign
	f.nodes[id] = n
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
	f.hostSocketNode("clean", intp(0))
	f.hostSocketNode("busy", intp(4))
	f.hostSocketNode("unknown", nil)
	f.hostSocketNode("flagged", intp(0))
	if err := f.svc.SetCriticalApps(t.Context(), owner, "flagged", true); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   DeployInput
		want error
	}{
		{"public repository", hostSocketDeploy("clean", 1, true), domain.ErrPublicRepository},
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
	f.hostSocketNode("nodec", intp(0))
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
	f.gh.err = ErrGitHubNotFound
	if err := f.svc.HandleDeleteRunner(t.Context(), delivery(msgs[0])); err != nil {
		t.Fatalf("already gone on GitHub: %v", err)
	}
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
