package main

import (
	"encoding/json"
	"testing"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-479 end to end on the Control Plane with SQLite: the Owner's switch, read through the approvals hooks in the
// scheduler's transaction, puts the permission bypass into the implementer's execution.assign; switching it off queues
// an execution.cancel (bypass_revoked) for that attempt and the step is assigned again without it.
func TestTheOwnersBypassReachesTheAssignmentAndIsRevoked(t *testing.T) {
	t.Parallel()
	cp, runnerID := plannerCP(t, plannerRouter{})
	cp.wf.Agents = reviewRouter{}
	cp.wf.Runners.(*onePool).strict = true
	ctx := t.Context()
	acks := []approvals.Exposure{approvals.ExposureUnknownVisibility, approvals.ExposureExternalTracker, approvals.ExposureCLIPermissionBypass}
	if _, err := cp.approvals.SetAutonomy(ctx, ownerP, "p1", approvalsapp.AutonomyInput{
		Project: approvals.Autonomy{Bypass: true}, Acknowledged: acks}); err != nil {
		t.Fatal(err)
	}
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: workflow.RiskL1, MaxParallel: 1, Summary: "Add it",
		Steps: []workflow.PlanStep{{Key: "api", Title: "Add the endpoint", Repository: "acme/app", Scope: []string{"api/**"}}}}
	if _, err := cp.wf.SubmitPlan(ctx, task.ID, plan, "u1"); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, cp, runnerID)
	if a.Role != workflow.StepRoleImplementer || !a.BypassPermissions {
		t.Fatalf("implementer %+v", a)
	}
	if _, err := cp.approvals.SetAutonomy(ctx, ownerP, "p1", approvalsapp.AutonomyInput{}); err != nil {
		t.Fatal(err)
	}
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(ctx, runnerID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var c protocol.Cancel
	if last := cmds[len(cmds)-1]; last.Kind != protocol.CommandCancel || json.Unmarshal(last.Body, &c) != nil ||
		c.Step != a.Step || c.Fence != a.Fence || c.Reason != workflowapp.CancelReasonBypassRevoked {
		t.Fatalf("last command %s %s", last.Kind, last.Body)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	if again := lastAssign(t, cp, runnerID); again.Step != a.Step || again.Fence <= a.Fence || again.BypassPermissions {
		t.Fatalf("assigned again %+v", again)
	}
}
