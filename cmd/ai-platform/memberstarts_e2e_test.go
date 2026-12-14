package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-384 on the Control Plane wired like serve, with a fake GitHub: what a member starts reaches dev only through the
// Owner, however autonomous the project is, unless the Owner gave the permit of its own.

var (
	miaP  = auth.Principal{UserID: "m1", Login: "mia"}  // a member of p1
	noahP = auth.Principal{UserID: "m2", Login: "noah"} // a member of p2 only
)

// autonomousWithMembers is a project that does everything unasked, up to the pull request into main, and whose members
// may start agents.
func autonomousWithMembers(t *testing.T, permit bool) *acceptanceEnv {
	t.Helper()
	e := newAcceptanceEnv(t, 0)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('m1', 'mia', 'h', 'user', '2026-11-25T00:00:00Z'), ('m2', 'noah', 'h', 'user', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'm1', 'member', '2026-11-25T00:00:00Z'), ('p2', 'm2', 'member', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_member_starts(project_id, enabled, set_by, set_at) VALUES ('p1', 1, 'owner', '2026-11-25T00:00:00Z')",
	} {
		if _, err := e.cp.inst.DB.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.cp.approvals.SetAutonomy(t.Context(), ownerP, "p1", approvalsapp.AutonomyInput{
		Project: approvals.Autonomy{Start: true, Merge: true, MergeWithoutCI: true, ReleasePR: true}, MemberTasks: &permit,
		Acknowledged: []approvals.Exposure{approvals.ExposureExternalTracker, approvals.ExposureUnknownVisibility,
			approvals.ExposurePublicRepository}}); err != nil {
		t.Fatal(err)
	}
	return e
}

// startedByMia is a card mia wrote and started, with the plan of the given risk accepted.
func (e *acceptanceEnv) startedByMia(t *testing.T, risk workflow.Risk) workflow.Task {
	t.Helper()
	var card trackerhttp.IssueView
	e.call(t, miaP, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "Add a login endpoint"}, 201, &card)
	path := "/api/issues/" + card.Key + "/run"
	e.call(t, noahP, "POST", path, nil, 404, nil)
	var run trackerhttp.RunIssueResponse
	e.call(t, miaP, "POST", path, nil, 200, &run)
	e.call(t, miaP, "POST", path, nil, 409, nil) // a second click starts nothing
	e.planned(t, run.TaskID, risk)
	return e.cp.detail(t, run.TaskID).Task
}

// planned plays the planner of the task with a one-step plan of the risk.
func (e *acceptanceEnv) planned(t *testing.T, taskID string, risk workflow.Risk) {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	if err := e.cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, e.cp, e.runnerID)
	if a.Role != "planner" || len(a.Scope) != 0 || a.BypassPermissions {
		t.Fatalf("planner assignment %+v", a)
	}
	plan := workflow.Plan{Risk: risk, MaxParallel: 1, Summary: "Add the login endpoint", Tests: []string{"login test"},
		Docs:  []string{acceptArticle},
		Steps: []workflow.PlanStep{{Key: "api", Title: "Add the endpoint", Repository: "acme/app", Scope: []string{"api/**"}}}}
	answer, err := plan.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	ex, sc := runnerExecutions{e.cp.wf}, runnerScope{apv: e.cp.approvals, wf: e.cp.wf}
	for _, err := range []error{ex.StartAttempt(ctx, e.runnerID, a.Step, a.Fence, now, a.Adapter),
		sc.CheckChanges(ctx, e.runnerID, a.Step, a.Fence, protocol.WorkspaceChanges{}),
		ex.RecordAgentReport(ctx, e.runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Result: string(answer)}),
		sc.ChangesMissing(ctx, e.runnerID, a.Step, a.Fence)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if d := e.cp.detail(t, taskID); d.Task.PlanRevision == 0 {
		t.Fatalf("no plan: %s", describe(d))
	}
}

func (e *acceptanceEnv) heldAtTheMerge(t *testing.T, taskID string) {
	t.Helper()
	eventually(t, "the held merge", func() bool {
		arts, err := e.cp.wf.TaskChangeSet(t.Context(), taskID)
		return err == nil && len(arts) == 1 && arts[0].Merge == workflow.MergeWaiting
	})
	if merges, _, _ := e.gh.snapshot(); len(merges) != 0 {
		t.Fatalf("merged without the Owner: %v", merges)
	}
}

func (e *acceptanceEnv) merged(t *testing.T, taskID string) (requestsIntoMain []string) {
	t.Helper()
	if err := e.cp.wf.ReconcileCI(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskCompleted })
	merges, _, protected := e.gh.snapshot()
	if len(merges) != 1 {
		t.Fatalf("merges %v", merges)
	}
	return protected
}

// The default: an L0 task of a member in a fully autonomous project waits for the Owner twice.
func TestAMembersTaskReachesDevOnlyThroughTheOwner(t *testing.T) {
	t.Parallel()
	e := autonomousWithMembers(t, false)
	task := e.startedByMia(t, workflow.RiskL0)
	if task.State != workflow.TaskAwaitingApproval || task.CreatedBy != miaP.UserID {
		t.Fatalf("after the plan: %+v", task)
	}
	if err := e.cp.wf.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := e.cp.detail(t, task.ID).Task.State; s != workflow.TaskAwaitingApproval {
		t.Fatalf("started without the Owner: %s", s)
	}
	execute := e.pendingApproval(t, task.ID, approvals.ScopeExecute)
	if execute.Member != miaP.Login {
		t.Errorf("the approval does not name the member: %q", execute.Member)
	}
	for name, p := range map[string]auth.Principal{"the member": miaP, "another project's member": noahP} {
		if _, err := e.cp.approvals.Decide(t.Context(), p, execute.ID, approvalsapp.DecideInput{Approve: true, Revision: execute.Revision,
			PlanHash: execute.PlanHash}); !errors.Is(err, approvals.ErrForbidden) {
			t.Fatalf("%s approved: %v", name, err)
		}
		if _, err := e.cp.approvals.SetAskMe(t.Context(), p, task.ID, false); err == nil {
			t.Fatalf("%s changed the task's autonomy", name)
		}
	}
	e.approve(t, execute)
	e.implementAndPublish(t, task.ID)
	e.greenCI(t, task.ID, "delivery-1")
	e.heldAtTheMerge(t, task.ID)
	e.approve(t, e.pendingApproval(t, task.ID, approvals.ScopeIntegrateDev))
	if into := e.merged(t, task.ID); len(into) != 0 {
		t.Fatalf("a pull request into main followed: %v", into)
	}
}

// With the permit the member's task goes like everybody's, and the task says who allowed it.
func TestAPermittedMembersTaskRunsUnasked(t *testing.T) {
	t.Parallel()
	e := autonomousWithMembers(t, true)
	task := e.startedByMia(t, workflow.RiskL0)
	if task.State != workflow.TaskReady || len(e.asked(t, task.ID)) != 0 {
		t.Fatalf("after the plan: %s, asked %v", task.State, e.asked(t, task.ID))
	}
	e.implementAndPublish(t, task.ID)
	e.greenCI(t, task.ID, "delivery-1")
	e.merged(t, task.ID)
	v, err := e.cp.approvals.TaskAutonomy(t.Context(), miaP, task.ID)
	if err != nil || v.MemberHeld || v.Member == nil || v.Member.By != miaP.Login {
		t.Fatalf("%+v %v", v, err)
	}
	var did []approvals.AutoAction
	for _, a := range v.Actions {
		if a.EnabledBy == ownerP.Login && !a.EnabledAt.IsZero() {
			did = append(did, a.Action)
		}
	}
	if !slices.Contains(did, approvals.AutoStart) || !slices.Contains(did, approvals.AutoMerge) {
		t.Fatalf("recorded %+v", v.Actions)
	}
}

// A member removed while their permitted task runs: the work is not cut off, but its merge is the Owner's, and what had not
// begun does not begin without the Owner.
func TestARemovedMembersTasksAreTheOwnersToDecide(t *testing.T) {
	t.Parallel()
	for _, running := range []bool{true, false} {
		e := autonomousWithMembers(t, true)
		task := e.startedByMia(t, workflow.RiskL0)
		if running {
			e.publish(t, task.ID)
		}
		if _, err := e.cp.inst.DB.ExecContext(t.Context(), "DELETE FROM project_memberships WHERE user_id = 'm1'"); err != nil {
			t.Fatal(err)
		}
		for name, do := range map[string]func() error{
			"reads":   func() error { _, err := e.cp.wf.TaskDetail(t.Context(), miaP, task.ID); return err },
			"cancels": func() error { _, err := e.cp.wf.CancelTaskAs(t.Context(), miaP, task.ID, "x"); return err },
			"starts":  func() error { _, err := e.cp.wf.StartPlanning(t.Context(), miaP, task.ID); return err },
		} {
			if err := do(); !errors.Is(err, workflow.ErrNotFound) {
				t.Errorf("a removed member %s the task: %v", name, err)
			}
		}
		if running {
			e.pullRequestOpened(t, task.ID)
			e.greenCI(t, task.ID, "delivery-1")
			e.heldAtTheMerge(t, task.ID)
			e.pendingApproval(t, task.ID, approvals.ScopeIntegrateDev)
			continue
		}
		if err := e.cp.wf.Schedule(t.Context()); err != nil {
			t.Fatal(err)
		}
		if s := e.cp.detail(t, task.ID).Task.State; s != workflow.TaskAwaitingApproval {
			t.Errorf("queued work of a removed member: %s", s)
		}
	}
}

// The tag's automatic planning starts on behalf of the member who tagged: the same rule.
func TestATaggedIssueOfAMemberAsksTheOwner(t *testing.T) {
	t.Parallel()
	e := autonomousWithMembers(t, false)
	ctx := t.Context()
	if _, err := e.integ.Service.BindYouTrackProject(ctx, ownerP, "p1", "KIN", ""); err != nil {
		t.Fatal(err)
	}
	tasks := intakeTasks{wf: e.cp.wf, planner: e.cp.wf}
	id, err := tasks.CreateIssueTask(ctx, "p1", acceptIssue, "Add a login endpoint", miaP.UserID)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := tasks.AutoStartPlanning(ctx, id, miaP.UserID); err != nil || out != "started" {
		t.Fatalf("%s %v", out, err)
	}
	eventually(t, "the planner's assignment", func() bool {
		if err := e.cp.wf.Schedule(ctx); err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(assignsOf(t, e.cp, e.runnerID), func(a protocol.Assign) bool { return strings.HasPrefix(a.Step, workflow.PlanningStepPrefix) })
	})
	e.planned(t, id, workflow.RiskL1)
	if s := e.cp.detail(t, id).Task.State; s != workflow.TaskAwaitingApproval {
		t.Fatalf("after the plan: %s", s)
	}
}
