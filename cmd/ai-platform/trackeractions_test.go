package main

import (
	"context"
	"log/slog"
	"testing"
	"time"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-477: the runner may send what the Control Plane takes, no more.
func TestTrackerActionsBoundsAgree(t *testing.T) {
	t.Parallel()
	if protocol.MaxTrackerActionsBytes != integrations.MaxTrackerActionsBytes {
		t.Fatalf("protocol %d, integrations %d", protocol.MaxTrackerActionsBytes, integrations.MaxTrackerActionsBytes)
	}
}

// KIN-477 AC2: as served, a report's actions are stored and enqueued for their checks in one transaction (nothing is sent
// from the runner's event); an action on another project's issue is rejected with its reason and audited.
func TestServedTrackerActionsAreStoredAndEnqueued(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	if _, err := inst.DB.ExecContext(ctx, `INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'p1', 'P', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	store := integrationsdb.New(inst.DB)
	if err := store.SetProjectYouTrack(ctx, "p1", "KIN", time.Now()); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	msg := newMessaging(inst, logger)
	integ := newIntegrations(inst, msg, newAudit(inst, logger), "", logger)
	wf := &workflowapp.Service{}
	wireWriteBack(wf, inst, msg, integ, "")
	raw := []byte(`{"version":1,"actions":[{"kind":"comment","issue":"KIN-7","text":"found it"},
		{"kind":"comment","issue":"OTHER-1","text":"elsewhere"}]}`)
	run := workflowapp.TrackerRun{TaskID: "T1", StepID: "S1", RunnerID: "r1", ProjectID: "p1", Repository: "acme/app", OwnIssue: "KIN-7", Fence: 2}
	for range 2 { // a redelivered report does nothing twice
		if err := wf.TrackerActionsSeen(ctx, run, raw); err != nil {
			t.Fatal(err)
		}
	}
	recs, err := store.TaskTrackerActions(ctx, "T1")
	if err != nil || len(recs) != 2 {
		t.Fatalf("records = %+v, %v", recs, err)
	}
	byIssue := map[string]integrations.TrackerActionRecord{}
	for _, r := range recs {
		byIssue[r.Action.Issue] = r
	}
	if r := byIssue["KIN-7"]; r.Status != integrations.TrackerPending || r.ProjectID != "p1" || r.Repository != "acme/app" {
		t.Fatalf("KIN-7 = %+v", r)
	}
	if r := byIssue["OTHER-1"]; r.Status != integrations.TrackerRejected || r.Reason != "other_project" {
		t.Fatalf("OTHER-1 = %+v", r)
	}
	// KIN-487: the stored actions are read back as outcomes (oldest first) for the task page and the next prompt.
	outs, err := wf.TrackerOutcomes(ctx, "T1")
	if err != nil || len(outs) != 2 {
		t.Fatalf("outcomes = %+v, %v", outs, err)
	}
	for _, o := range outs {
		if o.Issue == "OTHER-1" && (o.Status != "rejected" || o.Reason != "other_project" || o.Repository != "acme/app" || o.StepID != "S1") {
			t.Fatalf("outcome %+v", o)
		}
	}
	var queued, audited int
	if err := inst.DB.QueryRowContext(ctx, "SELECT count(*) FROM outbox_events WHERE topic = ?",
		integrationsapp.TopicTrackerAction).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("queued = %d, %v", queued, err)
	}
	if err := inst.DB.QueryRowContext(ctx, "SELECT count(*) FROM audit_events WHERE kind = ?",
		integrationsapp.KindTrackerActionRejected).Scan(&audited); err != nil || audited < 1 {
		t.Fatalf("audited = %d, %v", audited, err)
	}
}

// KIN-477 AC3: the run of the actions is the step's as the Control Plane knows it (task, project, repository), whatever
// the runner sends.
func TestTrackerActionsTakeTheStepsScope(t *testing.T) {
	t.Parallel()
	cp, runnerID := plannerCP(t, plannerRouter{})
	cp.wf.Agents = reviewRouter{}
	ctx := t.Context()
	var got []workflowapp.TrackerRun
	cp.wf.TrackerActionsSeen = func(_ context.Context, run workflowapp.TrackerRun, raw []byte) error {
		got = append(got, run)
		return nil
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
	ex := runnerExecutions{cp.wf}
	if err := ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, time.Now(), a.Adapter); err != nil {
		t.Fatal(err)
	}
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s"}); err != nil || len(got) != 0 {
		t.Fatalf("no actions: %v %+v", err, got)
	}
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s",
		TrackerActions: []byte(`{"version":1,"actions":[]}`)}); err != nil {
		t.Fatal(err)
	}
	want := workflowapp.TrackerRun{TaskID: task.ID, StepID: a.Step, RunnerID: runnerID, ProjectID: "p1", Repository: "acme/app", Fence: a.Fence}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("runs = %+v, want %+v", got, want)
	}
}
