package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// fakeFlow records which workflow commands an action reached, with the principal and the request key.
type fakeFlow struct {
	calls []string
	tasks map[string]workflowdomain.Task // by request key: what the first try created
	err   error
}

func (f *fakeFlow) log(p auth.Principal, format string, a ...any) {
	f.calls = append(f.calls, p.UserID+":"+fmt.Sprintf(format, a...))
}
func (f *fakeFlow) CreateTaskAs(_ context.Context, p auth.Principal, in workflowapp.ManualTask) (workflowdomain.Task, error) {
	f.log(p, "create %s %s key=%s", in.ProjectID, in.Title, in.RequestKey)
	if t, ok := f.tasks[in.RequestKey]; ok {
		return t, nil // a retry gets the earlier task, in whatever state it reached
	}
	t := workflowdomain.Task{ID: "t-new", State: workflowdomain.TaskCreated}
	f.tasks[in.RequestKey] = t
	return t, f.err
}
func (f *fakeFlow) StartPlanning(_ context.Context, p auth.Principal, id string) (workflowdomain.Task, error) {
	f.log(p, "plan %s", id)
	t := f.tasks["act1"]
	t.State = workflowdomain.TaskAnalyzing
	f.tasks["act1"] = t
	return t, nil
}
func (f *fakeFlow) CancelTaskAs(_ context.Context, p auth.Principal, id, _ string) (workflowdomain.Task, error) {
	f.log(p, "cancel %s", id)
	return workflowdomain.Task{}, f.err
}
func (f *fakeFlow) InterruptTask(_ context.Context, p auth.Principal, id, _, key string) (workflowapp.Interrupted, error) {
	f.log(p, "interrupt %s key=%s", id, key)
	return workflowapp.Interrupted{}, f.err
}
func (f *fakeFlow) PostAgentNoteKeyed(_ context.Context, p auth.Principal, id, text, key string) (workflowdomain.AgentNote, bool, error) {
	f.log(p, "note %s %q key=%s", id, text, key)
	return workflowdomain.AgentNote{}, false, f.err
}
func (f *fakeFlow) PauseTaskAs(_ context.Context, p auth.Principal, id string) (workflowdomain.Task, error) {
	f.log(p, "pause %s", id)
	return workflowdomain.Task{}, f.err
}
func (f *fakeFlow) ResumeTaskAs(_ context.Context, p auth.Principal, id string) (workflowdomain.Task, error) {
	f.log(p, "resume %s", id)
	return workflowdomain.Task{}, f.err
}
func (f *fakeFlow) RaiseTaskAs(_ context.Context, p auth.Principal, id string) (workflowdomain.Task, error) {
	f.log(p, "raise %s", id)
	return workflowdomain.Task{}, f.err
}

var asOwner = auth.Principal{UserID: "u1", Owner: true}

func TestExecutorMapsActionsToCommandsAsTheActor(t *testing.T) {
	t.Parallel()
	f := &fakeFlow{tasks: map[string]workflowdomain.Task{}}
	e := orchestratorExecutor{f}
	for _, a := range []orchdomain.Action{
		{Type: orchdomain.ActionCreateTask, Title: "T", Text: "do"},
		{Type: orchdomain.ActionCancelTask, TaskID: "a"},
		{Type: orchdomain.ActionInterruptTask, TaskID: "b"},
		{Type: orchdomain.ActionRevisePlan, TaskID: "c", Text: "n"},
		{Type: orchdomain.ActionPauseTask, TaskID: "d"},
		{Type: orchdomain.ActionResumeTask, TaskID: "e"},
		{Type: orchdomain.ActionReorder, TaskIDs: []string{"x", "y"}},
		{Type: orchdomain.ActionAnswer, TaskID: "f", Text: "hi"},
	} {
		if err := e.Execute(t.Context(), "act1", "p1", asOwner, a); err != nil {
			t.Fatalf("%s: %v", a.Type, err)
		}
	}
	want := []string{"u1:create p1 T key=act1", "u1:plan t-new", "u1:cancel a", "u1:interrupt b key=act1", `u1:note c "n" key=act1`,
		"u1:pause d", "u1:resume e", "u1:raise y", "u1:raise x"}
	if fmt.Sprint(f.calls) != fmt.Sprint(want) {
		t.Fatalf("calls %v", f.calls)
	}
}

// A retry after a crash between running and recording: the same action id does not create or plan a second time.
func TestExecutorIsIdempotentOnActionID(t *testing.T) {
	t.Parallel()
	f := &fakeFlow{tasks: map[string]workflowdomain.Task{}}
	e := orchestratorExecutor{f}
	a := orchdomain.Action{Type: orchdomain.ActionCreateTask, Title: "T"}
	for i := 0; i < 2; i++ {
		if err := e.Execute(t.Context(), "act1", "p1", asOwner, a); err != nil {
			t.Fatal(err)
		}
	}
	plans := 0
	for _, c := range f.calls {
		if c == "u1:plan t-new" {
			plans++
		}
	}
	if plans != 1 {
		t.Fatalf("planned %d times: %v", plans, f.calls)
	}
	// A state the action already reached is success; a refusal of the person's rights is not.
	f.err = fmt.Errorf("pause: %w", workflowdomain.ErrInvalidTransition)
	if err := e.Execute(t.Context(), "act2", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionPauseTask, TaskID: "d"}); err != nil {
		t.Fatal(err)
	}
	f.err = errForbidden
	if err := e.Execute(t.Context(), "act3", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionPauseTask, TaskID: "d"}); !errors.Is(err, errForbidden) {
		t.Fatalf("err %v", err)
	}
}

// The runner channel: an orchestrator run's reports reach the orchestrator, never the workflow; a stale one is stale.
func TestOrchestratorExecutionsRouteRunSteps(t *testing.T) {
	t.Parallel()
	ex := orchestratorExecutions{runs: &orchapp.Runs{}}
	err := ex.CheckAttempt(t.Context(), "r1", "orch-nope", 1)
	if !errors.Is(err, runnersdomain.ErrStaleAttempt) {
		t.Fatalf("unknown run: %v", err)
	}
	if err := ex.RecordPush(t.Context(), "r1", "orch-nope", 1, protocol.WorkspacePushed{}); !errors.Is(err, runnersdomain.ErrEventRejected) {
		t.Fatalf("push of a run must be refused: %v", err)
	}
	if err := ex.RecordConflicts(t.Context(), "r1", "orch-nope", 1, protocol.MergeReport{}); !errors.Is(err, runnersdomain.ErrEventRejected) {
		t.Fatalf("merge of a run must be refused: %v", err)
	}
	ok, err := ex.CompleteAttemptWithReport(t.Context(), "r1", "orch-nope", 1, time.Time{}, &protocol.AgentReport{Result: `{"reply":"x"}`})
	if !ok || !errors.Is(err, runnersdomain.ErrStaleAttempt) {
		t.Fatalf("complete of an unknown run: %v %v", ok, err)
	}
}

func TestOrchestratorReconcilerHidesRunsFromTheWorkflow(t *testing.T) {
	t.Parallel()
	var got protocol.ReconcileResponse
	r := orchestratorReconciler{inner: reconcilerFunc(func(resp protocol.ReconcileResponse) { got = resp })}
	err := r.Reconciled(t.Context(), "r1", protocol.ReconcileResponse{Attempts: []protocol.AttemptStatus{{Step: "orch-1"}, {Step: "s1"}}})
	if err != nil || len(got.Attempts) != 1 || got.Attempts[0].Step != "s1" {
		t.Fatalf("%+v %v", got, err)
	}
}

type reconcilerFunc func(protocol.ReconcileResponse)

func (f reconcilerFunc) Reconciled(_ context.Context, _ string, r protocol.ReconcileResponse) error {
	f(r)
	return nil
}

var errForbidden = errors.New("forbidden")
