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

// purges lists the tasks the runner was told to purge, in order.
func purges(t *testing.T, cp *controlPlane, runnerID string) []string {
	t.Helper()
	cmds, err := runnersdb.New(cp.inst.DB).CommandsAfter(t.Context(), runnerID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cmds {
		if c.Kind != protocol.CommandSessionsPurge {
			continue
		}
		var p protocol.SessionsPurge
		if err := json.Unmarshal(c.Body, &p); err != nil || p.Validate() != nil || p.Project != "p1" {
			t.Fatalf("purge %s %v", c.Body, err)
		}
		out = append(out, p.Task)
	}
	return out
}

func advertise(t *testing.T, cp *controlPlane, runnerID string, kinds ...string) {
	t.Helper()
	if err := runnersdb.New(cp.inst.DB).SaveCapabilities(t.Context(), runnerID, runners.Capabilities{
		ReportedAt: time.Now(), AgentVersion: "v0.3.0", Commands: kinds}); err != nil {
		t.Fatal(err)
	}
}

func sweepSessions(t *testing.T, cp *controlPlane, want int) {
	t.Helper()
	if n, err := cp.wf.SweepSessions(t.Context()); err != nil || n != want {
		t.Fatalf("swept %d tasks (want %d): %v", n, want, err)
	}
}

// AC (KIN-239): a task that reached a final state has its runners remove its CLI sessions once the grace of its files
// passed, and once only; an open task's sessions stay however old they are.
func TestFinishedTaskSessionsPurged(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	wireSessionPurge(cp.wf, cp.inst, cp.channel)
	advertise(t, cp, runnerID, protocol.CommandAssign, protocol.CommandCancel, protocol.CommandSessionsPurge)
	done := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L1", "api/**"))
	open := plannedTask(t, cp, clk, runnerID, planJSON("Logout", "L1", "api/**"))
	if _, err := cp.wf.CancelTask(t.Context(), done.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	clk.Add(59 * time.Minute)
	sweepSessions(t, cp, 0)
	if got := purges(t, cp, runnerID); len(got) != 0 {
		t.Fatalf("purged within the grace: %v", got)
	}
	clk.Add(2 * time.Minute)
	sweepSessions(t, cp, 1)
	sweepSessions(t, cp, 0)
	if got := purges(t, cp, runnerID); len(got) != 1 || got[0] != done.ID {
		t.Fatalf("purges %v", got)
	}
	clk.Add(60 * 24 * time.Hour)
	sweepSessions(t, cp, 0)
	if s, err := cp.wf.PlannerSession(t.Context(), open.ID); err != nil || s.Session != "sess-1" {
		t.Fatalf("the open task's session %+v %v", s, err)
	}
}

// AC (KIN-239): a FAILED task may be retried. Within its longer grace the retry resumes the session; after it the
// sessions are gone, and the retry starts a new one instead of resuming a missing one. Finished again, the task is
// purged again.
func TestRetriedTaskKeepsItsSession(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	ctx := t.Context()
	wireSessionPurge(cp.wf, cp.inst, cp.channel)
	advertise(t, cp, runnerID, protocol.CommandAssign, protocol.CommandCancel, protocol.CommandSessionsPurge)
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	plan := func() protocol.Assign {
		t.Helper()
		if _, err := cp.wf.StartPlanning(ctx, ownerP, task.ID); err != nil {
			t.Fatal(err)
		}
		var first protocol.Assign
		for i := range workflow.MaxPlanningAttempts { // every answer is no plan: the task fails
			if err := cp.wf.Schedule(ctx); err != nil {
				t.Fatal(err)
			}
			a := playTurn(t, cp, clk, runnerID, protocol.AgentReport{Session: "sess-1", Result: "no plan"}, time.Second)
			if i == 0 {
				first = a
			}
		}
		if got := cp.detail(t, task.ID).Task.State; got != workflow.TaskFailed {
			t.Fatalf("task is %s", got)
		}
		return first
	}
	if a := plan(); a.Resume != "" {
		t.Fatalf("the first attempt resumes %q", a.Resume)
	}
	clk.Add(6 * 24 * time.Hour) // longer than a COMPLETED task's grace
	sweepSessions(t, cp, 0)
	if a := plan(); a.Resume != "sess-1" {
		t.Fatalf("a retry within the grace resumes %q", a.Resume)
	}
	clk.Add(8 * 24 * time.Hour)
	sweepSessions(t, cp, 1)
	if a := plan(); a.Resume != "" {
		t.Fatalf("a retry after the purge resumes %q", a.Resume)
	}
	clk.Add(8 * 24 * time.Hour)
	sweepSessions(t, cp, 1)
	if got := purges(t, cp, runnerID); len(got) != 2 || got[0] != task.ID || got[1] != task.ID {
		t.Fatalf("purges %v", got)
	}
}

// AC (KIN-239): the protocol change is additive. A runner that does not advertise the command gets none and the task
// is done with; its store keeps the 30-day expiry.
func TestOlderRunnerGetsNoSessionPurge(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	wireSessionPurge(cp.wf, cp.inst, cp.channel)
	task := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L1", "api/**"))
	if _, err := cp.wf.CancelTask(t.Context(), task.ID, "not needed"); err != nil {
		t.Fatal(err)
	}
	clk.Add(2 * time.Hour)
	sweepSessions(t, cp, 1)
	if got := purges(t, cp, runnerID); len(got) != 0 {
		t.Fatalf("purges %v", got)
	}
}

// failingSessions cannot reach the runners of one task.
type failingSessions struct {
	runnerSessions
	task string
}

func (f failingSessions) PurgeSessions(ctx context.Context, t workflow.Task, ranOn []string) error {
	if t.ID == f.task {
		return errors.New("no command log")
	}
	return f.runnerSessions.PurgeSessions(ctx, t, ranOn)
}

// KIN-239: a task whose purge fails is tried again with the next sweep and holds up no other task.
func TestFailedSessionPurgeHoldsUpNoOtherTask(t *testing.T) {
	t.Parallel()
	cp, runnerID, _, clk := chatCP(t, t.TempDir())
	wireSessionPurge(cp.wf, cp.inst, cp.channel)
	advertise(t, cp, runnerID, protocol.CommandAssign, protocol.CommandCancel, protocol.CommandSessionsPurge)
	var ids []string
	for range 2 {
		task := plannedTask(t, cp, clk, runnerID, planJSON("Login", "L1", "api/**"))
		if _, err := cp.wf.CancelTask(t.Context(), task.ID, "not needed"); err != nil {
			t.Fatal(err)
		}
		clk.Add(time.Second)
		ids = append(ids, task.ID)
	}
	clk.Add(2 * time.Hour)
	works := cp.wf.RunnerSessions
	cp.wf.RunnerSessions = failingSessions{works.(runnerSessions), ids[0]}
	if n, err := cp.wf.SweepSessions(t.Context()); err == nil || n != 1 {
		t.Fatalf("swept %d %v", n, err)
	}
	cp.wf.RunnerSessions = works
	sweepSessions(t, cp, 1)
	if got := purges(t, cp, runnerID); len(got) != 2 || got[0] != ids[1] || got[1] != ids[0] {
		t.Fatalf("purges %v, tasks %v", got, ids)
	}
}
