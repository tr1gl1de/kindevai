package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newRunnerChannel wires the runner command/event channel (KIN-22): commands go into per-runner transactional
// command logs; events are checked against the workflow's fencing tokens.
func newRunnerChannel(inst *bootstrap.Installation, wf *workflowapp.Service, ret runners.RetentionPolicy, logger *slog.Logger) *runnersapp.Channel {
	ch := &runnersapp.Channel{
		Repo:            runnersdb.New(inst.DB),
		Agents:          runnersdb.New(inst.DB), // KIN-231: only command kinds the runner advertised
		Executions:      runnerExecutions{wf},
		Tx:              db.Transactor{DB: inst.DB},
		Now:             time.Now,
		NewID:           rand.Text,
		Logger:          logger,
		MaxStoredOutput: ret.MaxOutputBytes,
	}
	wf.ReportCheckout = reportCheckout(ch) // KIN-707
	return ch
}

// reportOutputStorage shows the stored runner output against its limit in the Storage Overview and raises the
// Alert Center's "runner output storage full" alert through the outbox (KIN-59).
func reportOutputStorage(inst *bootstrap.Installation, msg *messagingModule, tel *runnersapp.Telemetry, ch *runnersapp.Channel,
	ret runners.RetentionPolicy) {
	tel.Output, tel.OutputPolicy = runnersdb.New(inst.DB), ret
	ch.Outbox = msg.Outbox
}

// retentionFlags are the retention settings of recorded runner events (KIN-52): flags defaulting to KINDEV_*
// environment variables, then to domain.DefaultRetention.
type retentionFlags struct{ output, events, limitMB *string }

func addRetentionFlags(fset *flag.FlagSet, getenv func(string) string) retentionFlags {
	def := runners.DefaultRetention()
	or := func(name string, v int64) string {
		if s := getenv(name); s != "" {
			return s
		}
		return strconv.FormatInt(v, 10)
	}
	return retentionFlags{
		output: fset.String("runner-output-retention-days", or("KINDEV_RUNNER_OUTPUT_RETENTION_DAYS", int64(def.Output/runners.Day)),
			"days runner output is kept after its execution finished"),
		events: fset.String("runner-event-retention-days", or("KINDEV_RUNNER_EVENT_RETENTION_DAYS", int64(def.Events/runners.Day)),
			"days other runner events are kept after their execution finished (at least the output retention)"),
		limitMB: fset.String("runner-output-limit-mb", or("KINDEV_RUNNER_OUTPUT_LIMIT_MB", def.MaxOutputBytes>>20),
			"MiB of runner output stored in total; beyond it the oldest finished output is evicted, then new output is dropped"),
	}
}

func (f retentionFlags) policy() (runners.RetentionPolicy, error) {
	num := func(flag, s string, max int64) (int64, error) {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 || n > max {
			return 0, fmt.Errorf("--%s: %q is not a whole number from 1 to %d", flag, s, max)
		}
		return n, nil
	}
	const maxDays, maxMB = 3650, 1 << 20 // ten years, 1 TiB
	out, err := num("runner-output-retention-days", *f.output, maxDays)
	if err != nil {
		return runners.RetentionPolicy{}, err
	}
	ev, err := num("runner-event-retention-days", *f.events, maxDays)
	if err != nil {
		return runners.RetentionPolicy{}, err
	}
	mb, err := num("runner-output-limit-mb", *f.limitMB, maxMB)
	if err != nil {
		return runners.RetentionPolicy{}, err
	}
	p := runners.RetentionPolicy{Output: time.Duration(out) * runners.Day, Events: time.Duration(ev) * runners.Day,
		MaxOutputBytes: mb << 20}
	return p, p.Validate()
}

// retentionPause lets other writers in between retention batches.
const retentionPause = 10 * time.Millisecond

// startRetention purges recorded runner events by the policy at start and hourly until ctx ends; the returned
// stop waits for the loop.
func startRetention(ctx context.Context, inst *bootstrap.Installation, wf *workflowapp.Service, p runners.RetentionPolicy,
	logger *slog.Logger) (stop func()) {
	r := &runnersapp.Retention{Repo: runnersdb.New(inst.DB), Steps: wf, Policy: p, Now: time.Now, Logger: logger,
		Pause: retentionPause}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Run(ctx)
	}()
	return func() { cancel(); <-done }
}

// attachRunnerChannel runs the channel on every authorized runner session.
func attachRunnerChannel(h *runnersgw.Handler, ch *runnersapp.Channel) {
	if h.Messages == nil {
		h.Messages = map[string]runnersgw.MessageFunc{}
	}
	for _, typ := range ch.Types() {
		h.Messages[typ] = func(ctx context.Context, s runnersapp.Session, env protocol.Envelope) error {
			return ch.Handle(ctx, s, env)
		}
	}
	h.Sessions = append(h.Sessions, ch.Serve)
}

// runnerExecutions gives the runners context the workflow's attempt reports, translating its errors: a superseded
// token, an expired lease or an unknown step make the attempt stale (the runner is told to stop it); a report
// that does not fit the step's state is rejected.
type runnerExecutions struct{ wf *workflowapp.Service }

// planning reports a planner attempt (KIN-34): the runner runs it like a step, the workflow's planning runs own it.
func planning(step string) bool {
	_, ok := workflow.PlanningRunID(step)
	return ok
}

// chat reports a task chat turn (KIN-419): the runner runs it read-only, the workflow's chat turns own it.
func chat(step string) bool {
	_, ok := workflow.ChatTurnID(step)
	return ok
}

// report reports a project's report (KIN-701): the runner runs it as a chat turn, the workflow's reports own it.
func report(step string) bool {
	_, ok := workflow.ReportID(step)
	return ok
}

func (r runnerExecutions) CheckAttempt(ctx context.Context, runnerID, step string, fence int64) error {
	if chat(step) {
		return attemptError(r.wf.CheckChatAttempt(ctx, step, runnerID, fence))
	}
	if report(step) {
		return attemptError(r.wf.CheckReportAttempt(ctx, step, runnerID, fence))
	}
	if planning(step) {
		return attemptError(r.wf.CheckPlanningAttempt(ctx, step, runnerID, fence))
	}
	return attemptError(r.wf.CheckFence(ctx, step, runnerID, fence))
}

func (r runnerExecutions) StartAttempt(ctx context.Context, runnerID, step string, fence int64, at time.Time, agent string) error {
	if chat(step) { // the turn is RUNNING since its assignment
		return attemptError(r.wf.CheckChatAttempt(ctx, step, runnerID, fence))
	}
	if report(step) {
		return attemptError(r.wf.StartReportAttempt(ctx, step, runnerID, fence))
	}
	if planning(step) {
		return attemptError(r.wf.StartPlanningAttempt(ctx, step, runnerID, fence))
	}
	return attemptError(r.wf.StartStepAt(ctx, step, runnerID, fence, at, agent))
}

// RenewAttempt extends the claim of a step whose workspace the runner is preparing (KIN-71, workspace.preparing):
// a lease already run out is stale (the attempt is cancelled), as for a late start.
func (r runnerExecutions) RenewAttempt(ctx context.Context, runnerID, step string, fence int64) error {
	if chat(step) { // a turn has no lease: its answer cap bounds it
		return attemptError(r.wf.CheckChatAttempt(ctx, step, runnerID, fence))
	}
	if report(step) {
		return attemptError(r.wf.CheckReportAttempt(ctx, step, runnerID, fence))
	}
	if planning(step) {
		return attemptError(r.wf.RenewPlanningAttempt(ctx, step, runnerID, fence))
	}
	_, err := r.wf.RenewLease(ctx, step, runnerID, fence)
	return attemptError(err)
}

func (r runnerExecutions) CompleteAttempt(ctx context.Context, runnerID, step string, fence int64, at time.Time) error {
	if chat(step) { // the channel ends chat attempts with their report (CompleteAttemptWithReport); none came
		return attemptError(r.wf.CompleteChatAttempt(ctx, step, runnerID, fence, workflow.AgentReport{}))
	}
	if report(step) {
		return attemptError(r.wf.CompleteReportAttempt(ctx, step, runnerID, fence, workflow.AgentReport{}))
	}
	if planning(step) {
		return attemptError(r.wf.CompletePlanningAttempt(ctx, step, runnerID, fence))
	}
	return attemptError(r.wf.CompleteStepAt(ctx, step, runnerID, fence, at))
}

func (r runnerExecutions) FailAttempt(ctx context.Context, runnerID, step string, fence int64, reason string, at time.Time) error {
	if chat(step) {
		return attemptError(r.wf.FailChatAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Reason: reason}))
	}
	if report(step) {
		return attemptError(r.wf.FailReportAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Reason: reason}))
	}
	if planning(step) {
		return attemptError(r.wf.FailPlanningAttempt(ctx, step, runnerID, fence, reason))
	}
	return attemptError(r.wf.FailStepAt(ctx, step, runnerID, fence, reason, at))
}

var (
	_ runnersapp.NetworkHolder     = runnerExecutions{}
	_ runnersapp.CodedFailer       = runnerExecutions{}
	_ runnersapp.ReportedCompleter = runnerExecutions{}
)

// CompleteAttemptWithReport ends a chat turn or a project's report with its CLI's report in the event's transaction
// (KIN-419, KIN-701): the answer is stored only while it is RUNNING under this fence. Other attempts take the ordinary path.
func (r runnerExecutions) CompleteAttemptWithReport(ctx context.Context, runnerID, step string, fence int64, _ time.Time,
	rep *protocol.AgentReport) (bool, error) {
	if !chat(step) && !report(step) {
		return false, nil
	}
	var ar workflow.AgentReport
	if rep != nil {
		ar = agentReport(*rep)
	}
	if report(step) {
		return true, attemptError(r.wf.CompleteReportAttempt(ctx, step, runnerID, fence, ar))
	}
	return true, attemptError(r.wf.CompleteChatAttempt(ctx, step, runnerID, fence, ar))
}

// FailAttemptWithCode ends a failed attempt: a chat turn FAILS with what the code says (timeout, budget), any other
// attempt as FailAttempt.
func (r runnerExecutions) FailAttemptWithCode(ctx context.Context, runnerID, step string, fence int64, code, reason string, at time.Time) error {
	if chat(step) {
		return attemptError(r.wf.FailChatAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: code, Reason: reason}))
	}
	if report(step) {
		return attemptError(r.wf.FailReportAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: code, Reason: reason}))
	}
	return r.FailAttempt(ctx, runnerID, step, fence, reason, at)
}

var _ runnersapp.AttemptRenewer = runnerExecutions{}

// HoldAttemptForNetwork parks the step WAITING(network): the runner refused to run it without a verified strict
// egress sandbox (KIN-31).
func (r runnerExecutions) HoldAttemptForNetwork(ctx context.Context, runnerID, step string, fence int64, reason string, at time.Time) error {
	if chat(step) {
		return attemptError(r.wf.FailChatAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: workflowapp.ChatFailureNetwork,
			Reason: reason}))
	}
	if report(step) {
		return attemptError(r.wf.FailReportAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: workflowapp.ChatFailureNetwork,
			Reason: reason}))
	}
	if planning(step) {
		return attemptError(r.wf.HoldPlanningForNetwork(ctx, step, runnerID, fence, reason))
	}
	return attemptError(r.wf.HoldStepForNetwork(ctx, step, runnerID, fence, reason, at))
}

var _ runnersapp.SDKReporter = runnerExecutions{}

// RecordSDKs audits the SDKs the runner installed for a step's attempt and tells the task's chat. Only a plan step
// carries capabilities, so a chat turn, a report or a planner run has nothing to report.
func (r runnerExecutions) RecordSDKs(ctx context.Context, runnerID, step string, fence int64, sdks []protocol.SDKInstalled) error {
	if chat(step) || report(step) || planning(step) {
		return nil
	}
	in := make([]workflowapp.SDKInstalled, 0, len(sdks))
	for _, s := range sdks {
		in = append(in, workflowapp.SDKInstalled{SDK: s.SDK, Version: s.Version, Source: s.Source, SHA256: s.SHA256, Reused: s.Reused})
	}
	return attemptError(r.wf.RecordSDKInstalls(ctx, step, runnerID, fence, in))
}

// HoldAttemptForSDKInstall holds the step for the Owner: its runner could not install an SDK it needs. A chat turn,
// a report or a planner run asks for no SDK; such a failure there is an ordinary one.
func (r runnerExecutions) HoldAttemptForSDKInstall(ctx context.Context, runnerID, step string, fence int64, f protocol.SDKFailure,
	at time.Time) error {
	if chat(step) || report(step) || planning(step) {
		return r.FailAttemptWithCode(ctx, runnerID, step, fence, protocol.FailureSDKInstall, protocol.SDKInstallFailure(f).Reason, at)
	}
	return attemptError(r.wf.HoldStepForSDKInstall(ctx, step, runnerID, fence,
		workflowapp.SDKInstallFailure{SDK: f.SDK, Version: f.Version, Code: f.Code}, at))
}

var (
	_ runnersapp.CLILimitHolder = runnerExecutions{}
	_ runnersapp.AgentReporter  = runnerExecutions{}
)

// HoldAttemptForCLILimit parks the step WAITING(cli_limit) and the task BLOCKED(cli_limit) until the CLI's limit
// resets (KIN-79).
func (r runnerExecutions) HoldAttemptForCLILimit(ctx context.Context, runnerID, step string, fence int64, cause, reason string,
	resetsAt, at time.Time) error {
	if chat(step) {
		return attemptError(r.wf.FailChatAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: workflowapp.ChatFailureCLILimit,
			Cause: cause, Reason: reason, ResetsAt: resetsAt}))
	}
	if report(step) {
		return attemptError(r.wf.FailReportAttempt(ctx, step, runnerID, fence, workflowapp.ChatFailure{Code: workflowapp.ChatFailureCLILimit,
			Cause: cause, Reason: reason, ResetsAt: resetsAt}))
	}
	if planning(step) {
		return attemptError(r.wf.HoldPlanningForCLILimit(ctx, step, runnerID, fence, cause, reason, resetsAt))
	}
	return attemptError(r.wf.HoldStepForCLILimit(ctx, step, runnerID, fence, cause, reason, resetsAt, at))
}

// RecordAgentReport stores the CLI's usage, session, model and version with the attempt (KIN-79).
// A planner attempt's report also carries its final answer: the plan (KIN-34).
func (r runnerExecutions) RecordAgentReport(ctx context.Context, runnerID, step string, fence int64, rep protocol.AgentReport) error {
	if chat(step) { // the answer comes with the turn's end (CompleteAttemptWithReport); a failed turn's usage is not kept
		return attemptError(r.wf.CheckChatAttempt(ctx, step, runnerID, fence))
	}
	if report(step) {
		return attemptError(r.wf.RecordReportUsage(ctx, step, runnerID, fence, agentReport(rep)))
	}
	if planning(step) {
		return attemptError(r.wf.RecordPlanningReport(ctx, step, runnerID, fence, agentReport(rep), rep.Result))
	}
	if err := r.wf.RecordAgentReport(ctx, step, runnerID, fence, agentReport(rep)); err != nil {
		return attemptError(err)
	}
	return r.trackerActions(ctx, runnerID, step, fence, rep.TrackerActions)
}

// trackerActions hands the tracker actions the agent asked for (KIN-477) to the integrations context with the step's
// task, project and repository as the Control Plane knows them (never as the runner says). Only an implementation
// step's agent may ask (not a chat turn, not a planner). A storage error fails the event, so the runner sends it again;
// the actions are idempotent by key.
func (r runnerExecutions) trackerActions(ctx context.Context, runnerID, step string, fence int64, raw json.RawMessage) error {
	if len(raw) == 0 || r.wf.TrackerActionsSeen == nil {
		return nil
	}
	info, err := r.wf.StepInfo(ctx, step)
	if err != nil {
		return attemptError(err)
	}
	return r.wf.TrackerActionsSeen(ctx, workflowapp.TrackerRun{TaskID: info.Task.ID, StepID: step, RunnerID: runnerID, Fence: fence,
		ProjectID: info.Task.ProjectID, Repository: info.Step.Repository, OwnIssue: info.Task.YouTrackIssue}, raw)
}

var _ runnersapp.TestReporter = runnerExecutions{}

// RecordTests stores the runner's test evidence with the attempt (KIN-35); a planner attempt has none (checked only).
func (r runnerExecutions) RecordTests(ctx context.Context, runnerID, step string, fence int64, t protocol.TestResult) error {
	if chat(step) {
		return attemptError(r.wf.CheckChatAttempt(ctx, step, runnerID, fence))
	}
	if report(step) {
		return attemptError(r.wf.CheckReportAttempt(ctx, step, runnerID, fence))
	}
	if planning(step) {
		return attemptError(r.wf.CheckPlanningAttempt(ctx, step, runnerID, fence))
	}
	return attemptError(r.wf.RecordTests(ctx, step, runnerID, fence, workflow.TestRun{Command: t.Command, ExitCode: t.ExitCode,
		TimedOut: t.TimedOut, DurationMS: t.DurationMS, Output: t.Output}))
}

func agentReport(r protocol.AgentReport) workflow.AgentReport {
	out := workflow.AgentReport{Session: r.Session, Model: r.Model, Version: r.Version, Result: r.Result,
		RulesMore: r.RulesMore, ResumeMissed: r.ResumeMissed, Decision: r.Decision} // KIN-480: checked by the workflow domain
	for _, f := range r.Rules { // KIN-437: bounded and checked by the workflow domain
		out.Rules = append(out.Rules, workflow.RuleFile{Source: f.Source, Kind: f.Kind, Path: f.Path, SHA256: f.SHA256,
			Status: f.Status})
	}
	if u := r.Usage; u != nil {
		out.Usage = workflow.AgentUsage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
			CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens, CostUSD: u.CostUSD, Turns: u.Turns}
	}
	return out
}

func attemptError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, workflow.ErrStaleFence), errors.Is(err, workflow.ErrLeaseExpired), errors.Is(err, workflow.ErrNotFound):
		return errors.Join(runners.ErrStaleAttempt, err)
	case errors.Is(err, workflow.ErrInvalidTransition), errors.Is(err, workflow.ErrAttemptUnknown):
		return errors.Join(runners.ErrEventRejected, err)
	}
	return err
}
