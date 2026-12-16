package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
	wf "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-441 AC: approving an L2/L3 plan needs a fresh step-up bound to the approval and its plan hash. Without one the
// Owner gets 403 step_up_required (scope approval:<id>.<hash>, tier from the identity policy) and the approval stays
// pending; with one it is approved. A rejection needs none; a member is refused without a prompt.
func TestApprovingL2PlanNeedsStepUp(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	rev, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner")
	if err != nil || rev.Risk() != wf.RiskL2 {
		t.Fatalf("revision risk = %v, %v", rev.Risk(), err)
	}
	a := pendingExecute(t, s.list(t, "owner", "?state=pending"))
	id := a["id"].(string)
	approve := map[string]any{"planRevision": 1, "planHash": rev.Hash(), "comment": ""}

	s.refuse.Store(true)
	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", approve)
	if w.Code != http.StatusForbidden || body["error"] != "step_up_required" || body["scope"] != httpapi.ApprovalScope(id, rev.Hash()) {
		t.Fatalf("approve without step-up = %d %v", w.Code, body)
	}
	stepuptest.Covers(t, "POST /api/approvals/{id}/approve", "approval:id")
	if w, body := s.do(t, "bob", http.MethodPost, "/api/approvals/"+id+"/approve", approve); w.Code != http.StatusForbidden || body["error"] == "step_up_required" {
		t.Fatalf("member approve = %d %v", w.Code, body)
	}
	// A stale hash is refused before any prompt.
	stale := map[string]any{"planRevision": 1, "planHash": "0000000000000000000000000000000000000000000000000000000000000000"}
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", stale); w.Code != http.StatusConflict || body["error"] != "stale_revision" {
		t.Fatalf("stale approve = %d %v", w.Code, body)
	}
	if got, _ := s.wf.Task(ctx, task.ID); got.State != wf.TaskAwaitingApproval {
		t.Fatalf("task after a refused approve = %s", got.State)
	}
	s.refuse.Store(false)
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", approve); w.Code != http.StatusOK || body["state"] != "approved" {
		t.Fatalf("approve with step-up = %d %v", w.Code, body)
	}
}

// KIN-441 AC: rejecting an L2 plan needs no step-up, and neither does approving an L0/L1 approval.
func TestRejectingAndLowRiskApprovalsNeedNoStepUp(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	s.api.StepUp = nil // any step-up would be refused
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	rev, _ := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner")
	a := pendingExecute(t, s.list(t, "owner", "?state=pending"))
	reject := map[string]any{"planRevision": 1, "planHash": rev.Hash(), "comment": "not now"}
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+a["id"].(string)+"/reject", reject); w.Code != http.StatusOK || body["state"] != "rejected" {
		t.Fatalf("reject = %d %v", w.Code, body)
	}

	low, _ := s.wf.CreateTask(ctx, "p1", "Docs", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, low.ID)
	if _, err := s.wf.SubmitPlan(ctx, low.ID, plan(wf.RiskL0, "s", "docs"), "planner"); err != nil {
		t.Fatal(err)
	}
	ex, err := s.wf.StartExecution(ctx, low.ID)
	if err != nil {
		t.Fatal(err)
	}
	step := ex.StepByKey("backend").ID
	l, err := s.wf.Claim(ctx, step, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.wf.StartStep(ctx, step, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	if _, err := s.apv.CheckChanges(ctx, app.StepChanges{StepID: step, RunnerID: "r1", Fence: l.Fence,
		Changed: []string{"docs/a.md", "notes/b.md"}}); err != nil {
		t.Fatal(err)
	}
	req := pendingExecute(t, s.list(t, "owner", "?state=pending&taskId="+low.ID))
	if req["risk"] != "L0" && req["risk"] != "L1" {
		t.Fatalf("scope request risk = %v, want L0/L1", req["risk"])
	}
	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+req["id"].(string)+"/approve",
		map[string]any{"planRevision": 1, "planHash": req["planHash"], "comment": ""})
	if w.Code != http.StatusOK {
		t.Fatalf("approve L0/L1 without a step-up service = %d %v", w.Code, body)
	}
}

// KIN-441 AC: without a step-up service an L2/L3 approval is refused (fail closed).
func TestApprovingL2PlanRefusedWithoutStepUpService(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	s.api.StepUp = nil
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	rev, _ := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner")
	a := pendingExecute(t, s.list(t, "owner", "?state=pending"))
	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+a["id"].(string)+"/approve",
		map[string]any{"planRevision": 1, "planHash": rev.Hash(), "comment": ""})
	if w.Code != http.StatusForbidden || body["error"] != "step_up_required" {
		t.Fatalf("approve without a step-up service = %d %v", w.Code, body)
	}
}

// KIN-441 review: an L3 approval asks for its own single-use scope (approval id and plan hash), never the reusable L2
// one, so a grant from approving an L2 plan does not open it.
func TestApprovingL3PlanNeedsItsOwnStepUp(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, _ := s.wf.CreateTask(ctx, "p1", "Auth rework", "", "u-bob")
	_, _ = s.wf.StartAnalysis(ctx, task.ID)
	rev, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL3, "v1", "internal/auth"), "planner")
	if err != nil || rev.Risk() != wf.RiskL3 {
		t.Fatalf("revision risk = %v, %v", rev.Risk(), err)
	}
	id := pendingExecute(t, s.list(t, "owner", "?state=pending"))["id"].(string)
	approve := map[string]any{"planRevision": 1, "planHash": rev.Hash(), "comment": ""}
	s.refuse.Store(true)
	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", approve)
	if w.Code != http.StatusForbidden || body["scope"] != httpapi.ApprovalL3Scope(id, rev.Hash()) || body["scope"] == httpapi.ApprovalScope(id, rev.Hash()) {
		t.Fatalf("L3 approve without step-up = %d %v", w.Code, body)
	}
	stepuptest.Covers(t, "POST /api/approvals/{id}/approve", "approval_critical:id")
	s.refuse.Store(false)
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", approve); w.Code != http.StatusOK {
		t.Fatalf("L3 approve with step-up = %d %v", w.Code, body)
	}
}

// KIN-441 review: changing a project's risk policy needs a step-up (sensitive, autonomy family); an invalid policy, a
// non-owner or an unknown project is refused before any prompt, and nothing is stored without the step-up.
func TestRiskPolicyNeedsStepUp(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	asked := 0
	inner := s.api.StepUp
	s.api.StepUp = func(scope func(*http.Request) string, next http.Handler) http.Handler {
		asked++
		return inner(scope, next)
	}
	good := map[string]any{"rules": []map[string]any{{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}
	bad := map[string]any{"rules": []map[string]any{{"category": "paths", "risk": "L3", "patterns": []string{"../x"}}}}
	if w, _ := s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", bad); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad policy = %d", w.Code)
	}
	if w, _ := s.do(t, "owner", http.MethodPut, "/api/projects/p9/risk-policy", good); w.Code != http.StatusNotFound {
		t.Fatalf("unknown project = %d", w.Code)
	}
	if w, _ := s.do(t, "alice", http.MethodPut, "/api/projects/p1/risk-policy", good); w.Code != http.StatusForbidden {
		t.Fatalf("project admin = %d", w.Code)
	}
	if asked != 0 {
		t.Fatalf("refused changes asked for a step-up %d times", asked)
	}
	s.refuse.Store(true)
	w, body := s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", good)
	if w.Code != http.StatusForbidden || body["scope"] != httpapi.RiskPolicyScope("p1") {
		t.Fatalf("without step-up = %d %v", w.Code, body)
	}
	if _, body := s.do(t, "owner", http.MethodGet, "/api/projects/p1/risk-policy", nil); body["custom"] == true {
		t.Fatal("policy stored without a step-up")
	}
	s.refuse.Store(false)
	if w, body := s.do(t, "owner", http.MethodPut, "/api/projects/p1/risk-policy", good); w.Code != http.StatusOK || body["custom"] != true {
		t.Fatalf("with step-up = %d %v", w.Code, body)
	}
}
