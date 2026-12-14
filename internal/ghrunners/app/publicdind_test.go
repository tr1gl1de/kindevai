package app

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func dindDeploy(repo int64, confirm bool) DeployInput {
	return DeployInput{NodeIDs: []string{"nodea"}, Count: 1, RepositoryID: repo, ConfirmPublicDind: confirm,
		Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30}}
}

func (f *fixture) lastAudit(kind string) map[string]string {
	f.audit.mu.Lock()
	defer f.audit.mu.Unlock()
	for i := len(f.audit.entries) - 1; i >= 0; i-- {
		if f.audit.entries[i].Kind == kind {
			return f.audit.entries[i].Details
		}
	}
	return nil
}

// AC (KIN-223): a dind deploy for a public repository is refused (409 public_repository_dind) without the Owner's
// explicit confirmation, which is audited; private repositories and isolated runners need none.
func TestDindDeployOnAPublicRepositoryNeedsConfirmation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.svc.Deploy(t.Context(), owner, dindDeploy(3, false)); !errors.Is(err, domain.ErrPublicRepositoryDind) {
		t.Fatalf("unconfirmed: %v", err)
	}
	if rs, _ := f.repo.Runners(t.Context(), ""); len(rs) != 0 {
		t.Fatalf("a refused deploy created %d runners", len(rs))
	}
	if _, err := f.svc.Deploy(t.Context(), owner, dindDeploy(3, true)); err != nil {
		t.Fatalf("confirmed: %v", err)
	}
	if d := f.lastAudit(KindDeployed); d["confirmPublicDind"] != "true" {
		t.Fatalf("audit %v", d)
	}
	if _, err := f.svc.Deploy(t.Context(), owner, dindDeploy(1, false)); err != nil {
		t.Fatalf("private repository: %v", err)
	}
	if d := f.lastAudit(KindDeployed); d["confirmPublicDind"] != "false" {
		t.Fatalf("audit %v", d)
	}
	iso := dindDeploy(3, false)
	iso.Spec.DockerMode = protocol.DockerModeIsolated
	if _, err := f.svc.Deploy(t.Context(), owner, iso); err != nil {
		t.Fatalf("isolated on a public repository: %v", err)
	}
}

// AC (KIN-223): starting a stopped dind runner of a public repository needs the confirmation (audited); a bulk
// start reports it per runner and never confirms.
func TestStartingAPublicDindRunnerNeedsConfirmation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs, err := f.svc.Deploy(t.Context(), owner, dindDeploy(3, true))
	if err != nil {
		t.Fatal(err)
	}
	id := rs[0].ID
	finish := func() {
		r, _ := f.repo.Runner(t.Context(), id)
		r.Op = nil
		_ = f.repo.SaveRunner(t.Context(), r)
	}
	if _, err := f.svc.Operate(t.Context(), owner, id, domain.OpStop); err != nil {
		t.Fatalf("stop: %v", err)
	}
	finish()
	if _, err := f.svc.Operate(t.Context(), owner, id, domain.OpStart); !errors.Is(err, domain.ErrPublicRepositoryDind) {
		t.Fatalf("unconfirmed start: %v", err)
	}
	res, err := f.svc.Bulk(t.Context(), owner, []string{id}, domain.OpStart)
	if err != nil || !errors.Is(res[0].Error, domain.ErrPublicRepositoryDind) {
		t.Fatalf("bulk start: %v %+v", err, res)
	}
	got, err := f.svc.OperateConfirmed(t.Context(), owner, id, domain.OpStart, true)
	if err != nil || got.ManualOff {
		t.Fatalf("confirmed start: %v %+v", err, got)
	}
	if d := f.lastAudit(KindOperation); d["op"] != domain.OpStart || d["confirmPublicDind"] != "true" {
		t.Fatalf("audit %v", d)
	}
}

// AC (KIN-223): a dind runner whose repository turns public keeps running (existing deployments are not broken),
// but the Owner is warned: one audit entry and one problem alert; the alert clears when the repository is private
// again.
func TestDindRunnerOfARepositoryTurnedPublicIsReported(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 1, "nodea")
	public := []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app"}, {ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	f.gh.repos = public
	for range 2 { // a second sync of the same listing reports nothing new
		if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := f.repo.Runner(t.Context(), rs[0].ID)
	if got.Desired != domain.DesiredEnabled || got.Status.Reason == domain.ReasonPublicRepository {
		t.Fatalf("the runner was disabled: %+v %+v", got.Desired, got.Status)
	}
	if n := f.audit.count(KindRepoPublic); n != 1 {
		t.Fatalf("%d %s entries", n, KindRepoPublic)
	}
	raised := f.out.topic(TopicAlertRaised)
	if len(raised) != 1 {
		t.Fatalf("%d alerts", len(raised))
	}
	var p map[string]string
	if err := json.Unmarshal(raised[0].Payload, &p); err != nil || p["reason"] != ReasonPublicRepositoryDind ||
		p["dedupKey"] != AlertKey(AlertProblem, rs[0].ID, ReasonPublicRepositoryDind) {
		t.Fatalf("alert %v %v", p, err)
	}
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}, public[1]}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{}); err != nil {
		t.Fatal(err)
	}
	cleared := f.out.topic(TopicAlertCleared)
	if len(cleared) != 1 {
		t.Fatalf("%d cleared", len(cleared))
	}
}

// Review finding (KIN-223): removing a dind runner of a public repository withdraws its public-repository alert.
func TestRemovingAPublicDindRunnerClearsItsAlert(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs, err := f.svc.Deploy(t.Context(), owner, dindDeploy(3, true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Operate(t.Context(), owner, rs[0].ID, domain.OpRemove); err != nil {
		t.Fatal(err)
	}
	applies := f.cmds.applies(t, "nodea")
	f.status(t, "nodea", applies[len(applies)-1].Generation)
	if _, err := f.repo.Runner(t.Context(), rs[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("not removed: %v", err)
	}
	want := AlertKey(AlertProblem, rs[0].ID, ReasonPublicRepositoryDind)
	for _, m := range f.out.topic(TopicAlertCleared) {
		var p map[string]string
		if json.Unmarshal(m.Payload, &p) == nil && p["dedupKey"] == want {
			return
		}
	}
	t.Fatalf("%s not cleared", want)
}
