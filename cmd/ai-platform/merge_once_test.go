package main

import (
	"context"
	"errors"
	"testing"
	"time"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-301: two triggers see the same green CI (the reconciliation and the webhook) and each asks for the merge. The
// tests take the place of the dispatcher, so what runs while the first request is on its way to GitHub is fixed.

// mergeRequests is the GitHub App seen by the merge gate: it counts the merges asked for; during runs inside the first.
type mergeRequests struct {
	workflowapp.CIChecks
	calls  int
	during func() error
}

func (m *mergeRequests) MergePullRequest(ctx context.Context, r workflowapp.MergeRequest) (string, error) {
	if m.calls++; m.calls > 1 {
		return "", messaging.Permanent(errors.New("GitHub refuses a second merge while the first one runs"))
	}
	if err := m.during(); err != nil {
		return "", err
	}
	return m.CIChecks.MergePullRequest(ctx, r)
}

type mergeRace struct {
	*acceptanceEnv
	task     workflow.Task
	requests *mergeRequests
	outbox   *messaging.Outbox // a dispatcher of its own on the same queue, one delivery per poll
	ahead    time.Duration     // how far its clock is ahead
}

// newMergeRace has an L1 task of a project that works alone, its pull request open and the dispatchers stopped.
func newMergeRace(t *testing.T) *mergeRace {
	t.Helper()
	e := newStoppedAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true})
	stop := e.msg.start(t.Context())
	defer stop()
	r := &mergeRace{acceptanceEnv: e, task: e.issueTask(t, workflow.RiskL1)}
	e.implementAndPublish(t, r.task.ID)
	stop()
	r.requests = &mergeRequests{CIChecks: e.cp.wf.CI}
	e.cp.wf.CI = r.requests
	r.outbox = messaging.NewOutbox(e.cp.inst.DB, messaging.Config{Workers: 1,
		Now: func() time.Time { return time.Now().Add(r.ahead) }})
	r.outbox.Handle(workflowapp.TopicCICheck, e.cp.wf.HandleCICheck)
	r.outbox.Handle(workflowapp.TopicMerge, e.cp.wf.HandleMerge)
	r.outbox.Handle(workflowapp.TopicMergedCheck, e.cp.wf.HandleMergedCheck)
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
	r.requests.during = func() error { r.deliver(t); return nil } // the other worker is free meanwhile
	r.twoTriggers(t)
	r.deliver(t)
	if r.requests.calls != 1 {
		t.Errorf("asked to merge %d times", r.requests.calls)
	}
	if d := r.cp.detail(t, r.task.ID); d.Task.State != workflow.TaskCompleted || r.artifact(t).Merge != workflow.MergeMerged {
		t.Errorf("%s, artifact %+v", describe(d), r.artifact(t))
	}
	v, err := r.cp.approvals.TaskAutonomy(t.Context(), ownerP, r.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var did []approvals.AutoAction
	for _, a := range v.Actions {
		did = append(did, a.Action)
	}
	if len(did) != 0 { // an L1 task starts and merges by the risk policy, not by the autonomy setting
		t.Errorf("recorded %v", did)
	}
}

// The first request does not get through; whatever lands before the next one decides it.
func TestWhatLandsBetweenTwoMergeTriggersWins(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lands func(t *testing.T, r *mergeRace)
		state workflow.TaskState
		merge workflow.MergeState
	}{
		"pause": {func(t *testing.T, r *mergeRace) {
			if _, err := r.cp.approvals.SetPause(t.Context(), ownerP, "p1", true); err != nil {
				t.Fatal(err)
			}
		}, workflow.TaskVerifying, workflow.MergeWaiting},
		"tighter setting": {func(t *testing.T, r *mergeRace) { r.autonomy(t, approvals.Autonomy{Start: true}) },
			workflow.TaskVerifying, workflow.MergeWaiting},
		"ask me on this task": {func(t *testing.T, r *mergeRace) {
			if _, err := r.cp.approvals.SetAskMe(t.Context(), ownerP, r.task.ID, true); err != nil {
				t.Fatal(err)
			}
		}, workflow.TaskVerifying, workflow.MergeWaiting},
		"red CI": {func(t *testing.T, r *mergeRace) {
			r.gh.set(func(f *acceptGitHub) { f.conclusion, f.pr["mergeable_state"] = "failure", "unstable" })
			r.webhook(t, "delivery-2")
		}, workflow.TaskRunning, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMergeRace(t)
			r.requests.during = func() error { return errors.New("GitHub does not answer") }
			r.twoTriggers(t)
			for r.requests.calls == 0 {
				if n, err := r.outbox.Poll(t.Context()); err != nil || n == 0 {
					t.Fatalf("no merge was asked for: %d %v", n, err)
				}
			}
			c.lands(t, r)
			r.deliver(t)
			r.ahead = time.Hour // the first request is due again
			r.deliver(t)
			if merges, _, _ := r.gh.snapshot(); r.requests.calls != 1 || len(merges) != 0 {
				t.Errorf("asked %d times, merged %v", r.requests.calls, merges)
			}
			if d := r.cp.detail(t, r.task.ID); d.Task.State != c.state || r.artifact(t).Merge != c.merge {
				t.Errorf("%s, merge %q", describe(d), r.artifact(t).Merge)
			}
		})
	}
}

// Concurrent scheduler passes start a task that needs no approval once: the decision, its record and the execution
// are one transaction.
func TestConcurrentPassesStartATaskWithoutApprovalOnce(t *testing.T) {
	t.Parallel()
	e := newStoppedAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true})
	task := e.issueTask(t, workflow.RiskL3)
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() { errs <- e.cp.wf.ScheduleTask(t.Context(), task.ID) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	var executions int
	if err := e.cp.inst.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM executions WHERE task_id = ?",
		task.ID).Scan(&executions); err != nil {
		t.Fatal(err)
	}
	var v approvalsapp.TaskAutonomyView
	var err error
	if v, err = e.cp.approvals.TaskAutonomy(t.Context(), ownerP, task.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(assignsOf(t, e.cp, e.runnerID)); executions != 1 || len(v.Actions) != 1 || n != 1 {
		t.Errorf("%d executions, %d assignments, recorded %+v", executions, n, v.Actions)
	}
}
