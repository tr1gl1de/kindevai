package main

import (
	"context"
	"errors"
	"testing"

	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-301: two triggers see the same green CI (the reconciliation and the webhook) and each asks for the merge. The
// test takes the place of the dispatcher, so what runs while the first request is on its way to GitHub is fixed.

// mergeRequests is the GitHub App seen by the merge gate: it counts the merges asked for; during runs inside the first.
type mergeRequests struct {
	workflowapp.CIChecks
	calls  int
	during func()
}

func (m *mergeRequests) MergePullRequest(ctx context.Context, r workflowapp.MergeRequest) (string, error) {
	if m.calls++; m.calls > 1 {
		return "", messaging.Permanent(errors.New("GitHub refuses a second merge while the first one runs"))
	}
	m.during()
	return m.CIChecks.MergePullRequest(ctx, r)
}

type mergeRace struct {
	*acceptanceEnv
	task     workflow.Task
	requests *mergeRequests
	outbox   *messaging.Outbox // a dispatcher of its own on the same queue, one delivery per poll
}

// newMergeRace has a task with the Owner's approvals of its plan and its merge, its pull request open and the
// dispatchers stopped.
func newMergeRace(t *testing.T) *mergeRace {
	t.Helper()
	e := newStoppedAcceptanceEnv(t, 0)
	stop := e.msg.start(t.Context())
	defer stop()
	r := &mergeRace{acceptanceEnv: e, task: e.issueTask(t, workflow.RiskL2)}
	e.approve(t, e.pendingApproval(t, r.task.ID, approvals.ScopeExecute))
	e.implementAndPublish(t, r.task.ID)
	e.approve(t, e.pendingApproval(t, r.task.ID, approvals.ScopeIntegrateDev))
	stop()
	r.requests = &mergeRequests{CIChecks: e.cp.wf.CI}
	e.cp.wf.CI = r.requests
	r.outbox = messaging.NewOutbox(e.cp.inst.DB, messaging.Config{Workers: 1})
	r.outbox.Handle(workflowapp.TopicCICheck, e.cp.wf.HandleCICheck)
	r.outbox.Handle(workflowapp.TopicMerge, e.cp.wf.HandleMerge)
	return r
}

// deliver hands over every message that is due, one after the other.
func (r *mergeRace) deliver(t *testing.T) {
	t.Helper()
	for {
		n, err := r.outbox.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
}

func (r *mergeRace) webhook(t *testing.T, delivery string) {
	t.Helper()
	a := r.artifact(t)
	err := db.Transactor{DB: r.cp.inst.DB}.InTx(t.Context(), func(ctx context.Context) error {
		_, err := r.cp.wf.CIEvent(ctx, a.Repository, a.Branch, a.HeadSHA, delivery)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (r *mergeRace) twoTriggers(t *testing.T) {
	t.Helper()
	r.gh.set(func(f *acceptGitHub) { f.conclusion = "success" })
	if err := r.cp.wf.ReconcileCI(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.webhook(t, "delivery-1")
}

func (r *mergeRace) artifact(t *testing.T) workflow.GitArtifact {
	t.Helper()
	arts, err := r.cp.wf.TaskChangeSet(t.Context(), r.task.ID)
	if err != nil || len(arts) != 1 {
		t.Fatalf("change set %+v %v", arts, err)
	}
	return arts[0]
}

// One pull request at one commit is asked to merge once, however many triggers saw its green CI. The second request
// used to go out while the first was in flight; GitHub's refusal then blocked the task although it was merged.
func TestTwoGreenTriggersAskForOneMerge(t *testing.T) {
	t.Parallel()
	r := newMergeRace(t)
	r.requests.during = func() { r.deliver(t) } // the other worker is free meanwhile
	r.twoTriggers(t)
	r.deliver(t)
	if r.requests.calls != 1 {
		t.Errorf("asked to merge %d times", r.requests.calls)
	}
	if d := r.cp.detail(t, r.task.ID); d.Task.State != workflow.TaskCompleted || r.artifact(t).Merge != workflow.MergeMerged {
		t.Errorf("%s, artifact %+v", describe(d), r.artifact(t))
	}
}
