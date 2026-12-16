package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	agentsettingsapp "github.com/tr1gl1de/kindevai/internal/agentsettings/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-425): the Owner's approval reaches the runner through the assignment, added when it is sent (what the stored
// body claims does not count); once a runner reports the settings file with another hash the stale approval is no
// longer sent; the mock agent never gets one.
func TestSettingsApprovalsTravelWithTheAssignment(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	logger := slog.New(slog.DiscardHandler)
	inst := bootstrapWhenUnlocked(t, ctx, t.TempDir())
	t.Cleanup(func() { _ = inst.Close() })
	if _, err := inst.DB.ExecContext(ctx, `INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'p1', 'P', '2026-01-01T00:00:00Z');
		INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')`); err != nil {
		t.Fatal(err)
	}
	wf, ch := &workflowapp.Service{}, &runnersapp.Channel{}
	h := wireAgentSettings(inst, newAudit(inst, logger), wf, ch, nil, logger)
	hashA, hashB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	seen := func(hash string) {
		wf.AgentSettingsSeen(ctx, "p1", "acme/app", "r1", protocol.AgentSettings{
			RepoFiles: []protocol.SettingsFile{{Path: ".claude/settings.json", SHA256: hash}},
			Repo:      protocol.SettingsLayer{Allow: []string{"Bash(make lint)"}}, Dropped: []string{"Bash(make lint)"}})
	}
	seen(hashA)
	owner := agentsettingsapp.Actor{UserID: "u1", Login: "owner", Owner: true}
	if err := h.Service.Approve(ctx, owner, "p1", agentsettingsapp.ApproveRequest{Repository: "acme/app",
		Path: ".claude/settings.json", SHA256: hashA, Allow: []string{"Bash(make lint)"}}); err != nil {
		t.Fatal(err)
	}
	prepare := func(adapter string) []protocol.SettingsApproval {
		t.Helper()
		forged := []protocol.SettingsApproval{{Path: ".claude/settings.json", SHA256: hashB, Allow: []string{"Bash"}}}
		b, err := ch.Prepare(ctx, "r1", assignCmd(t, protocol.Assign{Step: "s", Fence: 1, Project: "p1", Repository: "acme/app",
			Adapter: adapter, SettingsApprovals: forged}))
		var a protocol.Assign
		if err != nil || json.Unmarshal(b, &a) != nil {
			t.Fatalf("%s %v", b, err)
		}
		return a.SettingsApprovals
	}
	got := prepare(protocol.AdapterClaude)
	if len(got) != 1 || got[0].SHA256 != hashA || !slices.Equal(got[0].Allow, []string{"Bash(make lint)"}) {
		t.Fatalf("approvals %+v", got)
	}
	big := assignCmd(t, protocol.Assign{Step: "s", Fence: 1, Project: "p1", Repository: "acme/app", Adapter: protocol.AdapterClaude,
		Prompt: strings.Repeat("x", protocol.MaxBodyBytes-readRoom)})
	if b, err := ch.Prepare(ctx, "r1", big); err != nil || strings.Contains(string(b), "settingsApprovals") {
		t.Errorf("an assignment too large for the approvals still carries them: %v", err)
	}
	if got := prepare(protocol.AdapterMock); len(got) != 0 {
		t.Errorf("mock agent gets %+v", got)
	}
	seen(hashB) // the file changed
	if got := prepare(protocol.AdapterClaude); len(got) != 0 {
		t.Errorf("stale approval sent: %+v", got)
	}
	v, err := h.Service.View(context.WithoutCancel(ctx), owner, "p1")
	if err != nil || len(v.Repositories) != 1 || !v.Repositories[0].Stale {
		t.Errorf("view %+v, %v", v, err)
	}
}

// AC (KIN-425): what a runner reports of the agent settings is kept under the step's own project and repository (as
// the Control Plane knows them) and shows in the panel's view.
func TestReportedSettingsReachThePanel(t *testing.T) {
	t.Parallel()
	cp, runnerID := plannerCP(t, plannerRouter{})
	cp.wf.Agents = reviewRouter{}
	ctx := t.Context()
	h := wireAgentSettings(cp.inst, newAudit(cp.inst, slog.New(slog.DiscardHandler)), cp.wf, &runnersapp.Channel{}, nil, nil)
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
	hash := strings.Repeat("c", 64)
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Settings: &protocol.AgentSettings{
		RepoFiles: []protocol.SettingsFile{{Path: ".claude/settings.json", SHA256: hash}},
		Repo:      protocol.SettingsLayer{Deny: []string{"Bash(rm:*)"}}, Machine: protocol.SettingsLayer{Allow: []string{"Read"}},
		Dropped: []string{"Bash(make lint)"}}}); err != nil {
		t.Fatal(err)
	}
	v, err := h.Service.View(ctx, agentsettingsapp.Actor{UserID: "u1", Login: "owner", Owner: true}, "p1")
	if err != nil || len(v.Repositories) != 1 || v.Repositories[0].Repository != "acme/app" || len(v.Runners) != 1 ||
		v.Runners[0].RunnerID != runnerID || v.Repositories[0].Dropped[0].Line != "Bash(make lint)" {
		t.Fatalf("view %+v, %v", v, err)
	}
}
