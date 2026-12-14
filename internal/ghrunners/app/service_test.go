package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// AC: deploy N on several nodes of one repository, and different repositories on one node.
func TestDeployAcrossNodesAndRepositories(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	first := f.deploy(t, 1, 2, "nodea", "nodeb")
	if len(first) != 4 {
		t.Fatalf("deployed %d runners, want 2 per node", len(first))
	}
	f.deploy(t, 2, 1, "nodea")

	a := f.cmds.applies(t, "nodea")
	if len(a) != 2 || a[0].Generation != 1 || a[1].Generation != 2 {
		t.Fatalf("node a applies: %+v", a)
	}
	repos := map[string]int{}
	for _, r := range a[1].Runners {
		repos[r.Repository.FullName]++
		if r.Desired != protocol.DesiredEnabled || r.Image != DefaultImage || r.SidecarImage != DefaultSidecarImage ||
			r.Resources.CPUMillis != 1000 || len(r.Labels) == 0 {
			t.Fatalf("runner spec %+v", r)
		}
	}
	if repos["acme/app"] != 2 || repos["acme/lib"] != 1 {
		t.Fatalf("node a runs %v", repos)
	}
	if b := f.cmds.applies(t, "nodeb"); len(b) != 1 || len(b[0].Runners) != 2 {
		t.Fatalf("node b applies: %+v", b)
	}
	names := map[string]bool{}
	for _, r := range append(a[1].Runners, f.cmds.applies(t, "nodeb")[0].Runners...) {
		if names[r.Name] {
			t.Fatalf("duplicate runner name %s", r.Name)
		}
		names[r.Name] = true
	}
	if got := f.audit.count(KindDeployed); got != 5 {
		t.Fatalf("%d deploy audit entries", got)
	}
}

// AC: oversubscription without the confirmation flag is refused (409 in the API).
func TestDeployOversubscriptionNeedsConfirmation(t *testing.T) {
	t.Parallel()
	f := newFixture(t) // nodes: 8 CPUs, 16 GiB
	in := DeployInput{NodeIDs: []string{"nodea"}, Count: 3, RepositoryID: 1,
		Spec: SpecInput{CPUMillis: 3000, MemoryBytes: 2 << 30}}
	if _, err := f.svc.Deploy(t.Context(), owner, in); !errors.Is(err, domain.ErrOversubscribed) {
		t.Fatalf("err = %v", err)
	}
	if rs, _ := f.repo.Runners(t.Context(), ""); len(rs) != 0 || len(f.cmds.sent) != 0 {
		t.Fatal("a refused deploy left runners or commands behind")
	}
	in.ConfirmOversubscription = true
	if _, err := f.svc.Deploy(t.Context(), owner, in); err != nil {
		t.Fatal(err)
	}
	// Growing a runner beyond the node needs the confirmation too.
	rs, _ := f.repo.Runners(t.Context(), "nodea")
	mem := int64(15 << 30)
	if _, err := f.svc.Update(t.Context(), owner, rs[0].ID, UpdateInput{MemoryBytes: &mem}); !errors.Is(err, domain.ErrOversubscribed) {
		t.Fatalf("update err = %v", err)
	}
}

func TestDeployRefusals(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.nodes["plain"] = NodeInfo{ID: "plain", Approved: true}
	f.nodes["pending"] = NodeInfo{ID: "pending", Workloads: true, Modes: []string{protocol.DockerModeDind}}
	_ = f.repo.SaveRepository(t.Context(), domain.Repository{ID: 3, InstallationID: 9, FullName: "acme/old", Gone: true})
	base := DeployInput{NodeIDs: []string{"nodea"}, Count: 1, RepositoryID: 1}
	cases := []struct {
		name string
		edit func(*DeployInput)
		want error // nil: a validation error
	}{
		{"no workloads", func(in *DeployInput) { in.NodeIDs = []string{"plain"} }, domain.ErrWorkloadsUnsupported},
		{"not approved", func(in *DeployInput) { in.NodeIDs = []string{"pending"} }, domain.ErrNodeUnavailable},
		{"unknown node", func(in *DeployInput) { in.NodeIDs = []string{"nope"} }, domain.ErrNotFound},
		{"unknown repo", func(in *DeployInput) { in.RepositoryID = 99 }, domain.ErrRepoUnavailable},
		{"gone repo", func(in *DeployInput) { in.RepositoryID = 3 }, domain.ErrRepoUnavailable},
		{"mode unsupported", func(in *DeployInput) {
			in.Spec.DockerMode, in.Spec.TrustedHostSocket = protocol.DockerModeHostSocket, true
		}, domain.ErrWorkloadsUnsupported},
		{"too many", func(in *DeployInput) { in.Count = 17 }, nil},
		{"bad label", func(in *DeployInput) { in.Spec.Labels = []string{"no spaces"} }, nil},
		{"bad image", func(in *DeployInput) { in.Spec.Image = "ubuntu:latest" }, nil},
		{"host socket untrusted", func(in *DeployInput) { in.Spec.DockerMode = protocol.DockerModeHostSocket }, nil},
		{"duplicate nodes", func(in *DeployInput) { in.NodeIDs = []string{"nodea", "nodea"} }, nil},
	}
	for _, c := range cases {
		in := base
		c.edit(&in)
		_, err := f.svc.Deploy(t.Context(), owner, in)
		var ve *domain.ValidationError
		if c.want == nil && !errors.As(err, &ve) || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	// 16 runners per node at most.
	big := base
	big.Count, big.ConfirmOversubscription = 16, true
	if _, err := f.svc.Deploy(t.Context(), owner, big); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Deploy(t.Context(), owner, base); !errors.Is(err, domain.ErrNodeFull) {
		t.Fatalf("17th runner: %v", err)
	}
}

func TestOwnerOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	member := auth.Principal{UserID: "u2"}
	if _, err := f.svc.Deploy(t.Context(), member, DeployInput{NodeIDs: []string{"nodea"}, Count: 1, RepositoryID: 1}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("deploy: %v", err)
	}
	if _, err := f.svc.List(t.Context(), member, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("list: %v", err)
	}
	if _, err := f.svc.Operate(t.Context(), member, "x", domain.OpStop); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operate: %v", err)
	}
	if _, err := f.svc.SetPolicy(t.Context(), member, "nodea", DefaultPolicy(), Budget{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("policy: %v", err)
	}
}

// AC: the registration token is never written to the database or the outbox.
func TestTokenIsNeverStored(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	req := protocol.WorkloadsTokenRequest{RequestID: "req1", RunnerID: r.ID, Kind: protocol.TokenRegistration}
	if err := f.svc.TokenRequest(t.Context(), "nodea", req); err != nil {
		t.Fatal(err)
	}
	if len(f.gh.calls) != 0 {
		t.Fatal("GitHub was called on the agent's connection")
	}
	msgs := f.out.topic(TopicToken)
	if len(msgs) != 1 {
		t.Fatalf("%d token messages queued", len(msgs))
	}
	if err := f.svc.HandleToken(t.Context(), delivery(msgs[0])); err != nil {
		t.Fatal(err)
	}
	live := f.liveMsgs("nodea")
	if len(live) != 1 || live[0].Type != protocol.TypeWorkloadsToken {
		t.Fatalf("live: %+v", live)
	}
	tok := live[0].Payload.(protocol.WorkloadsToken)
	if tok.Token != f.gh.token || tok.RequestID != "req1" || tok.ExpiresAt != t0.Add(time.Hour).Unix() {
		t.Fatalf("answer %+v", tok)
	}
	// Nothing stored anywhere carries it: outbox payloads, the command log, the audit, the runner rows.
	var stored []string
	for _, m := range f.out.msgs {
		stored = append(stored, string(m.Payload), m.Key)
	}
	for _, c := range f.cmds.sent {
		stored = append(stored, string(c.Body))
	}
	for _, e := range f.audit.entries {
		b, _ := json.Marshal(e)
		stored = append(stored, string(b))
	}
	rs, _ := f.repo.Runners(t.Context(), "")
	b, _ := json.Marshal(rs)
	stored = append(stored, string(b))
	if contains(stored, f.gh.token) {
		t.Fatal("the registration token was stored")
	}

	// Another node cannot get a token for this runner; a GitHub failure is answered with its code.
	if err := f.svc.TokenRequest(t.Context(), "nodeb", protocol.WorkloadsTokenRequest{RequestID: "req2", RunnerID: r.ID,
		Kind: protocol.TokenRegistration}); err != nil {
		t.Fatal(err)
	}
	if got := f.liveMsgs("nodeb"); len(got) != 1 || got[0].Payload.(protocol.WorkloadsToken).Code != protocol.TokenCodeUnknownRunner {
		t.Fatalf("foreign runner: %+v", got)
	}
	f.gh.err = ErrGitHubPermission
	_ = f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: "req3", RunnerID: r.ID, Kind: protocol.TokenRegistration})
	if err := f.svc.HandleToken(t.Context(), delivery(f.out.topic(TopicToken)[1])); err != nil {
		t.Fatal(err)
	}
	if got := f.liveMsgs("nodea"); got[1].Payload.(protocol.WorkloadsToken).Code != protocol.TokenCodeNotPermitted {
		t.Fatalf("permission: %+v", got[1])
	}
	if f.audit.count(KindGitHubCallFailed) != 1 {
		t.Fatal("the GitHub failure was not audited")
	}
}

// A node cannot ask for tokens its runner's state does not justify, nor flood GitHub with requests.
func TestTokenRequestsAreCheckedAndLimited(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 5})
	code := func(i int) string { return f.liveMsgs("nodea")[i].Payload.(protocol.WorkloadsToken).Code }
	for i, kind := range []string{protocol.TokenRemove, protocol.TokenRegistration} { // healthy and registered
		_ = f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: "q" + kind, RunnerID: r.ID, Kind: kind})
		if code(i) != protocol.TokenCodeNotPermitted {
			t.Fatalf("%s token for a healthy runner: %q", kind, code(i))
		}
	}
	if len(f.out.topic(TopicToken)) != 0 {
		t.Fatal("a refused request reached GitHub's queue")
	}
	// Re-registering justifies both; removal justifies a remove token.
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpReregister); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{protocol.TokenRemove, protocol.TokenRegistration} {
		_ = f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: "r" + kind, RunnerID: r.ID, Kind: kind})
	}
	if n := len(f.out.topic(TopicToken)); n != 2 {
		t.Fatalf("%d token jobs during reregister", n)
	}
	for i := range MaxNodeRequests {
		_ = f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: fmt.Sprintf("x%d", i), RunnerID: r.ID,
			Kind: protocol.TokenRegistration})
	}
	live := f.liveMsgs("nodea")
	if last := live[len(live)-1].Payload.(protocol.WorkloadsToken); last.Code != protocol.TokenCodeRateLimited {
		t.Fatalf("over the limit: %+v", last)
	}
	if n := len(f.out.topic(TopicToken)); n != MaxNodeRequests {
		t.Fatalf("%d token jobs queued, limit %d", n, MaxNodeRequests)
	}
	f.now = f.now.Add(RequestWindow)
	_ = f.svc.TokenRequest(t.Context(), "nodea", protocol.WorkloadsTokenRequest{RequestID: "later", RunnerID: r.ID, Kind: protocol.TokenRegistration})
	if n := len(f.out.topic(TopicToken)); n != MaxNodeRequests+1 {
		t.Fatal("the next window was refused")
	}
}

func TestLabelsRequest(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	// Not registered yet: runner_not_found without calling GitHub.
	_ = f.svc.LabelsRequest(t.Context(), "nodea", protocol.WorkloadsLabelsRequest{RequestID: "l1", RunnerID: r.ID, Op: protocol.LabelsRemove})
	if err := f.svc.HandleLabels(t.Context(), delivery(f.out.topic(TopicLabels)[0])); err != nil {
		t.Fatal(err)
	}
	if got := f.liveMsgs("nodea")[0].Payload.(protocol.WorkloadsLabelsResult); got.OK || got.Code != protocol.LabelsCodeRunnerNotFound {
		t.Fatalf("unregistered: %+v", got)
	}
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 77})
	f.gh.runners[1] = []GitHubRunner{{ID: 77, Name: r.Name}}
	_ = f.svc.LabelsRequest(t.Context(), "nodea", protocol.WorkloadsLabelsRequest{RequestID: "l2", RunnerID: r.ID, Op: protocol.LabelsRemove})
	_ = f.svc.HandleLabels(t.Context(), delivery(f.out.topic(TopicLabels)[1]))
	_ = f.svc.LabelsRequest(t.Context(), "nodea", protocol.WorkloadsLabelsRequest{RequestID: "l3", RunnerID: r.ID, Op: protocol.LabelsRestore})
	_ = f.svc.HandleLabels(t.Context(), delivery(f.out.topic(TopicLabels)[2]))
	live := f.liveMsgs("nodea")
	for _, m := range live[1:] {
		if res := m.Payload.(protocol.WorkloadsLabelsResult); !res.OK || res.Validate() != nil {
			t.Fatalf("labels result %+v", res)
		}
	}
	if strings.Join(f.gh.labels[77], ",") != strings.Join(DefaultLabels, ",") {
		t.Fatalf("restored labels %v", f.gh.labels[77])
	}
}

func (f *fixture) status(t *testing.T, node string, gen int64, rs ...protocol.WorkloadRunnerStatus) {
	t.Helper()
	st := protocol.WorkloadsStatus{Generation: gen, Runners: rs}
	if err := f.svc.Status(t.Context(), node, st); err != nil {
		t.Fatal(err)
	}
}

// AC: sync — a runner deleted on GitHub becomes registration_lost; a renamed repository is updated by its id.
func TestSyncRegistrationLostAndRename(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 11},
		protocol.WorkloadRunnerStatus{ID: rs[1].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 12})
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/renamed", Private: true}, {ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	f.gh.runners[1] = []GitHubRunner{{ID: 12, Name: rs[1].Name}} // 11 was deleted on GitHub
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	lost, _ := f.repo.Runner(t.Context(), rs[0].ID)
	kept, _ := f.repo.Runner(t.Context(), rs[1].ID)
	if lost.Registration != domain.RegistrationLost || lost.Status.Reason != domain.ReasonRegistrationLost || lost.GitHubRunnerID != 0 {
		t.Fatalf("lost runner %+v", lost)
	}
	if kept.Registration != domain.RegistrationRegistered || kept.GitHubRunnerID != 12 {
		t.Fatalf("kept runner %+v", kept)
	}
	if lost.Repo.FullName != "acme/renamed" || kept.Repo.FullName != "acme/renamed" {
		t.Fatalf("rename not applied: %s %s", lost.Repo.FullName, kept.Repo.FullName)
	}
	a := f.cmds.applies(t, "nodea")
	last := a[len(a)-1]
	for _, r := range last.Runners {
		if r.Repository.FullName != "acme/renamed" {
			t.Fatalf("apply still names %s", r.Repository.FullName)
		}
		if r.ID == rs[0].ID && r.GitHubRunnerID != 0 {
			t.Fatal("the lost registration is still sent: the agent would not re-register")
		}
	}
	if f.audit.count(KindRegistrationLost) != 1 || f.audit.count(KindRepoRenamed) != 2 {
		t.Fatalf("audit %v", f.audit.kinds())
	}
	if len(f.out.topic(TopicAlertRaised)) != 1 {
		t.Fatalf("alerts %d", len(f.out.topic(TopicAlertRaised)))
	}
	// A second sync changes nothing more (no duplicate audit, alert or generation).
	gens := len(f.cmds.applies(t, "nodea"))
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	if len(f.cmds.applies(t, "nodea")) != gens || f.audit.count(KindRegistrationLost) != 1 {
		t.Fatal("a repeated sync was not idempotent")
	}

	// The repository disappears from the App: its runners are disabled with repo_unavailable, data kept.
	f.gh.repos = f.gh.repos[1:]
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	kept, _ = f.repo.Runner(t.Context(), rs[1].ID)
	if kept.Desired != domain.DesiredDisabled || kept.Status.Reason != domain.ReasonRepoUnavailable || !kept.Repo.Gone {
		t.Fatalf("gone repo: %+v", kept)
	}
	if got, _ := f.svc.Repositories(t.Context(), owner, ""); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("repositories %+v", got)
	}
}

func TestSyncRateLimitedIsRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.gh.err = ErrGitHubRateLimited
	err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync})
	if err == nil || messaging.IsPermanent(err) {
		t.Fatalf("rate limit must be retried later by the outbox: %v", err)
	}
	f.gh.err = ErrGitHubNotSetUp
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatalf("no app: %v", err)
	}
}

// AC: two conflicting operations on one runner — the second is refused.
func TestConflictingOperationIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpStop); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRestart); !errors.Is(err, domain.ErrOperationInProgress) {
		t.Fatalf("second op: %v", err)
	}
	acts := f.cmds.actions("nodea")
	if len(acts) != 1 || acts[0].Op != protocol.OpStop {
		t.Fatalf("actions %+v", acts)
	}
	// KIN-221: the action expires (with the agent's skew allowance) no later than the operation lock; a node
	// offline longer refuses it instead of acting late.
	if exp := time.UnixMilli(acts[0].ExpiresAt); !exp.Add(protocol.ActionClockSkew).Equal(f.now.Add(domain.OpLockTTL)) {
		t.Fatalf("action expiry %d", acts[0].ExpiresAt)
	}
	a := f.cmds.applies(t, "nodea")
	if !a[len(a)-1].Runners[0].ManualOff {
		t.Fatal("stop did not set manual off in the desired state")
	}
	// The agent's result releases the lock.
	if err := f.svc.Status(t.Context(), "nodea", protocol.WorkloadsStatus{Generation: 2,
		Actions: []protocol.WorkloadActionResult{{ActionID: acts[0].ActionID, RunnerID: r.ID, Result: protocol.ActionDone}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRestart); err != nil {
		t.Fatalf("after the result: %v", err)
	}
	// Bulk reports each runner's outcome.
	res, err := f.svc.Bulk(t.Context(), owner, []string{r.ID, "missing"}, domain.OpDrain)
	if err != nil || !errors.Is(res[0].Error, domain.ErrOperationInProgress) || !errors.Is(res[1].Error, domain.ErrNotFound) {
		t.Fatalf("bulk %+v %v", res, err)
	}
}

func TestStatusGenerationsDecisionsAndRemoval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualSuspended,
		Reason: protocol.ReasonCPUPressure, GitHubRunnerID: 5})
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualSuspended,
		Reason: protocol.ReasonCPUPressure, GitHubRunnerID: 5})
	if n := len(f.out.topic(TopicAlertRaised)); n != 1 {
		t.Fatalf("%d suspended alerts for one suspension", n)
	}
	var p map[string]string
	_ = json.Unmarshal(f.out.topic(TopicAlertRaised)[0].Payload, &p)
	if p["dedupKey"] != "ghrunner.suspended:"+rs[0].ID+":cpu_pressure" {
		t.Fatalf("dedup key %q", p["dedupKey"])
	}
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 5})
	if len(f.out.topic(TopicAlertCleared)) == 0 {
		t.Fatal("recovery did not clear the alert")
	}

	// Governor decisions are stored once and audited.
	d := protocol.GovernorDecision{ID: "d1", At: t0.UnixMilli(), RunnerID: rs[1].ID, Action: protocol.DecisionSuspend,
		Reason: protocol.ReasonMemoryPressure}
	for range 2 {
		if err := f.svc.Status(t.Context(), "nodea", protocol.WorkloadsStatus{Generation: 1, Decisions: []protocol.GovernorDecision{d}}); err != nil {
			t.Fatal(err)
		}
	}
	if f.audit.count(KindAutoSuspended) != 1 {
		t.Fatalf("audit %v", f.audit.kinds())
	}

	// Remove: the runner goes only when a report of the removing generation no longer lists it.
	if _, err := f.svc.Operate(t.Context(), owner, rs[1].ID, domain.OpRemove); err != nil {
		t.Fatal(err)
	}
	gen := f.cmds.applies(t, "nodea")[1].Generation
	f.status(t, "nodea", gen-1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle})
	if _, err := f.repo.Runner(t.Context(), rs[1].ID); err != nil {
		t.Fatal("a report of an older generation removed the runner")
	}
	f.status(t, "nodea", gen, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle})
	if _, err := f.repo.Runner(t.Context(), rs[1].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("removed runner still stored: %v", err)
	}
	// A stale report (older generation than already reported) does not overwrite the actual state.
	f.status(t, "nodea", gen-1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualFailed})
	if r, _ := f.repo.Runner(t.Context(), rs[0].ID); r.Status.Actual != protocol.ActualIdle {
		t.Fatalf("stale report applied: %s", r.Status.Actual)
	}
	if f.audit.count(KindRemoved) != 1 {
		t.Fatal("removal not audited")
	}
	// Reports cannot touch another node's runners.
	f.status(t, "nodeb", 99, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualFailed})
	if r, _ := f.repo.Runner(t.Context(), rs[0].ID); r.Status.Actual != protocol.ActualIdle {
		t.Fatal("another node's report changed the runner")
	}
}

func TestPolicyAndBudget(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	v, err := f.svc.Policy(t.Context(), owner, "nodea")
	if err != nil || !v.Default || v.Policy.Suspend.CPUAbovePercent != 85 {
		t.Fatalf("default policy %+v %v", v, err)
	}
	p := DefaultPolicy()
	p.Suspend.CPUAbovePercent = 90
	if _, err := f.svc.SetPolicy(t.Context(), owner, "nodea", p, Budget{CPUMillis: 2000}); err != nil {
		t.Fatal(err)
	}
	a := f.cmds.applies(t, "nodea")
	if len(a) != 1 || a[0].Policy.Suspend.CPUAbovePercent != 90 || a[0].Budget.CPUMillis != 2000 {
		t.Fatalf("policy apply %+v", a)
	}
	bad := p
	bad.Recovery.CPUBelowPercent = 95 // recovery above suspend
	var ve *domain.ValidationError
	if _, err := f.svc.SetPolicy(t.Context(), owner, "nodea", bad, Budget{}); !errors.As(err, &ve) {
		t.Fatalf("invalid policy: %v", err)
	}
	// The budget now caps the node: 2 CPUs.
	if _, err := f.svc.Deploy(t.Context(), owner, DeployInput{NodeIDs: []string{"nodea"}, Count: 3, RepositoryID: 1,
		Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30}}); !errors.Is(err, domain.ErrOversubscribed) {
		t.Fatalf("budget: %v", err)
	}
	f.deploy(t, 1, 2, "nodea")
	b, err := f.svc.Budget(t.Context(), owner, "nodea")
	if err != nil || b.Capacity.Source != domain.CapacityBudget || b.Allocated.CPUMillis != 2000 || b.Runners != 2 {
		t.Fatalf("budget %+v %v", b, err)
	}
}

func TestLogs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	v, err := f.svc.RequestLogs(t.Context(), owner, r.ID, 100)
	if err != nil || !v.Pending {
		t.Fatalf("%+v %v", v, err)
	}
	// An answer from another node, or for another action, is dropped.
	_ = f.svc.RecordLogs(t.Context(), "nodeb", protocol.WorkloadsLogs{ActionID: v.ActionID, RunnerID: r.ID, Data: "x"})
	_ = f.svc.RecordLogs(t.Context(), "nodea", protocol.WorkloadsLogs{ActionID: "other", RunnerID: r.ID, Data: "x"})
	if got, _ := f.svc.Logs(t.Context(), owner, r.ID); !got.Pending {
		t.Fatal("a foreign answer was taken")
	}
	_ = f.svc.RecordLogs(t.Context(), "nodea", protocol.WorkloadsLogs{ActionID: v.ActionID, RunnerID: r.ID, Data: "hello"})
	if got, _ := f.svc.Logs(t.Context(), owner, r.ID); got.Pending || got.Data != "hello" {
		t.Fatalf("logs %+v", got)
	}
}

func TestScheduleSyncOncePerSlot(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	_ = f.svc.ScheduleSync(t.Context())
	_ = f.svc.ScheduleSync(t.Context())
	if n := len(f.out.topic(TopicSync)); n != 1 {
		t.Fatalf("%d syncs queued in one slot", n)
	}
	f.now = f.now.Add(SyncInterval)
	_ = f.svc.ScheduleSync(t.Context())
	if n := len(f.out.topic(TopicSync)); n != 2 {
		t.Fatalf("%d syncs after the next slot", n)
	}
}

// Review findings (KIN-214): bogus generations, foreign decisions, sync races and robustness, retries.
func TestStatusOfAGenerationNeverSentIsIgnored(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1_000_000, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualFailed})
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle})
	if got, _ := f.repo.Runner(t.Context(), r.ID); got.Status.Actual != protocol.ActualIdle {
		t.Fatalf("a bogus generation froze the runner: %s", got.Status.Actual)
	}
}

func TestDecisionsNeverNameAnotherNodesRunner(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	b := f.deploy(t, 1, 1, "nodeb")[0]
	f.deploy(t, 1, 1, "nodea")
	_ = f.svc.Status(t.Context(), "nodea", protocol.WorkloadsStatus{Generation: 1, Decisions: []protocol.GovernorDecision{
		{ID: "d1", At: t0.UnixMilli(), RunnerID: b.ID, Action: protocol.DecisionSuspend, Reason: protocol.ReasonCPUPressure}}})
	ds, _ := f.svc.Decisions(t.Context(), owner, "nodea", 0)
	if len(ds) != 1 || ds[0].RunnerID != "" {
		t.Fatalf("decisions %+v", ds)
	}
	for _, e := range f.audit.entries {
		if e.Kind == KindAutoSuspended && e.Subject != "runner:nodea" {
			t.Fatalf("audited on %s", e.Subject)
		}
	}
}

// racyGitHub registers a runner while GitHub is being asked.
type racyGitHub struct {
	*fakeGitHub
	during func()
}

func (g racyGitHub) Runners(ctx context.Context, repo domain.Repository) ([]GitHubRunner, error) {
	g.during()
	return g.fakeGitHub.Runners(ctx, repo)
}

func TestSyncDoesNotLoseARegistrationMadeDuringTheListing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 11})
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}}
	f.gh.runners[1] = []GitHubRunner{{ID: 11}}
	f.svc.GitHub = racyGitHub{f.gh, func() {
		f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[1].ID, Actual: protocol.ActualIdle, GitHubRunnerID: 12})
	}}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	if r, _ := f.repo.Runner(t.Context(), rs[1].ID); r.Registration != domain.RegistrationRegistered || r.GitHubRunnerID != 12 {
		t.Fatalf("a fresh registration was marked lost: %+v", r)
	}
}

func TestLostRegistrationIsNotRevivedByAnOlderReport(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 11})
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	// The agent has not applied generation 2 yet: its report still carries the old id.
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 11})
	if got, _ := f.repo.Runner(t.Context(), r.ID); got.Registration != domain.RegistrationLost {
		t.Fatalf("revived: %+v", got)
	}
	f.status(t, "nodea", 2, protocol.WorkloadRunnerStatus{ID: r.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 13})
	if got, _ := f.repo.Runner(t.Context(), r.ID); got.Registration != domain.RegistrationRegistered || got.GitHubRunnerID != 13 {
		t.Fatalf("re-registration not taken: %+v", got)
	}
}

// failingRunners refuses one repository's runner listing.
type failingRunners struct {
	*fakeGitHub
	repo int64
	err  error
}

func (g failingRunners) Runners(ctx context.Context, repo domain.Repository) ([]GitHubRunner, error) {
	if repo.ID == g.repo {
		return nil, g.err
	}
	return g.fakeGitHub.Runners(ctx, repo)
}

func TestSyncGoesOnPastOneRepositorysFailure(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.deploy(t, 1, 1, "nodea")[0]
	b := f.deploy(t, 2, 1, "nodea")[0]
	f.status(t, "nodea", 2, protocol.WorkloadRunnerStatus{ID: a.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 1},
		protocol.WorkloadRunnerStatus{ID: b.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 2})
	_, _ = f.repo.RecordDecision(t.Context(), Decision{NodeID: "nodea", ID: "old", ReceivedAt: t0.Add(-DecisionRetention - time.Hour)})
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}, {ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	for _, c := range []struct {
		err   error
		retry bool
	}{{ErrGitHubPermission, false}, {ErrGitHubAnswerTooLarge, false}, {ErrGitHubRateLimited, true}} {
		f.svc.GitHub = failingRunners{f.gh, 1, c.err}
		err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync})
		if (err != nil) != c.retry {
			t.Fatalf("%v: err = %v", c.err, err)
		}
	}
	if got, _ := f.repo.Runner(t.Context(), b.ID); got.Registration != domain.RegistrationLost {
		t.Fatal("the other repository was not checked")
	}
	if ds, _ := f.repo.Decisions(t.Context(), "nodea", 10); len(ds) != 0 {
		t.Fatal("old decisions were not purged")
	}
}

func TestRepositoryBackReenablesItsRunners(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	f.gh.repos = []domain.Repository{{ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	_ = f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync})
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpStart); !errors.Is(err, domain.ErrRepoUnavailable) {
		t.Fatalf("start on a gone repository: %v", err)
	}
	f.gh.repos = append(f.gh.repos, domain.Repository{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true})
	_ = f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync})
	got, _ := f.repo.Runner(t.Context(), r.ID)
	if got.Desired != domain.DesiredEnabled || got.Status.Reason != "" || got.Repo.Gone {
		t.Fatalf("not re-enabled: %+v", got)
	}
	if len(f.out.topic(TopicAlertCleared)) == 0 {
		t.Fatal("the repo_unavailable alert was not cleared")
	}
}

func TestFailedRemovalCanBeRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRemove); err != nil {
		t.Fatal(err)
	}
	act := f.cmds.actions("nodea")[0]
	_ = f.svc.Status(t.Context(), "nodea", protocol.WorkloadsStatus{Generation: 2, Runners: []protocol.WorkloadRunnerStatus{
		{ID: r.ID, Actual: protocol.ActualFailed}}, Actions: []protocol.WorkloadActionResult{
		{ActionID: act.ActionID, RunnerID: r.ID, Result: protocol.ActionFailed, Code: "github_unavailable"}}})
	gens := len(f.cmds.applies(t, "nodea"))
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpRemove); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if len(f.cmds.actions("nodea")) != 2 || len(f.cmds.applies(t, "nodea")) != gens {
		t.Fatal("a retry must re-send the action without a new generation")
	}
	if _, err := f.svc.Operate(t.Context(), owner, r.ID, domain.OpStart); !errors.Is(err, domain.ErrInvalidState) {
		t.Fatalf("start on a removed runner: %v", err)
	}
}

func TestLogsNeedAnOnlineNode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	n := f.nodes["nodea"]
	n.Online = false
	f.nodes["nodea"] = n
	if _, err := f.svc.RequestLogs(t.Context(), owner, r.ID, 10); !errors.Is(err, domain.ErrNodeOffline) {
		t.Fatalf("offline: %v", err)
	}
}
