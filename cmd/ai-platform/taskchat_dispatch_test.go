package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// chatPool offers the runners as chat candidates whatever they advertised, so the dispatcher's own check is what keeps
// a chat turn from an older runner.
type chatPool struct{ *onePool }

func (p chatPool) Candidates(ctx context.Context, projectID string) ([]workflowapp.Candidate, error) {
	cs, err := p.onePool.Candidates(ctx, projectID)
	for i := range cs {
		cs[i].Chats = true
	}
	return cs, err
}

// chatAssigns returns the chat turn assignments in the runner's command log.
func chatAssigns(t *testing.T, cp *controlPlane, runnerID string) []protocol.Assign {
	t.Helper()
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(t.Context(), runnerID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []protocol.Assign
	for _, c := range cmds {
		var a protocol.Assign
		if c.Kind == protocol.CommandAssign && json.Unmarshal(c.Body, &a) == nil && a.Role == protocol.RoleChat {
			out = append(out, a)
		}
	}
	return out
}

// KIN-419 must-have (b), end to end on the Control Plane: a runner that never advertised execution.assign.chat never
// gets a chat turn in its command log, even when routing offers it (the turn stays QUEUED); once it advertises it, the
// turn goes out with role chat and the token cap, and the runner's answer is stored through the channel's ports.
func TestChatTurnThroughTheRunnerChannel(t *testing.T) {
	t.Parallel()
	cp, runnerID, pool, clk := chatCP(t, t.TempDir())
	cp.wf.Runners = chatPool{pool}
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	asked, err := cp.wf.AskTaskChat(ctx, ownerP, task.ID, "Why no rate limit?", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); !errors.Is(err, protocol.ErrAgentUpdateRequired) {
		t.Fatalf("schedule to an old runner: %v", err)
	}
	if got := chatAssigns(t, cp, runnerID); len(got) != 0 {
		t.Fatalf("an old runner got a chat turn: %+v", got)
	}
	if th, _ := cp.wf.TaskChat(ctx, ownerP, task.ID); th.Active == nil || th.Active.State != workflow.ChatQueued {
		t.Fatalf("turn %+v", th.Active)
	}

	advertise(t, cp, runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	as := chatAssigns(t, cp, runnerID)
	if len(as) != 1 {
		t.Fatalf("chat assigns %+v", as)
	}
	a := as[0]
	if a.Step != workflow.ChatStepPrefix+asked.Turn.ID || a.Fence != workflow.ChatFence || a.MaxTokens != workflow.DefaultChatAnswerTokens ||
		a.TimeoutSec != int64(workflow.DefaultChatAnswerTimeout/time.Second) || a.Adapter != "claude" || len(a.Scope) != 0 ||
		a.TestCommand != "" || a.BypassPermissions || !a.Sendable(append(protocol.LegacyCommands(), protocol.CapabilityChat)) {
		t.Fatalf("assign %+v", a)
	}
	ex := runnerExecutions{cp.wf}
	if err := ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, clk.Now(), "claude"); err != nil {
		t.Fatal(err)
	}
	clk.Add(2 * time.Second)
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Model: "opus", Result: "It is in step 2."}); err != nil {
		t.Fatal(err)
	}
	if err := ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, clk.Now()); err != nil {
		t.Fatal(err)
	}
	th, err := cp.wf.TaskChat(ctx, ownerP, task.ID)
	if err != nil || len(th.Messages) != 2 || th.Messages[1].Message.Text != "It is in step 2." || th.Active != nil {
		t.Fatalf("thread %+v %v", th, err)
	}
	// A repeated completion is stale: the runner is told to stop, nothing is stored twice.
	if err := ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, clk.Now()); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("repeat: %v", err)
	}
}

// KIN-419 must-have (a), end to end: a RUNNING turn cancelled by its asker gets an execution.cancel; the runner's late
// answer with the old token is stale (ErrStaleAttempt) and stores nothing.
func TestLateChatAnswerAfterCancelThroughTheChannel(t *testing.T) {
	t.Parallel()
	cp, runnerID, pool, clk := chatCP(t, t.TempDir())
	cp.wf.Runners = chatPool{pool}
	advertise(t, cp, runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	asked, err := cp.wf.AskTaskChat(ctx, ownerP, task.ID, "Why?", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := chatAssigns(t, cp, runnerID)[0]
	ex := runnerExecutions{cp.wf}
	if err := ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, clk.Now(), "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.CancelTaskChat(ctx, ownerP, task.ID, asked.Message.ID); err != nil {
		t.Fatal(err)
	}
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(ctx, runnerID, 0, 100)
	if err != nil || len(cmds) == 0 || cmds[len(cmds)-1].Kind != protocol.CommandCancel {
		t.Fatalf("commands %+v %v", cmds, err)
	}
	if err := ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Result: "late"}); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("late report: %v", err)
	}
	if err := ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, clk.Now()); !errors.Is(err, runners.ErrStaleAttempt) {
		t.Fatalf("late completion: %v", err)
	}
	th, err := cp.wf.TaskChat(ctx, ownerP, task.ID)
	if err != nil || len(th.Messages) != 1 || th.Messages[0].Turn == nil || th.Messages[0].Turn.State != workflow.ChatCancelled {
		t.Fatalf("thread %+v %v", th, err)
	}
}

// KIN-419: the time and token caps the runner reports FAIL the turn with why (the code travels with the failure).
func TestChatBudgetFailureThroughTheChannel(t *testing.T) {
	t.Parallel()
	cp, runnerID, pool, _ := chatCP(t, t.TempDir())
	cp.wf.Runners = chatPool{pool}
	advertise(t, cp, runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.AskTaskChat(ctx, ownerP, task.ID, "Explain everything", ""); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := chatAssigns(t, cp, runnerID)[0]
	if err := (runnerExecutions{cp.wf}).FailAttemptWithCode(ctx, runnerID, a.Step, a.Fence, protocol.FailureBudget, "over budget",
		time.Now()); err != nil {
		t.Fatal(err)
	}
	th, err := cp.wf.TaskChat(ctx, ownerP, task.ID)
	if err != nil || th.Messages[0].Turn == nil || th.Messages[0].Turn.State != workflow.ChatFailed ||
		th.Messages[0].Turn.Reason == "" {
		t.Fatalf("thread %+v %v", th, err)
	}
}
