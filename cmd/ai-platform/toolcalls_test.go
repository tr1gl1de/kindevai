package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-497 AC: the plan chat's answer shows the tool calls of the turn that wrote it, read from the attempt's recorded
// execution.agent events (one read path with the attempt log: masked, bounded, in the runner's order and time).
func TestPlanChatAnswerShowsItsTurnsToolCalls(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	wireAttemptLog(cp.wf, cp.inst)
	ctx := t.Context()
	task := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L2", "internal/login/**"))
	if _, err := cp.wf.PostMessage(ctx, ownerP, task.ID, "Which files change?"); err != nil {
		t.Fatal(err)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := playTurn(t, cp, clk, runnerID, protocol.AgentReport{Session: "sess-1", Result: "Only internal/login."}, time.Second)
	repo := runnersdb.New(cp.inst.DB)
	at := clk.Now()
	for i, ev := range []protocol.AgentEvent{
		{Kind: "text", Text: "let me look"},
		{Kind: "tool_use", ID: "toolu_1", Tool: "Grep", Input: `{"pattern":"login","path":"internal"}`},
		{Kind: "tool_result", ID: "toolu_1", Text: "internal/login/api.go\ntoken=ghp_Ab1Cd2Ef3Gh4Ij5Kl6Mn7"},
		{Kind: "tool_use", ID: "toolu_2", Tool: "Read", Input: `{"file_path":"internal/login/api.go"}`},
		{Kind: "tool_result", ID: "toolu_2", Text: "no such file", Failed: true},
	} {
		body, _ := json.Marshal(ev)
		if err := repo.RecordEvent(ctx, runners.AttemptEvent{RunnerID: runnerID, Step: a.Step, Fence: a.Fence, AttemptSeq: int64(100 + i),
			Kind: protocol.EventAgent, Body: body, Outcome: runners.OutcomeApplied, RunnerAt: at.Add(time.Duration(i) * time.Second),
			ReceivedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	th := cp.thread(t, task.ID)
	var answer workflow.DiscussionMessage
	for _, m := range th.Messages {
		if m.Role == workflow.RoleAssistant {
			answer = m
		}
	}
	calls := th.Tools[answer.ID].Calls
	if len(calls) != 2 {
		t.Fatalf("tools %+v", th.Tools)
	}
	g, r := calls[0], calls[1]
	if g.Tool != "Grep" || g.Summary != "login" || g.Status != workflow.ToolDone || g.Duration != time.Second ||
		!strings.HasPrefix(g.Output, "internal/login/api.go\n") || strings.Contains(g.Output, "ghp_") {
		t.Fatalf("grep %+v", g)
	}
	if r.Tool != "Read" || r.Status != workflow.ToolFailed || r.Output != "no such file" {
		t.Fatalf("read %+v", r)
	}
}
