package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The orchestrator's runs (KIN-539): a chat message becomes a read-only CLI run on a runner (the chat role, so the runner
// refuses writes whatever the prompt says), whose one JSON answer is applied by orchapp.Runs: the reply into the chat,
// every action through Submit and then the executor below, under the rights of the person who wrote.

// orchestratorTick is how often waiting runs are placed and silent ones ended.
const orchestratorTick = 5 * time.Second

// wireOrchestratorRuns connects the orchestrator to the workflow, the runner channel and the HTTP handler; call after
// wireExecution and attachScopeCheck. The returned start runs the loop until ctx ends and its stop waits for it: call
// it once the workflow is fully wired, as a run is placed through its routing and runners (KIN-635).
func wireOrchestratorRuns(d *sql.DB, users identityapp.UserRepository, svc *orchapp.Service, h *orchhttp.Handler,
	wf *workflowapp.Service, ch *runnersapp.Channel, logger *slog.Logger) (start func(context.Context) (stop func())) {
	runs := &orchapp.Runs{Svc: svc, Placer: orchestratorPlacer{wf}, Brief: orchestratorBrief{d, wf}, Tools: orchestratorTools{wf},
		Actors: orchestratorActors{shareAccounts{users}}, Logger: logger}
	svc.Executor = orchestratorExecutor{wf}
	wireOrchestratorReports(svc, wf)
	svc.Plans = orchestratorPlans{wf}
	svc.Board = orchestratorBoard{wf} // what /tasks and /waiting list
	h.Runs = runs
	if base, ok := ch.Executions.(runnerExecutions); ok {
		ch.Executions = orchestratorExecutions{runnerExecutions: base, runs: runs}
	} else {
		panic("wireOrchestratorRuns: the channel's executions are not runnerExecutions")
	}
	if sc := ch.Scope; sc != nil {
		ch.Scope = orchestratorScope{ScopeChecker: sc, runs: runs}
	}
	if rc := ch.Reconciler; rc != nil {
		ch.Reconciler = orchestratorReconciler{inner: rc, runs: runs, cancel: wf.CancelOneOff}
	}
	return func(ctx context.Context) func() {
		ctx, cancel := context.WithCancel(ctx)
		svc.Shutdown = ctx // cancel() also cuts off what Wait below waits for
		done := make(chan struct{})
		retention := &orchapp.Retention{Repo: orchdb.NewLogging(d, logger), Audit: svc.Audit, Tx: svc.Tx, Now: time.Now, Logger: logger, Pause: orchestratorRetentionPause} // KIN-553
		retentionDone := make(chan struct{})
		go func() { defer close(retentionDone); retention.Run(ctx) }()
		go func() {
			defer close(done)
			// Messages no reply answered before a restart are answered now.
			if err := runs.Recover(ctx); err != nil && ctx.Err() == nil {
				logger.Warn("orchestrator recovery", "err", err)
			}
			t := time.NewTicker(orchestratorTick)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					runs.Tick(ctx)
				}
			}
		}()
		return func() { cancel(); <-done; <-retentionDone; runs.Wait() }
	}
}

// orchestratorRetentionPause lets other writers in between history pruning batches.
const orchestratorRetentionPause = 10 * time.Millisecond

// orchestratorPlacer sends a run to a runner through the workflow's routing (the task chat's chain and limits).
type orchestratorPlacer struct{ wf *workflowapp.Service }

func (p orchestratorPlacer) Place(ctx context.Context, r orchapp.PlaceRequest) (orchapp.Placement, bool, error) {
	if r.ProjectID == "" {
		return p.placeMain(ctx, r)
	}
	pl, ok, err := p.wf.PlaceOneOff(ctx, workflowapp.OneOffRun{ProjectID: r.ProjectID, StepID: r.StepID, Fence: r.Fence,
		Prompt: r.Prompt, Resume: r.Session.ID, ResumeRunner: r.Session.RunnerID, ResumeAgent: r.Session.Agent,
		Attachments: runFiles(r.Attachments)})
	if err != nil || !ok {
		return orchapp.Placement{Wait: orchestratorWait(pl.Waiting)}, false, err
	}
	return orchapp.Placement{RunnerID: pl.RunnerID, Agent: pl.Agent, Timeout: time.Duration(pl.Timeout) * time.Second}, true, nil
}

// placeMain sends a main chat's run to the runner that may serve the most of its projects (KIN-653).
func (p orchestratorPlacer) placeMain(ctx context.Context, r orchapp.PlaceRequest) (orchapp.Placement, bool, error) {
	pl, ok, err := p.wf.PlaceScoped(ctx, workflowapp.ScopedRun{OwnerID: r.OwnerID, Projects: r.Projects, StepID: r.StepID,
		Fence: r.Fence, PrevRunner: r.Session.RunnerID, PrevAgent: r.Session.Agent, Attachments: runFiles(r.Attachments),
		Compose: func(t workflowapp.ScopedTarget) (string, string, bool) {
			return r.Compose(orchapp.Target{RunnerID: t.RunnerID, Agent: t.Agent, Projects: t.Projects})
		}})
	if err != nil || !ok {
		return orchapp.Placement{Wait: orchestratorWait(pl.Waiting)}, false, err
	}
	out := orchapp.Placement{RunnerID: pl.RunnerID, Agent: pl.Agent, Timeout: time.Duration(pl.Timeout) * time.Second}
	for _, id := range r.Projects { // in the chat's order
		if why, left := pl.Uncovered[id]; left {
			out.Uncovered = append(out.Uncovered, orchdomain.Uncovered{ProjectID: id, Reason: orchdomain.UncoveredReason(why)})
		}
	}
	return out, true, nil
}

// orchestratorWait maps the workflow's wait code onto the chat's (KIN-576). A CLI at its usage limit or logged out is a
// CLI that cannot answer now: no_agent.
func orchestratorWait(w workflowdomain.ChatWait) orchdomain.WaitReason {
	switch w {
	case workflowdomain.ChatWaitNoRunner:
		return orchdomain.WaitNoRunner
	case workflowdomain.ChatWaitBusy:
		return orchdomain.WaitRunnersBusy
	case workflowdomain.ChatWaitNoAgent, workflowdomain.ChatWaitCLILimit:
		return orchdomain.WaitNoAgent
	}
	return ""
}

func (p orchestratorPlacer) Cancel(ctx context.Context, runnerID, stepID string, fence int64, reason string) error {
	return p.wf.CancelOneOff(ctx, runnerID, stepID, fence, reason)
}

// orchestratorActors rebuilds a principal from the account after a restart (a disabled account is none).
type orchestratorActors struct{ a shareAccounts }

func (o orchestratorActors) Principal(ctx context.Context, userID string) (auth.Principal, error) {
	p, err := o.a.SharePrincipal(ctx, userID)
	if errors.Is(err, workflowdomain.ErrNotFound) {
		return auth.Principal{}, orchdomain.ErrNotFound
	}
	return p, err
}

// How often the actions left accepted are looked for: a pass that finds none is one indexed read. A pass that could not
// decide all of them is repeated sooner.
const (
	orchestratorRecoveryEvery = 10 * time.Minute
	orchestratorRecoveryRetry = time.Minute
)

// startOrchestratorRecovery brings the actions a restart or a failed database left accepted to a final state (KIN-592): at the
// start, then every so often, never while maintenance mode refuses changes. Call when the workflow is fully wired; stop waits
// for a pass in progress.
func startOrchestratorRecovery(ctx context.Context, svc *orchapp.Service, users identityapp.UserRepository, pause workflowapp.Pause,
	every, retry time.Duration, logger *slog.Logger) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	pass := func() (complete bool) {
		if pause != nil {
			if paused, err := pause.SchedulingPaused(ctx); err != nil || paused {
				return false
			}
		}
		err := svc.RecoverActions(ctx, orchestratorActors{shareAccounts{users}})
		if err != nil && ctx.Err() == nil {
			logger.Warn("orchestrator actions not recovered, trying again", "err", err)
		}
		return err == nil
	}
	go func() {
		defer close(done)
		for {
			wait := every
			if !pass() {
				wait = retry
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}

// orchestratorBrief lists the project's latest tasks (the model names tasks by id) with their YouTrack issue key, and a running
// task's current plan steps, which a revision replaces.
type orchestratorBrief struct {
	d  *sql.DB
	wf *workflowapp.Service
}

func (b orchestratorBrief) Tasks(ctx context.Context, projectID string) ([]orchdomain.TaskLine, error) {
	rows, err := db.Conn(ctx, b.d).QueryContext(ctx,
		`SELECT id, title, state, COALESCE(youtrack_issue, ''),
		 COALESCE((SELECT s.key || '-' || i.number FROM tracker_issues i JOIN tracker_settings s ON s.project_id = i.project_id
		  WHERE i.id = tasks.local_issue_id), '') FROM tasks
		 WHERE project_id = ? ORDER BY created_at DESC LIMIT ?`, projectID, orchdomain.MaxTaskLines)
	if err != nil {
		return nil, fmt.Errorf("listing the project's tasks: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []orchdomain.TaskLine
	for rows.Next() {
		var t orchdomain.TaskLine
		if err := rows.Scan(&t.ID, &t.Title, &t.State, &t.Key, &t.LocalKey); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].State == string(workflowdomain.TaskRunning) {
			if out[i].Steps, err = b.wf.PlanStepsJSON(ctx, out[i].ID, orchdomain.MaxStepsText); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// orchestratorTools reads a run's tool calls from the runner's recorded events (KIN-497, KIN-540).
type orchestratorTools struct{ wf *workflowapp.Service }

func (t orchestratorTools) Tools(ctx context.Context, stepID string, fence, cursor int64, running bool) (orchapp.ToolsPage, error) {
	calls, next, capped, err := t.wf.OneOffToolCalls(ctx, stepID, fence, cursor, running)
	if err != nil {
		return orchapp.ToolsPage{}, err
	}
	page := orchapp.ToolsPage{Next: next, Capped: capped}
	if v := workflowhttp.ToolCallsOf(calls); v != nil { // a typed nil would be sent as null
		page.Calls = v
	}
	return page, nil
}

// orchestratorPlans reads the plan a proposed revision would replace (KIN-582).
type orchestratorPlans struct{ wf *workflowapp.Service }

func (p orchestratorPlans) CurrentSteps(ctx context.Context, taskID string) (int, []orchdomain.Step, error) {
	rev, steps, err := p.wf.CurrentSteps(ctx, taskID)
	if errors.Is(err, workflowdomain.ErrNotFound) {
		return 0, nil, orchdomain.ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	out := make([]orchdomain.Step, 0, len(steps))
	for _, s := range steps {
		out = append(out, orchdomain.Step{Key: s.Key, Title: s.Title, Repository: s.Repository, Role: s.Role, Scope: s.Scope,
			DependsOn: s.DependsOn, Reads: s.Reads, Capabilities: s.Capabilities})
	}
	return rev, out, nil
}

// ---- executor ----

// orchestratorWorkflow is the workflow's commands an action maps to; every one takes the acting principal and checks
// their rights itself.
type orchestratorWorkflow interface {
	CreateTaskAs(ctx context.Context, p auth.Principal, in workflowapp.ManualTask) (workflowdomain.Task, error)
	StartPlanning(ctx context.Context, p auth.Principal, taskID string) (workflowdomain.Task, error)
	CancelTaskAs(ctx context.Context, p auth.Principal, taskID, reason string) (workflowdomain.Task, error)
	InterruptTask(ctx context.Context, p auth.Principal, taskID, message, requestKey string) (workflowapp.Interrupted, error)
	PostAgentNoteKeyed(ctx context.Context, p auth.Principal, taskID, text, requestKey string) (workflowdomain.AgentNote, bool, error)
	ReviseStepsAs(ctx context.Context, p auth.Principal, taskID string, steps json.RawMessage, messageID string, base int) (workflowdomain.PlanRevision, error)
	PauseTaskAs(ctx context.Context, p auth.Principal, taskID string) (workflowdomain.Task, error)
	ResumeTaskAs(ctx context.Context, p auth.Principal, taskID string) (workflowdomain.Task, error)
	RaiseTaskAs(ctx context.Context, p auth.Principal, taskID string) (workflowdomain.Task, error)
	TaskWithPause(ctx context.Context, taskID string) (workflowdomain.Task, error)
	CreateReport(ctx context.Context, p auth.Principal, n workflowapp.NewReport) (workflowdomain.Report, bool, error)
}

// orchestratorExecutor runs an accepted action through the workflow's own commands as the person who asked or confirmed,
// never with more than their rights (each command checks them). It is idempotent on the action id: a retry after a crash
// gets the task the first try created, the note it stored, the revision already in place or the state it reached; a state
// the action already reached is success. Interrupting a task that is paused or finished fails with not_interruptible.
type orchestratorExecutor struct{ wf orchestratorWorkflow }

func (e orchestratorExecutor) Execute(ctx context.Context, actionID, projectID string, actor auth.Principal, a orchdomain.Action) (orchdomain.Outcome, error) {
	out, err := e.execute(ctx, actionID, projectID, actor, a)
	if refusedByWorkflow(err) {
		err = fmt.Errorf("%w: %w", orchdomain.ErrRefused, err)
	}
	return out, err
}

// refusedByWorkflow tells the workflow's decisions from its failures. An error it does not know counts as a failure.
func refusedByWorkflow(err error) bool {
	var invalid *workflowdomain.ValidationError
	var limit *workflowdomain.LimitError
	return errors.Is(err, workflowapp.ErrForbidden) || errors.Is(err, workflowdomain.ErrNotFound) ||
		errors.Is(err, workflowdomain.ErrInvalidTransition) || errors.Is(err, workflowapp.ErrBoardFull) ||
		errors.Is(err, workflowapp.ErrStartHeld) || errors.As(err, &invalid) || errors.As(err, &limit)
}

func (e orchestratorExecutor) execute(ctx context.Context, actionID, projectID string, actor auth.Principal, a orchdomain.Action) (orchdomain.Outcome, error) {
	// reached ends a change of state: a refusal is success only when the task is in the wanted state already.
	reached := func(err error, wanted func(workflowdomain.Task) bool) (orchdomain.Outcome, error) {
		if !errors.Is(err, workflowdomain.ErrInvalidTransition) {
			return orchdomain.Outcome{}, err
		}
		t, rerr := e.wf.TaskWithPause(ctx, a.TaskID)
		if rerr != nil {
			return orchdomain.Outcome{}, rerr
		}
		if wanted(t) {
			return orchdomain.Outcome{}, nil
		}
		state := string(t.State)
		if t.Paused {
			state = "PAUSED"
		}
		return orchdomain.Outcome{Text: state}, &orchdomain.ExecError{Reason: orchdomain.ReasonWrongState, Err: err}
	}
	switch a.Type {
	case orchdomain.ActionCreateTask:
		t, err := e.wf.CreateTaskAs(ctx, actor, workflowapp.ManualTask{ProjectID: projectID, Title: a.Title, Description: a.Text,
			RequestKey: actionID})
		if err != nil {
			return orchdomain.Outcome{}, err
		}
		if t.State != workflowdomain.TaskCreated { // a replay: the first try already started it
			return orchdomain.Outcome{TaskID: t.ID}, nil
		}
		_, err = e.wf.StartPlanning(ctx, actor, t.ID)
		if errors.Is(err, workflowdomain.ErrInvalidTransition) {
			err = nil // planned already, by an earlier try or by hand
		}
		return orchdomain.Outcome{TaskID: t.ID}, err // created, whether or not it could be planned
	case orchdomain.ActionCreateReport:
		return orchdomain.Outcome{}, e.startReport(ctx, actionID, projectID, actor, a)
	case orchdomain.ActionCancelTask:
		_, err := e.wf.CancelTaskAs(ctx, actor, a.TaskID, "cancelled by the orchestrator at the owner's request")
		return reached(err, func(t workflowdomain.Task) bool { return t.State == workflowdomain.TaskCancelled })
	case orchdomain.ActionInterruptTask:
		_, err := e.wf.InterruptTask(ctx, actor, a.TaskID, "The owner asks you to stop and wait for their next message.", actionID)
		if errors.Is(err, workflowapp.ErrNotInterruptible) {
			return orchdomain.Outcome{}, &orchdomain.ExecError{Reason: orchdomain.ReasonNotInterruptible, Err: err}
		}
		return orchdomain.Outcome{}, err
	case orchdomain.ActionNoteTask:
		_, _, err := e.wf.PostAgentNoteKeyed(ctx, actor, a.TaskID, a.Text, actionID)
		return orchdomain.Outcome{}, err // a replay is answered by its key: a task that takes no notes did not get this one
	case orchdomain.ActionRevisePlan:
		_, err := e.wf.ReviseStepsAs(ctx, actor, a.TaskID, a.Steps, actionID, a.BaseRevision)
		return orchdomain.Outcome{}, err
	case orchdomain.ActionPauseTask:
		_, err := e.wf.PauseTaskAs(ctx, actor, a.TaskID)
		return reached(err, func(t workflowdomain.Task) bool { return t.Paused })
	case orchdomain.ActionResumeTask:
		_, err := e.wf.ResumeTaskAs(ctx, actor, a.TaskID)
		return reached(err, func(t workflowdomain.Task) bool {
			switch t.State {
			case workflowdomain.TaskAnalyzing, workflowdomain.TaskReady, workflowdomain.TaskAwaitingApproval,
				workflowdomain.TaskRunning, workflowdomain.TaskVerifying:
				return !t.Paused
			}
			return false
		})
	case orchdomain.ActionReorder:
		// The first id ends up first; a replay reaches the same order. A task that cannot be raised (finished, cancelled)
		// is skipped, not fatal: the others still move, and the skipped ids are the action's result.
		var skipped []string
		for i := len(a.TaskIDs) - 1; i >= 0; i-- {
			if _, err := e.wf.RaiseTaskAs(ctx, actor, a.TaskIDs[i]); err != nil {
				if errors.Is(err, workflowdomain.ErrInvalidTransition) {
					skipped = append(skipped, a.TaskIDs[i])
					continue
				}
				return orchdomain.Outcome{}, err
			}
		}
		if len(skipped) == 0 {
			return orchdomain.Outcome{}, nil
		}
		slices.Reverse(skipped)
		return orchdomain.Outcome{Text: "skipped (not queued): " + strings.Join(skipped, ", ")}, nil
	case orchdomain.ActionAnswer:
		return orchdomain.Outcome{}, nil // a remark: the chat already shows it
	}
	return orchdomain.Outcome{}, fmt.Errorf("orchestrator: no executor for %q", a.Type)
}

// ---- runner channel ----

// orchestratorExecutions answers the runner channel for the orchestrator's runs and leaves every other step to the
// workflow. The embedded value carries all the optional interfaces (push, merge...) for ordinary steps.
type orchestratorExecutions struct {
	runnerExecutions
	runs *orchapp.Runs
}

// orchStep reports an orchestrator run's step id.
func orchStep(step string) bool {
	_, ok := orchdomain.RunIDOf(step)
	return ok
}

func runError(err error) error {
	if errors.Is(err, orchdomain.ErrStaleRun) {
		return errors.Join(runnersdomain.ErrStaleAttempt, err)
	}
	return err
}

func (o orchestratorExecutions) CheckAttempt(ctx context.Context, runnerID, step string, fence int64) error {
	if orchStep(step) {
		return runError(o.runs.Check(step, runnerID, fence))
	}
	return o.runnerExecutions.CheckAttempt(ctx, runnerID, step, fence)
}

func (o orchestratorExecutions) StartAttempt(ctx context.Context, runnerID, step string, fence int64, at time.Time, agent string) error {
	if orchStep(step) { // running since its assignment
		return runError(o.runs.Check(step, runnerID, fence))
	}
	return o.runnerExecutions.StartAttempt(ctx, runnerID, step, fence, at, agent)
}

func (o orchestratorExecutions) RenewAttempt(ctx context.Context, runnerID, step string, fence int64) error {
	if orchStep(step) {
		return runError(o.runs.Check(step, runnerID, fence))
	}
	return o.runnerExecutions.RenewAttempt(ctx, runnerID, step, fence)
}

func (o orchestratorExecutions) CompleteAttempt(ctx context.Context, runnerID, step string, fence int64, at time.Time) error {
	if orchStep(step) { // the channel ends a run with its report (CompleteAttemptWithReport); none came
		return runError(o.runs.Complete(ctx, step, runnerID, fence, "", ""))
	}
	return o.runnerExecutions.CompleteAttempt(ctx, runnerID, step, fence, at)
}

func (o orchestratorExecutions) CompleteAttemptWithReport(ctx context.Context, runnerID, step string, fence int64, at time.Time,
	rep *protocol.AgentReport) (bool, error) {
	if !orchStep(step) {
		return o.runnerExecutions.CompleteAttemptWithReport(ctx, runnerID, step, fence, at, rep)
	}
	var out, session string
	if rep != nil {
		out, session = rep.Result, rep.Session
	}
	return true, runError(o.runs.Complete(ctx, step, runnerID, fence, out, session))
}

func (o orchestratorExecutions) FailAttempt(ctx context.Context, runnerID, step string, fence int64, reason string, at time.Time) error {
	if orchStep(step) {
		return runError(o.runs.Fail(ctx, step, runnerID, fence, reason))
	}
	return o.runnerExecutions.FailAttempt(ctx, runnerID, step, fence, reason, at)
}

func (o orchestratorExecutions) FailAttemptWithCode(ctx context.Context, runnerID, step string, fence int64, code, reason string, at time.Time) error {
	if orchStep(step) {
		return runError(o.runs.Fail(ctx, step, runnerID, fence, reason))
	}
	return o.runnerExecutions.FailAttemptWithCode(ctx, runnerID, step, fence, code, reason, at)
}

// An orchestrator run names no step capabilities, so its runner installs no SDK: a report is dropped and such a failure
// is an ordinary one.
func (o orchestratorExecutions) RecordSDKs(ctx context.Context, runnerID, step string, fence int64, sdks []protocol.SDKInstalled) error {
	if orchStep(step) {
		return nil
	}
	return o.runnerExecutions.RecordSDKs(ctx, runnerID, step, fence, sdks)
}

func (o orchestratorExecutions) HoldAttemptForSDKInstall(ctx context.Context, runnerID, step string, fence int64, f protocol.SDKFailure,
	at time.Time) error {
	if orchStep(step) {
		return runError(o.runs.Fail(ctx, step, runnerID, fence, protocol.SDKInstallFailure(f).Reason))
	}
	return o.runnerExecutions.HoldAttemptForSDKInstall(ctx, runnerID, step, fence, f, at)
}

func (o orchestratorExecutions) HoldAttemptForNetwork(ctx context.Context, runnerID, step string, fence int64, reason string, at time.Time) error {
	if orchStep(step) {
		return runError(o.runs.Fail(ctx, step, runnerID, fence, reason))
	}
	return o.runnerExecutions.HoldAttemptForNetwork(ctx, runnerID, step, fence, reason, at)
}

func (o orchestratorExecutions) HoldAttemptForCLILimit(ctx context.Context, runnerID, step string, fence int64, cause, reason string,
	resetsAt, at time.Time) error {
	if orchStep(step) {
		return runError(o.runs.Fail(ctx, step, runnerID, fence, reason))
	}
	return o.runnerExecutions.HoldAttemptForCLILimit(ctx, runnerID, step, fence, cause, reason, resetsAt, at)
}

func (o orchestratorExecutions) RecordAgentReport(ctx context.Context, runnerID, step string, fence int64, rep protocol.AgentReport) error {
	if orchStep(step) { // the answer comes with the run's end
		return runError(o.runs.Check(step, runnerID, fence))
	}
	return o.runnerExecutions.RecordAgentReport(ctx, runnerID, step, fence, rep)
}

func (o orchestratorExecutions) RecordTests(ctx context.Context, runnerID, step string, fence int64, t protocol.TestResult) error {
	if orchStep(step) {
		return runError(o.runs.Check(step, runnerID, fence))
	}
	return o.runnerExecutions.RecordTests(ctx, runnerID, step, fence, t)
}

// A read-only run never pushes or merges: such a report is refused.
func (o orchestratorExecutions) RecordPush(ctx context.Context, runnerID, step string, fence int64, p protocol.WorkspacePushed) error {
	if orchStep(step) {
		return errors.Join(runnersdomain.ErrEventRejected, errors.New("an orchestrator run does not push"))
	}
	return o.runnerExecutions.RecordPush(ctx, runnerID, step, fence, p)
}

func (o orchestratorExecutions) RecordConflicts(ctx context.Context, runnerID, step string, fence int64, m protocol.MergeReport) error {
	if orchStep(step) {
		return errors.Join(runnersdomain.ErrEventRejected, errors.New("an orchestrator run does not merge"))
	}
	return o.runnerExecutions.RecordConflicts(ctx, runnerID, step, fence, m)
}

// orchestratorScope stops a run whose CLI changed files: it may only read.
type orchestratorScope struct {
	runnersapp.ScopeChecker
	runs *orchapp.Runs
}

func (s orchestratorScope) CheckChanges(ctx context.Context, runnerID, step string, fence int64, ch protocol.WorkspaceChanges) error {
	if !orchStep(step) {
		return s.ScopeChecker.CheckChanges(ctx, runnerID, step, fence, ch)
	}
	if len(ch.Files) == 0 && ch.FilesTotal == 0 && !ch.Truncated {
		return runError(s.runs.Check(step, runnerID, fence))
	}
	return runError(s.runs.ChangedFiles(ctx, step, runnerID, fence))
}

func (s orchestratorScope) ChangesMissing(ctx context.Context, runnerID, step string, fence int64) error {
	if orchStep(step) {
		return runError(s.runs.Check(step, runnerID, fence))
	}
	return s.ScopeChecker.ChangesMissing(ctx, runnerID, step, fence)
}

// orchestratorReconciler keeps the orchestrator's runs out of the workflow's reconciliation, which would stop a process it
// does not know, and does the same for the runs itself: a run a runner reports as running that this process does not hold
// as its current one (a restart lost it, or it was superseded) is cancelled on the runner, so no CLI keeps running unseen.
type orchestratorReconciler struct {
	inner  runnersapp.Reconciler
	runs   *orchapp.Runs
	cancel func(ctx context.Context, runnerID, stepID string, fence int64, reason string) error
}

func (r orchestratorReconciler) Reconciled(ctx context.Context, runnerID string, resp protocol.ReconcileResponse) error {
	kept := resp
	kept.Attempts = nil
	var errs []error
	for _, a := range resp.Attempts {
		if !orchStep(a.Step) {
			kept.Attempts = append(kept.Attempts, a)
			continue
		}
		if a.Running && r.runs != nil && r.runs.Check(a.Step, runnerID, a.Fence) != nil && r.cancel != nil {
			if err := r.cancel(ctx, runnerID, a.Step, a.Fence, "unknown"); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(append(errs, r.inner.Reconciled(ctx, runnerID, kept))...)
}
