package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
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
	// planErr is what StartPlanning answers.
	planErr error
	// interruptErr is what InterruptTask answers.
	interruptErr error
	// raiseErr maps a task id to what RaiseTaskAs answers for it.
	raiseErr map[string]error
	// now is what TaskWithPause answers: the task as it is.
	now workflowdomain.Task
}

func (f *fakeFlow) TaskWithPause(context.Context, string) (workflowdomain.Task, error) {
	return f.now, nil
}

func (f *fakeFlow) CreateReport(_ context.Context, p auth.Principal, n workflowapp.NewReport) (workflowdomain.Report, bool, error) {
	f.log(p, "report %s %q %q %s", n.ProjectID, n.Title, n.Brief, n.RequestKey)
	return workflowdomain.Report{}, false, f.err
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
	if f.planErr != nil {
		return workflowdomain.Task{}, f.planErr
	}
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
	return workflowapp.Interrupted{}, f.interruptErr
}
func (f *fakeFlow) PostAgentNoteKeyed(_ context.Context, p auth.Principal, id, text, key string) (workflowdomain.AgentNote, bool, error) {
	f.log(p, "note %s %q key=%s", id, text, key)
	return workflowdomain.AgentNote{}, false, f.err
}
func (f *fakeFlow) ReviseStepsAs(_ context.Context, p auth.Principal, id string, steps json.RawMessage, msg string, _ int) (workflowdomain.PlanRevision, error) {
	f.log(p, "revise %s %s msg=%s", id, steps, msg)
	return workflowdomain.PlanRevision{}, f.err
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
	if err := f.raiseErr[id]; err != nil {
		return workflowdomain.Task{}, err
	}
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
		{Type: orchdomain.ActionNoteTask, TaskID: "c", Text: "n"},
		{Type: orchdomain.ActionRevisePlan, TaskID: "c2", Steps: json.RawMessage(`[{"key":"a"}]`)},
		{Type: orchdomain.ActionPauseTask, TaskID: "d"},
		{Type: orchdomain.ActionResumeTask, TaskID: "e"},
		{Type: orchdomain.ActionReorder, TaskIDs: []string{"x", "y"}},
		{Type: orchdomain.ActionAnswer, TaskID: "f", Text: "hi"},
		{Type: orchdomain.ActionCreateReport, Title: "R", Text: "all"},
	} {
		if _, err := e.Execute(t.Context(), "act1", "p1", asOwner, a); err != nil {
			t.Fatalf("%s: %v", a.Type, err)
		}
	}
	want := []string{"u1:create p1 T key=act1", "u1:plan t-new", "u1:cancel a", "u1:interrupt b key=act1", `u1:note c "n" key=act1`, `u1:revise c2 [{"key":"a"}] msg=act1`,
		"u1:pause d", "u1:resume e", "u1:raise y", "u1:raise x", `u1:report p1 "R" "all" act1`}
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
		out, err := e.Execute(t.Context(), "act1", "p1", asOwner, a)
		if err != nil || out.TaskID != "t-new" { // KIN-572: the first try and its replay name the same task
			t.Fatalf("try %d: %+v %v", i, out, err)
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
	f.now = workflowdomain.Task{State: workflowdomain.TaskRunning, Paused: true}
	if _, err := e.Execute(t.Context(), "act2", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionPauseTask, TaskID: "d"}); err != nil {
		t.Fatal(err)
	}
	f.err = errForbidden
	if _, err := e.Execute(t.Context(), "act3", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionPauseTask, TaskID: "d"}); !errors.Is(err, errForbidden) {
		t.Fatalf("err %v", err)
	}
}

// KIN-582: a refused change of state is success only for a task that is in the wanted state; else it says which one.
func TestExecutorSucceedsOnlyInTheWantedState(t *testing.T) {
	t.Parallel()
	task := func(s workflowdomain.TaskState, paused bool) workflowdomain.Task {
		return workflowdomain.Task{State: s, Paused: paused}
	}
	for name, c := range map[string]struct {
		typ   orchdomain.ActionType
		now   workflowdomain.Task
		state string // "": success
	}{
		"cancel cancelled":   {orchdomain.ActionCancelTask, task(workflowdomain.TaskCancelled, false), ""},
		"cancel completed":   {orchdomain.ActionCancelTask, task(workflowdomain.TaskCompleted, false), "COMPLETED"},
		"pause paused":       {orchdomain.ActionPauseTask, task(workflowdomain.TaskRunning, true), ""},
		"pause failed":       {orchdomain.ActionPauseTask, task(workflowdomain.TaskFailed, false), "FAILED"},
		"resume running":     {orchdomain.ActionResumeTask, task(workflowdomain.TaskRunning, false), ""},
		"resume cancelled":   {orchdomain.ActionResumeTask, task(workflowdomain.TaskCancelled, false), "CANCELLED"},
		"resume blocked":     {orchdomain.ActionResumeTask, task(workflowdomain.TaskBlocked, false), "BLOCKED"},
		"resume still pause": {orchdomain.ActionResumeTask, task(workflowdomain.TaskRunning, true), "PAUSED"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &fakeFlow{tasks: map[string]workflowdomain.Task{}, err: fmt.Errorf("no: %w", workflowdomain.ErrInvalidTransition), now: c.now}
			out, err := orchestratorExecutor{f}.Execute(t.Context(), "act1", "p1", asOwner, orchdomain.Action{Type: c.typ, TaskID: "d"})
			var ee *orchdomain.ExecError
			switch {
			case c.state == "" && err != nil:
				t.Fatal(err)
			case c.state != "" && (!errors.As(err, &ee) || ee.Reason != orchdomain.ReasonWrongState || out.Text != c.state || !errors.Is(err, orchdomain.ErrRefused)):
				t.Fatalf("%+v %v", out, err)
			}
		})
	}
}

// KIN-572: a task that was created but could not be planned is still named by the failed action.
func TestExecutorNamesTheTaskItCouldNotPlan(t *testing.T) {
	t.Parallel()
	f := &fakeFlow{tasks: map[string]workflowdomain.Task{}, planErr: errors.New("storage down")}
	out, err := orchestratorExecutor{f}.Execute(t.Context(), "act1", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionCreateTask, Title: "T"})
	if err == nil || out.TaskID != "t-new" {
		t.Fatalf("%+v %v", out, err)
	}
}

// The runner channel: an orchestrator run's reports reach the orchestrator, never the workflow; a stale one is stale.
func TestOrchestratorExecutionsRouteRunSteps(t *testing.T) {
	t.Parallel()
	ex := orchestratorExecutions{runs: &orchapp.Runs{Svc: &orchapp.Service{Tx: db.Transactor{DB: dbtest.Open(t)}}}}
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

// KIN-576: the workflow's wait codes become the chat's closed set; a CLI at its limit or logged out cannot answer: no_agent.
func TestOrchestratorWaitCodes(t *testing.T) {
	t.Parallel()
	for in, want := range map[workflowdomain.ChatWait]orchdomain.WaitReason{
		workflowdomain.ChatWaitNone: "", workflowdomain.ChatWaitNoRunner: orchdomain.WaitNoRunner, workflowdomain.ChatWaitBusy: orchdomain.WaitRunnersBusy,
		workflowdomain.ChatWaitNoAgent: orchdomain.WaitNoAgent, workflowdomain.ChatWaitCLILimit: orchdomain.WaitNoAgent, "new": "",
	} {
		if got := orchestratorWait(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

var errForbidden = errors.New("forbidden")

// KIN-539: a reorder moves what it can and lists the tasks it skipped; interrupting a paused or finished task fails with
// its own reason.
func TestExecutorReorderSkipsAndInterruptReason(t *testing.T) {
	t.Parallel()
	f := &fakeFlow{tasks: map[string]workflowdomain.Task{},
		raiseErr: map[string]error{"b": fmt.Errorf("done: %w", workflowdomain.ErrInvalidTransition)}}
	e := orchestratorExecutor{f}
	res, err := e.Execute(t.Context(), "act1", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionReorder, TaskIDs: []string{"a", "b", "c"}})
	if err != nil || res.Text != "skipped (not queued): b" || fmt.Sprint(f.calls) != "[u1:raise c u1:raise b u1:raise a]" {
		t.Fatalf("%+v %v %v", res, err, f.calls)
	}
	f.raiseErr["c"] = errors.New("storage down")
	if _, err := e.Execute(t.Context(), "act1", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionReorder, TaskIDs: []string{"a", "c"}}); err == nil {
		t.Fatal("a real failure must not be skipped")
	}
	f.interruptErr = workflowapp.ErrNotInterruptible
	_, err = e.Execute(t.Context(), "act2", "p1", asOwner, orchdomain.Action{Type: orchdomain.ActionInterruptTask, TaskID: "d"})
	var ee *orchdomain.ExecError
	if !errors.As(err, &ee) || ee.Reason != orchdomain.ReasonNotInterruptible {
		t.Fatalf("err %v", err)
	}
}

// KIN-539 restart: a run a runner still holds that this process does not know is cancelled there; the workflow never sees it.
func TestReconcilerCancelsUnknownOrchestratorRuns(t *testing.T) {
	t.Parallel()
	var got protocol.ReconcileResponse
	var cancelled []string
	r := orchestratorReconciler{inner: reconcilerFunc(func(resp protocol.ReconcileResponse) { got = resp }), runs: &orchapp.Runs{},
		cancel: func(_ context.Context, runner, step string, fence int64, reason string) error {
			cancelled = append(cancelled, fmt.Sprint(runner, step, fence, reason))
			return nil
		}}
	err := r.Reconciled(t.Context(), "r1", protocol.ReconcileResponse{Attempts: []protocol.AttemptStatus{
		{Step: "orch-old", Fence: 9, Running: true}, {Step: "orch-done", Fence: 3, Result: "execution.completed"}, {Step: "s1", Running: true}}})
	if err != nil || fmt.Sprint(cancelled) != "[r1orch-old9unknown]" || len(got.Attempts) != 1 || got.Attempts[0].Step != "s1" {
		t.Fatalf("%v %v %+v", err, cancelled, got)
	}
}
