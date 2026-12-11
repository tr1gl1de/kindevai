package app

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// The GitHub runner id comes from the agent (the runner's .runner file, which a workflow could rewrite). Security
// (KIN-221): an agent reporting the id of another runner of the repository — another node's, or one Kindevai does
// not manage — must not get that runner's labels removed or replaced.
func TestLabelsRequestNeverTouchesAnotherRunnersRegistration(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.deploy(t, 1, 1, "nodea")[0]
	theirs := f.deploy(t, 1, 1, "nodeb")[0]
	f.status(t, "nodeb", 1, protocol.WorkloadRunnerStatus{ID: theirs.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 501})
	f.gh.runners[1] = []GitHubRunner{{ID: 501, Name: theirs.Name}, {ID: 900, Name: "someone-elses-runner"}}
	f.gh.labels[501] = []string{"self-hosted", "kindevai"}
	f.gh.labels[900] = []string{"self-hosted", "gpu"}

	for i, stolen := range []int64{501, 900} {
		f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: mine.ID, Actual: protocol.ActualIdle, GitHubRunnerID: stolen})
		for _, op := range []string{protocol.LabelsRemove, protocol.LabelsRestore} {
			req := protocol.WorkloadsLabelsRequest{RequestID: "l" + op + string(rune('a'+i)), RunnerID: mine.ID, Op: op}
			if err := f.svc.LabelsRequest(t.Context(), "nodea", req); err != nil {
				t.Fatal(err)
			}
			msgs := f.out.topic(TopicLabels)
			if err := f.svc.HandleLabels(t.Context(), delivery(msgs[len(msgs)-1])); err != nil {
				t.Fatal(err)
			}
			live := f.liveMsgs("nodea")
			if got := live[len(live)-1].Payload.(protocol.WorkloadsLabelsResult); got.OK || got.Code != protocol.LabelsCodeRunnerNotFound {
				t.Fatalf("labels %s on stolen id %d answered %+v", op, stolen, got)
			}
		}
	}
	for _, c := range f.gh.calls {
		if strings.Contains(c, "labels") {
			t.Fatalf("GitHub labels call on a registration that is not the runner's: %v", f.gh.calls)
		}
	}
	if strings.Join(f.gh.labels[501], ",") != "self-hosted,kindevai" || strings.Join(f.gh.labels[900], ",") != "self-hosted,gpu" {
		t.Fatalf("labels changed: %v", f.gh.labels)
	}
}

// Security (KIN-221): the sync does not take a stolen id for the runner's registration: an id GitHub lists under
// another name is lost, so the agent registers its own runner again and the id is replaced.
func TestSyncFindsAStolenRegistrationIDLost(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	mine := f.deploy(t, 1, 1, "nodea")[0]
	theirs := f.deploy(t, 1, 1, "nodeb")[0]
	f.status(t, "nodeb", 1, protocol.WorkloadRunnerStatus{ID: theirs.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 501})
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: mine.ID, Actual: protocol.ActualIdle, GitHubRunnerID: 501})
	f.gh.repos = []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true}, {ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}}
	f.gh.runners[1] = []GitHubRunner{{ID: 501, Name: theirs.Name}}
	if err := f.svc.HandleSync(t.Context(), messaging.Delivery{Topic: TopicSync}); err != nil {
		t.Fatal(err)
	}
	got, _ := f.repo.Runner(t.Context(), mine.ID)
	if got.Registration != domain.RegistrationLost || got.GitHubRunnerID != 0 {
		t.Fatalf("a stolen id kept as the runner's registration: %+v", got)
	}
	victim, _ := f.repo.Runner(t.Context(), theirs.ID)
	if victim.Registration != domain.RegistrationRegistered || victim.GitHubRunnerID != 501 {
		t.Fatalf("the real owner of the id lost it: %+v", victim)
	}
}
