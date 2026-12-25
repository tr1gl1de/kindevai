package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-644: on a running task, MCP answers an agent's question only where the panel would not ask to confirm, and
// stops and continues the task through the same use cases as the UI.
func TestMCPAnswersStopsAndContinues(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		risk       workflow.Risk
		answerable bool
	}{{workflow.RiskL1, true}, {workflow.RiskL2, false}} {
		t.Run(string(c.risk), func(t *testing.T) {
			t.Parallel()
			cp, runnerID := plannerCP(t, plannerRouter{})
			cp.wf.Agents = reviewRouter{}
			ctx := t.Context()
			calls := &recordedCalls{}
			svc := &operations.Service{Audit: calls, Panel: &panel.Panel{Workflow: cp.wf,
				ProjectsService: &projectsapp.Service{Repo: projectsdb.New(cp.inst.DB), Now: time.Now}}}
			me := operations.Subject{Principal: ownerP, CanAct: true, AllProjects: true,
				Origin: operations.Origin{Via: "MCP", Ref: "t1", Name: "laptop"}}
			run := func(tool string, args map[string]any) (string, error) {
				raw, _ := json.Marshal(args)
				out, err := svc.Run(ctx, me, tool, raw)
				b, _ := json.Marshal(out)
				return string(b), err
			}

			task := approvedTask(t, cp, c.risk)
			// KIN-144: a program reading the chat is not the person on the page.
			cp.wf.Viewers = &workflowapp.Viewers{}
			if _, err := run("get_task_messages", map[string]any{"taskId": task.ID}); err != nil {
				t.Fatal(err)
			}
			if cp.wf.Viewers.Present(ownerP.UserID, task.ID, time.Now()) {
				t.Fatal("reading over MCP counted as looking at the page")
			}
			a := lastAssign(t, cp, runnerID)
			ex := runnerExecutions{cp.wf}
			ask := `{"version":1,"kind":"choice","question":"Which store?","options":[{"id":"sqlite","label":"SQLite"},` +
				`{"id":"files","label":"Files"}],"recommended":"sqlite"}`
			for _, err := range []error{ex.StartAttempt(ctx, runnerID, a.Step, a.Fence, time.Now(), a.Adapter),
				ex.RecordAgentReport(ctx, runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Decision: []byte(ask)}),
				ex.CompleteAttempt(ctx, runnerID, a.Step, a.Fence, time.Now())} {
				if err != nil {
					t.Fatal(err)
				}
			}
			open, err := cp.wf.TaskDecisions(ctx, ownerP, task.ID)
			if err != nil || len(open.Decisions) != 1 {
				t.Fatalf("%+v %v", open, err)
			}
			got, err := run("get_task", map[string]any{"taskId": task.ID})
			var view operations.TaskDetail
			if err != nil || json.Unmarshal([]byte(got), &view) != nil || len(view.Questions) != 1 ||
				view.Questions[0].Answerable != c.answerable || len(view.WaitingFor) == 0 {
				t.Fatalf("%s %v", got, err)
			}

			if _, err := run("stop_task", map[string]any{"taskId": task.ID}); err != nil {
				t.Fatal(err)
			}
			if paused, err := cp.wf.TaskWithPause(ctx, task.ID); err != nil || !paused.Paused {
				t.Fatalf("not paused %v", err)
			}
			if _, err := run("continue_task", map[string]any{"taskId": task.ID}); err != nil {
				t.Fatal(err)
			}
			if paused, err := cp.wf.TaskWithPause(ctx, task.ID); err != nil || paused.Paused {
				t.Fatalf("still paused %v", err)
			}

			_, err = run("answer_question", map[string]any{"taskId": task.ID, "questionId": open.Decisions[0].ID, "option": "files"})
			after, lerr := cp.wf.TaskDecisions(ctx, ownerP, task.ID)
			if lerr != nil {
				t.Fatal(lerr)
			}
			var refused *operations.Refusal
			switch {
			case c.answerable && (err != nil || after.Decisions[0].State != workflow.DecisionAnswered || after.Decisions[0].Choice != "files"):
				t.Fatalf("not answered: %v %+v", err, after.Decisions[0])
			case !c.answerable && (!errors.As(err, &refused) || after.Decisions[0].State != workflow.DecisionOpen):
				t.Fatalf("an %s question answered over MCP: %v", c.risk, err)
			}
			for _, call := range calls.got {
				// The row written before an action names what the client asked for; its task is not admitted yet.
				if call.TaskID != task.ID || (call.Outcome != "started" && call.ProjectID != "p1") {
					t.Fatalf("recorded %+v", call)
				}
			}
		})
	}
}

type recordedCalls struct{ got []operations.Call }

func (r *recordedCalls) RecordCall(_ context.Context, c operations.Call) error {
	r.got = append(r.got, c)
	return nil
}

// approvedTask is a task whose one-step plan of the risk is accepted and dispatched.
func approvedTask(t *testing.T, cp *controlPlane, risk workflow.Risk) workflow.Task {
	t.Helper()
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a store"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: risk, MaxParallel: 1, Summary: "Add it",
		Steps: []workflow.PlanStep{{Key: "api", Title: "Add the store", Repository: "acme/app", Scope: []string{"api/**"}}}}
	if _, err := cp.wf.SubmitPlan(ctx, task.ID, plan, "u1"); err != nil {
		t.Fatal(err)
	}
	if got, err := cp.wf.Task(ctx, task.ID); err != nil {
		t.Fatal(err)
	} else if got.State == workflow.TaskAwaitingApproval {
		approve(t, cp, task.ID)
	}
	if err := cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	return task
}

func approve(t *testing.T, cp *controlPlane, taskID string) {
	t.Helper()
	items, err := cp.approvals.List(t.Context(), ownerP, approvalsapp.ListQuery{TaskID: taskID,
		States: []approvals.State{approvals.StatePending}})
	if err != nil || len(items) == 0 {
		t.Fatalf("no pending approval: %v", err)
	}
	for _, it := range items {
		if it.Scope != approvals.ScopeExecute {
			continue
		}
		if _, err := cp.approvals.Decide(t.Context(), ownerP, it.ID, approvalsapp.DecideInput{Approve: true, Revision: it.Revision,
			PlanHash: it.PlanHash}); err != nil {
			t.Fatal(err)
		}
	}
}
