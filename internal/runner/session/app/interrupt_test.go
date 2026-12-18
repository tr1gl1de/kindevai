package app

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func interruptCommand(t *testing.T, x *Executor, step string, fence int64) {
	t.Helper()
	body, _ := json.Marshal(protocol.Cancel{Step: step, Fence: fence, Reason: protocol.CancelInterrupted})
	if err := x.Command(t.Context(), protocol.Command{ID: "i", Kind: protocol.CommandCancel, Body: body}); err != nil {
		t.Fatal(err)
	}
}

// KIN-532: an interrupt while a tool call runs waits for the call's result (the safe point), then stops the CLI; the
// attempt ends cancelled with the reason "interrupted" and the report keeps the CLI session for the resume.
func TestInterruptWaitsForTheRunningToolCall(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, Tool: "Bash", ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	time.Sleep(50 * time.Millisecond)
	if n := len(ev.ofKind(protocol.EventFailed)); n != 0 || len(l.proc(0).sent()) != 0 {
		t.Fatalf("stopped in the middle of a tool call (%d failed events, signals %v)", n, l.proc(0).sent())
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "t1"})
	f := failedWith(t, ev)
	if f.Code != protocol.FailureCancelled || f.Reason != "cancelled: "+protocol.CancelInterrupted || f.Agent == nil ||
		f.Agent.Session != "sess-1" {
		t.Fatalf("failure %+v", f)
	}
}

// KIN-532: with no tool call in flight the CLI stops at once.
func TestInterruptBetweenToolCallsStopsAtOnce(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, Tool: "Read", ToolID: "t1"})
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	if f := failedWith(t, ev); f.Reason != "cancelled: interrupted" {
		t.Fatalf("failure %+v", f)
	}
}

// KIN-532: parallel tool calls: the safe point is when the last one has its result.
func TestInterruptWaitsForEveryParallelToolCall(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, ToolID: "a"})
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, ToolID: "b"})
	interruptCommand(t, x, "S1", 1)
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "a"})
	time.Sleep(50 * time.Millisecond)
	if n := len(ev.ofKind(protocol.EventFailed)); n != 0 {
		t.Fatal("stopped with a tool call still running")
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "b"})
	failedWith(t, ev)
}

// KIN-532: an attempt without an AI CLI (the mock agent) has no tool calls: it stops at once.
func TestInterruptStopsAnAttemptWithoutACLI(t *testing.T) {
	t.Parallel()
	x, l, _, ev, _ := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), assignment("P1")); err != nil {
		t.Fatal(err)
	}
	interruptCommand(t, x, "S1", 1)
	failedWith(t, ev)
}

// KIN-532: an interrupt of an unknown or finished attempt is ignored.
func TestInterruptOfAnUnknownAttemptIsIgnored(t *testing.T) {
	t.Parallel()
	x, _, _, _, _ := newCLIExecutor()
	interruptCommand(t, x, "nope", 9)
}

// KIN-532 AC: the worktree is intact after an interrupt: its leftover work is committed to the step's branch (the
// workspace is finished as for any ending, its changes reported before the end), and the attempt ends cancelled with the
// CLI's session, not failed by a crash.
func TestInterruptKeepsTheWorktreesWorkOnTheBranch(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	ws := &fakeWorkspaces{}
	x.Workspaces = ws
	a := cliAssignment(domain.AgentClaude)
	a.Base, a.Token = "dev", domain.NewSecret("ghs_tok")
	if err := x.Assign(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "launch", func() bool {
		ag.mu.Lock()
		defer ag.mu.Unlock()
		return l.count() == 1 && len(ag.follows) == 1
	})
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, Tool: "Edit", ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "t1"})
	f := failedWith(t, ev)
	if f.Code != protocol.FailureCancelled || f.Agent == nil || f.Agent.Session != "sess-1" {
		t.Fatalf("failure %+v", f)
	}
	if got := ws.done(); len(got) != 1 || got[0] != "S1-1" {
		t.Fatalf("finished %v: the work was not saved to the branch", got)
	}
	kinds := ev.kinds()
	if i, j := slices.Index(kinds, protocol.EventWorkspaceChanges), slices.Index(kinds, protocol.EventFailed); i < 0 || j < i {
		t.Fatalf("events %v: the changes are reported before the end", kinds)
	}
}

// KIN-532: a tool call that never gets its result (killed, or running very long) does not hold the interrupt for ever:
// at the deadline the CLI is stopped anyway.
func TestInterruptStopsAtTheDeadlineWhenTheToolCallNeverEnds(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	x.InterruptWait = 100 * time.Millisecond
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, Tool: "Bash", ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	if f := failedWith(t, ev); f.Reason != "cancelled: interrupted" {
		t.Fatalf("failure %+v", f)
	}
}

// KIN-532: the owner sees the stop wait for the tool call in the attempt's log.
func TestInterruptReportsThatItWaits(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	waitFor(t, "pending event", func() bool {
		for _, e := range ev.ofKind(protocol.EventAgent) {
			if strings.Contains(e.body, "interrupt_pending") {
				return true
			}
		}
		return false
	})
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "t1"})
	failedWith(t, ev)
}

// KIN-532: after a runner restart the calls in flight are unknown (the follower starts beyond the offsets read): the
// interrupt does not stop the CLI at once, in the middle of a call it cannot see, but at its deadline.
func TestInterruptOfAnAdoptedRunWaitsForTheDeadline(t *testing.T) {
	t.Parallel()
	var sp safePoint
	sp.unknown = true
	reached := sp.ask()
	select {
	case <-reached:
		t.Fatal("an adopted run counted as at a safe point")
	default:
	}
	sp.observe(domain.AgentEvent{Kind: domain.EventToolResult})
	select {
	case <-reached:
		t.Fatal("an adopted run reached the safe point by a result")
	default:
	}
}

// KIN-532: an interrupt after a cancel (the attempt is already stopping) changes nothing: the attempt ends cancelled
// for the cancel's reason.
func TestInterruptAfterACancelIsIgnored(t *testing.T) {
	t.Parallel()
	x, l, _, ev, _ := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	x.Cancel("S1", 1, protocol.CancelCancelled)
	interruptCommand(t, x, "S1", 1)
	if f := failedWith(t, ev); f.Reason != "cancelled: cancelled" {
		t.Fatalf("failure %+v", f)
	}
}

// KIN-532: a cancel while an interrupt waits for the safe point stops the attempt for the cancel's reason at once, and
// the safe point reached later stops nothing twice.
func TestCancelWhileAnInterruptWaits(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	l.termExit = true
	if err := x.Assign(t.Context(), cliAssignment(domain.AgentClaude)); err != nil {
		t.Fatal(err)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolUse, ToolID: "t1"})
	interruptCommand(t, x, "S1", 1)
	x.Cancel("S1", 1, protocol.CancelCancelled)
	if f := failedWith(t, ev); f.Reason != "cancelled: cancelled" {
		t.Fatalf("failure %+v", f)
	}
	ag.live(0, domain.AgentEvent{Kind: domain.EventToolResult, ToolID: "t1"})
	time.Sleep(50 * time.Millisecond)
	if n := len(ev.ofKind(protocol.EventFailed)); n != 1 {
		t.Fatalf("%d terminal events", n)
	}
}
