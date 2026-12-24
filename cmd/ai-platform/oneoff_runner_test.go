package main

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-640: the project orchestrator's run has no task. What the Control Plane queues for it must pass the check the
// runner really applies (an installed runner refused it: "invalid assignment: task"), with and without a registered
// repository, and name the same pseudo-task for every message of the project so its CLI session can be resumed.
func TestOneOffRunPassesTheRunnersCheck(t *testing.T) {
	t.Parallel()
	for name, repos := range map[string]bool{"with a repository": true, "without repositories": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cp, runnerID, pool, _ := chatCP(t, t.TempDir())
			cp.wf.Runners = chatPool{pool}
			advertise(t, cp, runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
			ctx := t.Context()
			if !repos {
				if _, err := cp.inst.DB.ExecContext(ctx, "DELETE FROM project_repositories WHERE project_id = 'p1'"); err != nil {
					t.Fatal(err)
				}
			}
			for i, step := range []string{"orch-first", "orch-second"} {
				run := workflowapp.OneOffRun{ProjectID: "p1", StepID: step, Fence: int64(i + 1), Prompt: "What is left?"}
				if i > 0 {
					run.Resume, run.ResumeRunner, run.ResumeAgent = "sess-1", runnerID, "claude"
				}
				if _, ok, err := cp.wf.PlaceOneOff(ctx, run); err != nil || !ok {
					t.Fatalf("placing %s: %v %v", step, ok, err)
				}
			}
			got := chatAssigns(t, cp, runnerID)
			if len(got) != 2 {
				t.Fatalf("assigns %+v", got)
			}
			for _, a := range got {
				as := sessionapp.AssignmentOf(a)
				if err := sessiondomain.CheckAssignment(as, sessiondomain.Policy{Projects: []string{"p1"}}); err != nil {
					t.Fatalf("the runner refuses %+v: %v", a, err)
				}
				if !as.ReadOnly() || !as.Chat() || len(a.Scope) != 0 || a.TestCommand != "" || a.BypassPermissions ||
					a.Task != protocol.ProjectChatTask("p1") {
					t.Fatalf("assign %+v", a)
				}
			}
			if got[1].Resume != "sess-1" {
				t.Fatalf("resume %q", got[1].Resume)
			}
		})
	}
}

// KIN-640: an assignment of a real task keeps its task, and nothing but a chat run is given one.
func TestAssignBodyNamesAPseudoTaskOnlyForATasklessChatRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		a    workflowapp.Assignment
		want string
	}{
		"one-off chat": {workflowapp.Assignment{ProjectID: "p1", Role: workflowapp.RoleChat}, protocol.ProjectChatTask("p1")},
		"task chat":    {workflowapp.Assignment{ProjectID: "p1", TaskID: "T1", Role: workflowapp.RoleChat}, "T1"},
		"not a chat":   {workflowapp.Assignment{ProjectID: "p1", Role: workflowapp.RolePlanner}, ""},
	} {
		if got := assignBody(c.a).Task; got != c.want {
			t.Errorf("%s: task %q, want %q", name, got, c.want)
		}
	}
}
