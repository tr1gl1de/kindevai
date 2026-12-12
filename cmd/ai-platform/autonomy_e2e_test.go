package main

import (
	"slices"
	"strings"
	"testing"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-291 acceptance of the presets on the Control Plane of the KIN-42 acceptance (fake GitHub and YouTrack). The
// preset "ask" is TestAcceptanceL2IssueIsMergedOnlyAfterTheOwnersApprovals: no setting, two approvals.

func (e *acceptanceEnv) autonomy(t *testing.T, a approvals.Autonomy) {
	t.Helper()
	if _, err := e.cp.approvals.SetAutonomy(t.Context(), ownerP, "p1", approvalsapp.AutonomyInput{Project: a,
		Acknowledged: []approvals.Exposure{approvals.ExposureExternalTracker, approvals.ExposureUnknownVisibility,
			approvals.ExposurePublicRepository}}); err != nil {
		t.Fatal(err)
	}
}

func (e *acceptanceEnv) asked(t *testing.T, taskID string) []approvals.Scope {
	t.Helper()
	items, err := e.cp.approvals.List(t.Context(), ownerP, approvalsapp.ListQuery{TaskID: taskID,
		States: []approvals.State{approvals.StatePending}})
	if err != nil {
		t.Fatal(err)
	}
	var out []approvals.Scope
	for _, it := range items {
		out = append(out, it.Scope)
	}
	return out
}

func (e *acceptanceEnv) greenCI(t *testing.T, taskID, delivery string) {
	t.Helper()
	e.gh.set(func(f *acceptGitHub) { f.conclusion = "success" })
	e.checkSuite(t, taskID, delivery, "success")
}

// "Work alone up to dev": an L3 issue runs and merges with nobody asked, only on green CI; both steps are on the
// task with who allowed them, and nothing names main/master.
func TestAcceptanceDevPresetMergesWithoutAsking(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true})
	task := e.issueTask(t, workflow.RiskL3)
	if task.State != workflow.TaskReady || len(e.asked(t, task.ID)) != 0 {
		t.Fatalf("plan: %s, asked %v", task.State, e.asked(t, task.ID))
	}
	e.implementAndPublish(t, task.ID)
	if err := e.cp.wf.ReconcileCI(t.Context()); err != nil { // CI still runs
		t.Fatal(err)
	}
	if merges, _, _ := e.gh.snapshot(); len(merges) != 0 {
		t.Fatalf("merged before CI was green: %v", merges)
	}
	e.greenCI(t, task.ID, "delivery-1")
	e.completed(t, task.ID)
	v, err := e.cp.approvals.TaskAutonomy(t.Context(), ownerP, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var did []approvals.AutoAction
	for _, a := range v.Actions {
		did = append(did, a.Action)
		if a.EnabledBy != ownerP.Login || a.EnabledAt.IsZero() {
			t.Errorf("%+v does not say who allowed it", a)
		}
	}
	if !slices.Equal(did, []approvals.AutoAction{approvals.AutoStart, approvals.AutoMerge}) {
		t.Errorf("recorded %v", did)
	}
}

// The Owner tightens the setting while the agent works: the merge asks.
func TestAcceptanceTighteningReachesARunningTask(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true})
	task := e.issueTask(t, workflow.RiskL2)
	e.publish(t, task.ID)
	e.autonomy(t, approvals.Autonomy{})
	e.pullRequestOpened(t, task.ID)
	e.greenCI(t, task.ID, "delivery-1")
	eventually(t, "the held merge", func() bool {
		arts, err := e.cp.wf.TaskChangeSet(t.Context(), task.ID)
		return err == nil && len(arts) == 1 && arts[0].Merge == workflow.MergeWaiting
	})
	if merges, _, _ := e.gh.snapshot(); len(merges) != 0 {
		t.Fatalf("merged: %v", merges)
	}
	e.approve(t, e.pendingApproval(t, task.ID, approvals.ScopeIntegrateDev))
	if err := e.cp.wf.ReconcileCI(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.completed(t, task.ID)
}

// A pause keeps a READY task from starting and "ask me on this one" sends it to the Owner, on the real database.
func TestAcceptancePauseAndAskMeHoldTheStart(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	ctx := t.Context()
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true})
	if _, err := e.cp.approvals.SetPause(ctx, ownerP, "p1", true); err != nil {
		t.Fatal(err)
	}
	task := e.issueTask(t, workflow.RiskL2)
	state := func() workflow.TaskState {
		t.Helper()
		if err := e.cp.wf.Schedule(ctx); err != nil {
			t.Fatal(err)
		}
		return e.cp.detail(t, task.ID).Task.State
	}
	if s := state(); s != workflow.TaskReady {
		t.Fatalf("paused: %s", s)
	}
	if _, err := e.cp.approvals.SetAskMe(ctx, ownerP, task.ID, true); err != nil {
		t.Fatal(err)
	}
	if s := state(); s != workflow.TaskAwaitingApproval {
		t.Fatalf("ask me: %s", s)
	}
	e.approve(t, e.pendingApproval(t, task.ID, approvals.ScopeExecute))
	if s := state(); s != workflow.TaskRunning { // the Owner's own answer works during a pause
		t.Fatalf("approved: %s", s)
	}
}

// "Work alone and open a pull request into main" (KIN-292): after the merge one pull request dev → main lists the
// task. Creating it is the only write that names main, and it is never merged.
func TestAcceptanceMainPresetOpensThePullRequestIntoMain(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true, ReleasePR: true})
	task := e.issueTask(t, workflow.RiskL2)
	e.implementAndPublish(t, task.ID)
	e.greenCI(t, task.ID, "delivery-1")
	e.cp.waitTask(t, task.ID, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskCompleted })
	var last approvals.AutoActionRecord
	eventually(t, "the recorded pull request into main", func() bool {
		v, err := e.cp.approvals.TaskAutonomy(t.Context(), ownerP, task.ID)
		if err != nil || len(v.Actions) == 0 {
			return false
		}
		last = v.Actions[len(v.Actions)-1]
		return last.Action == approvals.AutoReleasePR
	})
	if last.URL != "https://github.com/acme/app/pull/40" || last.Repository != "acme/app" {
		t.Errorf("%+v", last)
	}
	merges, _, protected := e.gh.snapshot()
	if len(merges) != 1 || merges[0] != acceptHead+" merge" {
		t.Errorf("merges %v, want only the one into dev", merges)
	}
	if len(protected) != 1 || !strings.HasPrefix(protected[0], "POST /repos/acme/app/pulls ") ||
		!strings.Contains(protected[0], acceptIssue) || !strings.Contains(protected[0], `"head":"dev"`) {
		t.Errorf("writes naming main: %v", protected)
	}
}

// The public IPv4 check (KIN-289) is not one of the checks autonomy lifts: a plan that started without approval still
// gets no AI CLI on a runner whose address the Owner has not confirmed, and goes on once they have.
func TestAcceptanceAutonomyDoesNotLiftTheIPv4Check(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true, MergeWithoutCI: true})
	confirmed := func(v bool) {
		e.pool.mu.Lock()
		defer e.pool.mu.Unlock()
		e.pool.noAI = !v
	}
	confirmed(false)
	task := e.issueTask(t, workflow.RiskL2)
	for range 2 {
		if err := e.cp.wf.Schedule(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	d := e.cp.detail(t, task.ID)
	if n := len(assignsOf(t, e.cp, e.runnerID)); n != 0 || d.Task.State != workflow.TaskBlocked || d.Task.Reason.Detail != workflow.DetailEgressUndecided {
		t.Fatalf("%d assignments; %s: %s", n, describe(d), d.Task.Reason.Detail)
	}
	confirmed(true)
	if err := e.cp.wf.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := len(assignsOf(t, e.cp, e.runnerID)); n != 1 {
		t.Fatalf("after the confirmation: %d assignments", n)
	}
}
