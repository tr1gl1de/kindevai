package main

import (
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-480: the runner may send what the workflow takes, no more.
func TestDecisionBoundsAgree(t *testing.T) {
	t.Parallel()
	if protocol.MaxDecisionBytes != workflow.MaxDecisionBytes {
		t.Fatalf("protocol %d, workflow %d", protocol.MaxDecisionBytes, workflow.MaxDecisionBytes)
	}
}

// AC (KIN-480) as served: a completed attempt whose report asks for a decision pauses the step (stored, migration
// applied), the owner's answer resumes it, and the next execution.assign continues the agent's session on the same
// runner with the answer in its prompt.
func TestServedDecisionRequestPausesAndResumes(t *testing.T) {
	t.Parallel()
	cp, runnerID := plannerCP(t, plannerRouter{})
	cp.wf.Agents = reviewRouter{}
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a store"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: workflow.RiskL1, MaxParallel: 1, Summary: "Add it",
		Steps: []workflow.PlanStep{{Key: "api", Title: "Add the store", Repository: "acme/app", Scope: []string{"api/**"}}}}
	if _, err := cp.wf.SubmitPlan(ctx, task.ID, plan, "u1"); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, cp, runnerID)
	ex := runnerExecutions{cp.wf}
	if err := ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, time.Now(), a.Adapter); err != nil {
		t.Fatal(err)
	}
	ask := `{"version":1,"kind":"choice","question":"Which store?","options":[{"id":"sqlite","label":"SQLite"},` +
		`{"id":"files","label":"Files"}],"recommended":"sqlite"}`
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "sess-7", Decision: []byte(ask)}); err != nil {
		t.Fatal(err)
	}
	if err := ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := cp.wf.TaskDecisions(ctx, ownerP, task.ID)
	if err != nil || len(got.Decisions) != 1 || got.Decisions[0].State != workflow.DecisionOpen || !got.CanAnswer {
		t.Fatalf("%+v %v", got, err)
	}
	if _, _, err := cp.wf.AnswerDecisionAs(ctx, ownerP, task.ID, got.Decisions[0].ID, "files"); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	b := lastAssign(t, cp, runnerID)
	if b.Step != a.Step || b.Fence <= a.Fence || b.Resume != "sess-7" || !strings.Contains(b.Prompt, `The owner chose "files" ("Files")`) {
		t.Fatalf("resumed assign %+v", b)
	}
	var kinds int
	if err := cp.inst.DB.QueryRowContext(ctx, `SELECT count(DISTINCT kind) FROM audit_events WHERE kind IN (?, ?)`,
		workflowapp.KindDecisionRequested, workflowapp.KindDecisionAnswered).Scan(&kinds); err != nil || kinds != 2 {
		t.Fatalf("audited kinds %d %v", kinds, err)
	}
}
