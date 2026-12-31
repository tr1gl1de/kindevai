package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Candidate is a runner the scheduler may give a project's steps to (see domain.RunnerCandidate).
type Candidate = domain.RunnerCandidate

// RunnerPool is the runners context's API as the scheduler needs it.
type RunnerPool interface {
	Candidates(ctx context.Context, projectID string) ([]Candidate, error)
}

// RunnerPresence is the runners context's liveness as the offline release needs it (KIN-118).
type RunnerPresence interface {
	// Offline returns, for each of runnerIDs that is offline now (no live session, or its heartbeats stopped), the
	// time it counts as offline from; online runners are left out.
	Offline(ctx context.Context, runnerIDs []string) (map[string]time.Time, error)
}

// AgentRouter is the routing context (KIN-33) as the scheduler needs it.
type AgentRouter interface {
	// Route returns the permitted CLI chain for a step of role in the project (System → Project → Role binding),
	// author being the CLI that did the work under review ("" when unknown), with the runners' CLI cool-downs.
	Route(ctx context.Context, projectID, role, author string) (AgentRoute, error)
}

// AgentRoute is routing's answer for one step.
type AgentRoute struct {
	Chain []domain.AgentChoice // permitted choices in order; empty: nothing permitted
	// Blocked explains an empty Chain (shown as the task's BLOCKED(agent) detail).
	Blocked string
	// Cooling reports a runner's CLI held after cli_limit (until a reset, or until the Owner acts); nil: none.
	Cooling func(runnerID, agent string) (domain.Cooling, bool)
	// NearLimit reports a runner's CLI at 90% or more of a fresh usage window (KIN-142): it ranks below the others
	// for that CLI; nil: none.
	NearLimit func(runnerID, agent string) bool
}

// prefer puts the CLI a person chose for the task first (KIN-379). A choice the chain does not permit changes nothing: the
// Owner's switches and role bindings decide what may run.
func (r AgentRoute) prefer(agent string) AgentRoute {
	if agent == "" || len(r.Chain) < 2 {
		return r
	}
	r.Chain = slices.Clone(r.Chain)
	slices.SortStableFunc(r.Chain, func(a, b domain.AgentChoice) int {
		switch {
		case a.Agent == agent && b.Agent != agent:
			return -1
		case a.Agent != agent && b.Agent == agent:
			return 1
		}
		return 0
	})
	return r
}

// AgentMock is the agent of mock plans (the mock adapter, no AI): they are never routed.
const AgentMock = "mock"

// Assignment is one attempt the scheduler hands to a runner (the runner checks it again itself).
type Assignment struct {
	StepID      string
	StepKey     string
	Fence       int64
	ExecutionID string
	TaskID      string
	ProjectID   string
	// ChatOwner (KIN-653) is whose main chat a run without a task is: it names the pseudo-task instead of the project.
	ChatOwner string
	// Report (KIN-701): the run without a task writes a report of the project; it names the pseudo-task too.
	Report     bool
	Repository string
	Scope      []string
	// Agent is the AI CLI routing chose (AgentMock for mock plans, "" without routing), Model its model ("" = the
	// CLI's default) and Role the step's platform role (KIN-33).
	Agent string
	Model string
	Role  string
	// Prompt is the step's prompt/context package for an AI CLI (KIN-79), Resume the native session it continues
	// ("" for a new one; the planner's repeat and replan on the same runner, KIN-34).
	Prompt string
	Resume string
	// The review loop (KIN-35): TestCommand is the repository's test command the runner runs in the worktree after an
	// implementer's CLI ("" none); DiffBase..DiffHead the work a reviewer reviews (the runner adds the bounded diff to
	// its prompt).
	TestCommand string
	DiffBase    string
	DiffHead    string
	// BranchHead is the published head of the step's work branch for a CI fix round's implementer (KIN-106): the
	// runner continues from it even when it does not hold the branch (the runner that did was lost).
	BranchHead string
	// Attachments are the files the attempt gets (the runner downloads them): those of the plan chat message a turn answers
	// (KIN-124), or the task's (KIN-250, KIN-368).
	Attachments []domain.Attachment
	// ForbiddenFiles are every plan chat attachment of the task (KIN-229; purged ones too): a publish attempt's
	// runner refuses to push work that contains a copy of one.
	ForbiddenFiles []FileDigest
	// Reads are other repositories of the project the attempt's AI CLI may read (KIN-329): names only, the credentials are
	// issued right before sending, if the Owner's switch is still on.
	Reads []string
	// Merge: a conflict resolution's implementer merges the head of the integration branch into its work branch first
	// (KIN-389); Timeout bounds its CLI (0: the runner's default).
	Merge   bool
	Timeout time.Duration
	// MaxTokens is a chat turn's token budget (KIN-419; 0: none). Role RoleChat and a budget go only to a runner that
	// advertised execution.assign.chat (protocol.Assign.Sendable).
	MaxTokens int64
	// CommitMessage is the neutral message of the commit of work a step's agent leaves uncommitted (KIN-438:
	// domain.WorkTitle; the agent writes its own commits).
	CommitMessage string
	// BypassPermissions asks for the AI CLI's permission bypass (KIN-479): only an implementer's, only while the
	// Owner's switch (PermissionGate) is on. The runner grants it with or without the optional strict-egress sandbox
	// (KIN-513); a strict profile whose sandbox does not verify still refuses the attempt.
	BypassPermissions bool
	// Capabilities are the tools the step needs and SDKInstall the project's policy for installing a missing one
	// (protocol.SDKInstallOn, protocol.SDKInstallOff): names and on/off only (sdkinstall.go). Not for a publish
	// attempt, which runs no CLI.
	Capabilities []string
	SDKInstall   string
}

// PermissionGate is the Owner's full-autonomy switch (KIN-479, the approvals context): whether an implementer's AI CLI
// working on the task in the repository runs with its permission prompts off. Asked in the scheduler's transaction.
type PermissionGate interface {
	// MayBypassPermissions: every one of the repositories (the step's and those it may read) allows the bypass.
	MayBypassPermissions(ctx context.Context, taskID string, repositories []string) (bool, error)
}

// bypassFor asks the Owner's switch, before routing, whether the step's next attempt carries the permission bypass:
// only a routed implementer attempt (not a review or a publish), for its repository and every repository it may read
// (the strictest decides, KIN-479).
func (s *Service) bypassFor(ctx context.Context, routed bool, t domain.Task, plan domain.Plan, ps domain.PlanStep, st *domain.Step) (bool, error) {
	if s.Permissions == nil || !routed || ps.StepRole() != domain.StepRoleImplementer ||
		st.Phase == domain.PhaseReview || st.Phase == domain.PhasePublish {
		return false, nil
	}
	repos := append([]string{ps.Repository}, plan.ReadsOf(ps)...)
	on, err := s.Permissions.MayBypassPermissions(ctx, t.ID, repos)
	if err != nil {
		return false, fmt.Errorf("permission bypass of %s: %w", ps.Repository, err)
	}
	return on, nil
}

// bypassable reports an assignment that may carry the permission bypass: an implementer's AI CLI. A planner, a
// reviewer, a publisher, a chat turn or the mock agent never gets it.
func bypassable(a Assignment) bool {
	return a.Role == domain.StepRoleImplementer && a.Agent != "" && a.Agent != AgentMock && a.Agent != domain.AgentPublish
}

// FileDigest is a file by size and hex SHA-256 (KIN-229).
type FileDigest struct {
	SHA256 string
	Size   int64
}

// maxForbiddenFiles bounds Assignment.ForbiddenFiles (protocol.MaxForbiddenFiles: a publish assignment must fit one
// channel message). A task's chat holds far fewer by default (20 messages × 10 files); past the bound the newest
// files are checked.
const maxForbiddenFiles = 500

// attachmentDigests are the distinct digests of the task's sent plan chat attachments, newest first up to
// maxForbiddenFiles, and of its local card's files (KIN-250), then ordered.
func (s *Service) attachmentDigests(ctx context.Context, t domain.Task) ([]FileDigest, error) {
	taskID := t.ID
	var all []domain.Attachment
	if s.Attachments != nil {
		byMessage, err := s.Attachments.MessageAttachments(ctx, taskID)
		if err != nil {
			return nil, fmt.Errorf("attachments of %s: %w", taskID, err)
		}
		for _, list := range byMessage {
			all = append(all, list...)
		}
		own, err := s.Attachments.TaskFiles(ctx, taskID)
		if err != nil {
			return nil, fmt.Errorf("files of %s: %w", taskID, err)
		}
		all = append(all, own...)
	}
	slices.SortFunc(all, func(a, b domain.Attachment) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	seen := map[FileDigest]bool{}
	var out []FileDigest
	add := func(d FileDigest) {
		if !seen[d] && len(out) < maxForbiddenFiles {
			seen[d] = true
			out = append(out, d)
		}
	}
	for _, a := range all {
		add(FileDigest{SHA256: a.SHA256, Size: a.Size})
	}
	if s.CardFiles != nil && t.LocalIssueID != "" {
		card, err := s.CardFiles.CardFileDigests(ctx, t.LocalIssueID)
		if err != nil {
			return nil, fmt.Errorf("card files of %s: %w", taskID, err)
		}
		for _, d := range card {
			add(d)
		}
	}
	slices.SortFunc(out, func(a, b FileDigest) int {
		return cmp.Or(strings.Compare(a.SHA256, b.SHA256), cmp.Compare(a.Size, b.Size))
	})
	return out, nil
}

// TestCommands gives the test command configured for a project's repository (KIN-35; "" when none is).
type TestCommands interface {
	TestCommand(ctx context.Context, projectID, repository string) (string, error)
}

// Dispatcher queues runner commands in the use case's transaction (the runner's ordered command log, KIN-22), so a
// command commits or rolls back with the state change that caused it.
type Dispatcher interface {
	Assign(ctx context.Context, runnerID string, a Assignment) error
	// Cancel asks the runner to stop the attempt's process group.
	Cancel(ctx context.Context, runnerID, stepID string, fence int64, reason string) error
}

// Cancel reasons sent to runners.
const (
	CancelReasonCancelled = "cancelled"
	CancelReasonStale     = "stale_fence"
	// CancelReasonRunnerDisabled: the Owner disabled the runner (KIN-63).
	CancelReasonRunnerDisabled = "runner_" + ReleaseDisabled
	// CancelReasonScopeExceeded: the attempt changed files beyond the approved scope; the step waits for a new
	// approval (KIN-51).
	CancelReasonScopeExceeded = "scope_exceeded"
	// CancelReasonAgentStopped: the Owner's emergency stop of the attempt's AI CLI (KIN-33).
	CancelReasonAgentStopped = "agent_stopped"
	// CancelReasonBypassRevoked: the Owner switched the AI CLI's permission bypass off (KIN-479); the step runs again
	// without it.
	CancelReasonBypassRevoked = "bypass_revoked"
)

// Wait details shown with a task BLOCKED for a runner.
const (
	DetailNoRunner   = "waiting for a runner: no approved, online runner of this project has the step's capabilities and disk space"
	DetailRunnerLost = "waiting for the runner to reconnect: the outcome of a running attempt is unknown until it reconciles"
	DetailNoAgent    = "waiting for an AI CLI: none is enabled for the step's role in this project"
	DetailCLILimit   = "waiting for a CLI usage limit to reset"
	// DetailPinnedRunner: a step of the review loop waits for the runner whose repository cache holds its work
	// branch (KIN-35; %s is the runner).
	DetailPinnedRunner = "waiting for runner %s: it holds the step's work branch (implementation, review and fixes run there)"
)

// routedWait: the wait reasons the scheduler itself sets and lifts by routing the step again.
func routedWait(r domain.WaitReason) bool {
	return r == domain.WaitRunner || r == domain.WaitAgent || r == domain.WaitCLILimit
}

// Schedule is one scheduler pass (KIN-23): leases that ran out are handled, READY tasks start their execution, and
// every running execution's schedulable steps are claimed for a candidate runner with an execution.assign command
// in the same transaction. Work goes in the start order (card priority, then first in first out; startorder.go). A step
// without a candidate waits for a runner, and a task that cannot progress is
// BLOCKED with reason runner until a candidate appears (resumed automatically). While Pause reports maintenance
// mode only the lease pass runs.
func (s *Service) Schedule(ctx context.Context) error {
	if _, err := s.ExpireLeases(ctx); err != nil {
		return err
	}
	// A failed offline release is retried by the next pass; it never stops this one.
	releaseErr := s.releaseOfflineRunners(ctx)
	if s.Pause != nil {
		paused, err := s.Pause.SchedulingPaused(ctx)
		if err != nil {
			return err
		}
		if paused {
			return releaseErr // maintenance mode: no new executions or step claims (KIN-41)
		}
	}
	errs := []error{releaseErr}
	if err := s.schedulePlanning(ctx); err != nil {
		errs = append(errs, err)
	}
	ready, err := s.Repo.ReadyQueue(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	paused, err := s.Repo.PausedTasks(ctx) // KIN-533: paused tasks keep their place and get nothing
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	startable, err := s.startableNow(ctx, startEntries(ready), paused)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, r := range startable {
		if _, err := s.StartExecution(ctx, r.ID); err != nil && !errors.Is(err, domain.ErrInvalidTransition) &&
			!errors.Is(err, domain.ErrConflict) && !errors.Is(err, ErrStartHeld) {
			errs = append(errs, fmt.Errorf("starting task %s: %w", r.ID, err))
		}
	}
	running, err := s.Repo.ExecutionQueue(ctx)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, r := range startEntries(running) {
		if err := s.scheduleExecution(ctx, r.ID); err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, fmt.Errorf("scheduling execution %s: %w", r.ID, err))
		}
	}
	// KIN-419: chat turns take what the steps left of the runners' slots.
	if err := s.scheduleChats(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := s.scheduleReports(ctx); err != nil { // KIN-701: after the people who wait for an answer
		errs = append(errs, err)
	}
	if err := s.retryReportPosts(ctx); err != nil { // KIN-704
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ScheduleTask is a scheduler pass for one task only (KIN-169: the demo runner plays a live task while the scheduler
// is off, so nothing else changes): a READY task starts its execution and its running execution's schedulable steps
// are claimed. Leases, planning runs and other tasks are left alone. domain.ErrNotFound for an unknown task.
func (s *Service) ScheduleTask(ctx context.Context, taskID string) error {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return err
	}
	if t.State == domain.TaskReady {
		if _, err := s.StartExecution(ctx, taskID); err != nil && !errors.Is(err, domain.ErrInvalidTransition) &&
			!errors.Is(err, domain.ErrConflict) && !errors.Is(err, ErrStartHeld) {
			return fmt.Errorf("starting task %s: %w", taskID, err)
		}
	}
	e, err := s.Repo.RunningExecution(ctx, taskID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := s.scheduleExecution(ctx, e.ID); err != nil && !errors.Is(err, domain.ErrConflict) {
		return fmt.Errorf("scheduling execution %s: %w", e.ID, err)
	}
	return nil
}

// schedulable: READY, WAITING for a runner, an AI CLI or a CLI limit without an unknown attempt (KIN-33), or
// WAITING for the network once its retry is due (KIN-31). A step a CLI limit held (KIN-79) waits for the limit's
// reset unless routing may pick another CLI or runner (routed: the runner's CLI cools down in routing meanwhile).
func schedulable(st *domain.Step, now time.Time, routed bool) bool {
	return st.State == domain.StepReady ||
		st.State == domain.StepWaiting && routedWait(st.WaitReason) && !st.AttemptUnknown() &&
			(st.WaitReason != domain.WaitCLILimit || routed || st.CLILimitRetryDue(now)) ||
		st.NetworkRetryDue(now)
}

func (s *Service) scheduleExecution(ctx context.Context, id string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, err := s.Repo.Execution(ctx, id)
		if err != nil || e.State != domain.ExecutionRunning {
			return err
		}
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return err
		}
		blockedForRunner := t.State == domain.TaskBlocked && routedWait(t.BlockReason) &&
			t.BlockedFrom == domain.TaskRunning
		if t.State != domain.TaskRunning && !blockedForRunner {
			return nil // blocked for something else, or finishing: not the scheduler's business
		}
		if paused, err := s.Repo.TaskPaused(ctx, t.ID); err != nil || paused {
			return err // KIN-533: an attempt already running finishes its step; no new step is claimed meanwhile
		}
		rev, err := s.Repo.Revision(ctx, e.TaskID, e.PlanRevision)
		if err != nil {
			return err
		}
		// KIN-618: a run of a plan stored before, whose paths read as others, claims nothing more and says why.
		if rev.Plan().HasHiddenPaths() {
			return s.applyExecution(ctx, e, func(_ context.Context, e *domain.Execution, now time.Time) error {
				e.Refuse(domain.HiddenPathsReason, now)
				return nil
			})
		}
		caps := map[string]domain.PlanStep{}
		for _, ps := range rev.Plan().Steps {
			caps[ps.Key] = placeable(ps)
		}
		mock := rev.CreatedBy() == MockPlanner
		routed := s.Agents != nil && !mock
		if !slices.ContainsFunc(e.Steps, func(st domain.Step) bool { return schedulable(&st, s.now(), routed) }) &&
			!blockedForRunner && t.State == domain.TaskRunning {
			return s.blockIfStuck(ctx, &e, &t, nil) // nothing to assign: only the task's block state may change
		}
		cands, err := s.Runners.Candidates(ctx, t.ProjectID)
		if err != nil {
			return fmt.Errorf("runner candidates: %w", err)
		}
		cands, held, err := s.runnerLoad(ctx, cands) // in this transaction: earlier assignments of the pass count
		if err != nil {
			return err
		}
		install, err := s.sdkInstallAllowed(ctx, t.ProjectID)
		if err != nil {
			return err
		}
		cands = installable(cands, install)
		now := s.now()
		req, err := s.planRequest(ctx, t)
		if err != nil {
			return err
		}
		before := e.Clone()
		why := map[string]domain.Reason{}
		routes := map[[2]string]AgentRoute{} // role, author → route, read once per pass
		for i := range e.Steps {
			st := &e.Steps[i]
			if !schedulable(st, now, routed) {
				continue
			}
			ps := caps[st.Key]
			stepCands := cands
			if st.MergesBase() { // KIN-389: only a runner that merges the integration branch resolves a conflict
				stepCands = slices.DeleteFunc(slices.Clone(cands), func(c Candidate) bool { return !c.Merges })
			}
			bypass, err := s.bypassFor(ctx, routed, t, rev.Plan(), ps, st)
			if err != nil {
				return err
			}
			var c Candidate
			var choice domain.AgentChoice
			var reason domain.Reason
			ok := false
			// KIN-513: the bypass needs no strict runner; a runner whose required sandbox is unverified is already dropped.
			if c, choice, reason, ok, err = s.route(ctx, routed, routes, &e, t, ps, st, stepCands, held); err != nil {
				return err
			}
			if !ok {
				why[st.ID] = reason
				if st.State == domain.StepReady || st.State == domain.StepWaiting && routedWait(st.WaitReason) &&
					st.WaitReason != reason.Code {
					if err := e.WaitStep(st.ID, reason.Code, now); err != nil {
						return err
					}
				}
				continue
			}
			if t.State == domain.TaskBlocked {
				if err := t.Resume(now); err != nil {
					return err
				}
			}
			if st.State == domain.StepWaiting {
				if err := e.ResumeStep(st.ID, now); err != nil {
					return err
				}
			}
			claim, err := s.stepClaim(ctx, routed, mock && s.MockReviewLoop, t.ProjectID, ps, st, choice)
			if err != nil {
				// The registry could not be read: this step waits for the next pass, the others go on (never without
				// its test evidence).
				continue
			}
			reads, err := s.mayRead(ctx, t.ProjectID, c)
			if err != nil {
				continue // as above: the next pass asks again
			}
			l, err := e.ClaimStep(st.ID, c.ID, claim, now, s.leaseTTL())
			if errors.Is(err, domain.ErrParallelismLimit) {
				break
			}
			if err != nil {
				return err
			}
			answers, err := s.stepAnswers(ctx, st) // KIN-480
			if err != nil {
				return err
			}
			outcomes := s.claimOutcomes(ctx, t.ID, st)
			a := stepAssignment(&e, t, rev.Plan(), ps, st, choice, l.Fence, reads, req, answers, outcomes)
			if err := s.notesCarried(ctx, &e, st, req.Notes, l.Fence, now); err != nil {
				return err
			}
			if err := s.decisionsCarried(ctx, st, &a, answers, c.ID, l.Fence); err != nil { // KIN-480
				return err
			}
			resumeInterrupted(st, &a, c.ID) // KIN-532
			if a.Role == domain.StepRolePublisher {
				if a.ForbiddenFiles, err = s.attachmentDigests(ctx, t); err != nil {
					return err
				}
			}
			a.BypassPermissions = bypass && bypassable(a) // KIN-479: the Owner's switch only, read before routing
			if a.Role != domain.StepRolePublisher {
				a.Capabilities, a.SDKInstall = ps.Capabilities, sdkPolicy(install)
			}
			st.Bypass = a.BypassPermissions
			if err := s.Dispatcher.Assign(ctx, c.ID, a); err != nil {
				return fmt.Errorf("queueing the assignment: %w", err)
			}
			held[c.ID]++
		}
		if !executionEqual(before, e) {
			if err := s.Repo.SaveExecution(ctx, &e); err != nil {
				return err
			}
		}
		return s.blockIfStuck(ctx, &e, &t, why)
	})
}

// resumeInterrupted gives the first claim after an interrupt (KIN-532), on the runner that holds the interrupted attempt's
// session and branch and with the same CLI, the session to resume; the person's message is a note in the prompt
// (stepAssignment). A reviewer or publisher resumes nothing, and an answer to a decision request comes first.
func resumeInterrupted(st *domain.Step, a *Assignment, runnerID string) {
	if a.Resume != "" || a.Role == domain.StepRoleReviewer || a.Role == domain.StepRolePublisher {
		return
	}
	if session, holder, agent, ok := st.InterruptedSession(); ok && holder == runnerID && agent == a.Agent {
		a.Resume = session
	}
}

// runnerLoad returns the candidates with their recent failures (KIN-76) and the steps each runner holds (KIN-65).
func (s *Service) runnerLoad(ctx context.Context, cands []Candidate) ([]Candidate, map[string]int, error) {
	held, err := s.heldSlots(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("runner load: %w", err)
	}
	if held == nil {
		held = map[string]int{}
	}
	failures, err := s.Repo.RecentFailures(ctx, s.now().Add(-domain.FailureWindow))
	if err != nil {
		return nil, nil, fmt.Errorf("runner failures: %w", err)
	}
	out := slices.Clone(cands)
	for i := range out {
		out[i].RecentFailures = failures[out[i].ID]
	}
	return out, held, nil
}

// placeable is the plan step as placement sees it (KIN-405): only the capabilities a runner can report count, so a
// stored plan with a free-form one ("rust", "node-foo") is still placed.
func placeable(ps domain.PlanStep) domain.PlanStep {
	ps.Capabilities = protocol.KnownStepCapabilities(ps.Capabilities)
	return ps
}

// noRunner is the WAITING(runner) reason of a step no candidate took: no runner of the project has a tool it needs
// (KIN-405), the runners able to take it are all at their parallel-step limit (KIN-76), or there is none.
func noRunner(cands []Candidate, caps []string, held map[string]int) domain.Reason {
	if missing := domain.MissingTools(cands, caps); len(cands) > 0 && len(missing) > 0 {
		return domain.Reason{Code: domain.WaitRunner, Detail: domain.NoRunnerWith(missing)}
	}
	if domain.AtLimit(cands, caps, held) {
		return domain.Reason{Code: domain.WaitRunner, Detail: domain.DetailRunnersAtLimit}
	}
	return domain.Reason{Code: domain.WaitRunner, Detail: DetailNoRunner}
}

// route picks the runner and AI CLI for a step (KIN-33). Unrouted (mock plans, or no router configured) it is a
// plain runner pick; routed, the permitted chain of the step's role decides, and the reason says why nothing fits.
//
// A runner whose SDK install failed for the step counts only with the tools it has (domain.SDKFailure.Holds); when
// nothing else can take the step, the reason is that failure.
func (s *Service) route(ctx context.Context, routed bool, routes map[[2]string]AgentRoute, e *domain.Execution,
	t domain.Task, ps domain.PlanStep, st *domain.Step, cands []Candidate, held map[string]int) (Candidate, domain.AgentChoice, domain.Reason, bool, error) {
	free, failed := st.WithoutFailedInstalls(cands, s.now())
	c, choice, reason, ok, err := s.routeStep(ctx, routed, routes, e, t, ps, st, free, held)
	if err == nil && !ok {
		reason = sdkBlocked(reason, failed, cands)
	}
	return c, choice, reason, ok, err
}

func (s *Service) routeStep(ctx context.Context, routed bool, routes map[[2]string]AgentRoute, e *domain.Execution,
	t domain.Task, ps domain.PlanStep, st *domain.Step, cands []Candidate, held map[string]int) (Candidate, domain.AgentChoice, domain.Reason, bool, error) {
	if st.PinnedRunner != "" {
		// The step's work branch lives in this runner's repository cache: its review and fix rounds run there only.
		cands = slices.DeleteFunc(slices.Clone(cands), func(c Candidate) bool { return c.ID != st.PinnedRunner })
		if len(cands) == 0 {
			return Candidate{}, domain.AgentChoice{}, domain.Reason{Code: domain.WaitRunner,
				Detail: fmt.Sprintf(DetailPinnedRunner, st.PinnedRunner)}, false, nil
		}
		if missing := domain.MissingTools(cands, ps.Capabilities); len(missing) > 0 {
			// KIN-405: only this runner can take the step, so the tools go there, whatever the other runners have.
			return Candidate{}, domain.AgentChoice{}, domain.Reason{Code: domain.WaitRunner,
				Detail: domain.RunnerLacks(st.PinnedRunner, missing)}, false, nil
		}
	}
	if st.Phase == domain.PhasePublish {
		// KIN-36: the runner's own git push of the reviewed head, no AI CLI to route.
		c, ok := domain.PickRunner(cands, ps.Capabilities, held)
		return c, domain.AgentChoice{Agent: domain.AgentPublish}, noRunner(cands, ps.Capabilities, held), ok, nil
	}
	if !routed {
		c, ok := domain.PickRunner(cands, ps.Capabilities, held)
		var choice domain.AgentChoice
		if s.Agents != nil {
			choice.Agent = AgentMock
		}
		return c, choice, noRunner(cands, ps.Capabilities, held), ok, nil
	}
	key := routeKey(e, ps, st)
	r, cached := routes[key]
	if !cached {
		var err error
		if r, err = s.Agents.Route(ctx, t.ProjectID, key[0], key[1]); err != nil {
			return Candidate{}, domain.AgentChoice{}, domain.Reason{}, false, fmt.Errorf("routing step %s: %w", ps.Key, err)
		}
		routes[key] = r
	}
	if key[0] != domain.StepRoleReviewer { // the review stays independent of the choice
		r = r.prefer(t.Agent)
	}
	if len(r.Chain) == 0 {
		detail := r.Blocked
		if detail == "" {
			detail = DetailNoAgent
		}
		return Candidate{}, domain.AgentChoice{}, domain.Reason{Code: domain.WaitAgent, Detail: detail}, false, nil
	}
	c, choice, reason, ok := domain.PickRoute(cands, ps.Capabilities, held, r.Chain, r.Cooling, r.NearLimit)
	return c, choice, reason, ok, nil
}

// routeKey is the role and author a step is routed by (route's cache key).
func routeKey(e *domain.Execution, ps domain.PlanStep, st *domain.Step) [2]string {
	if st.Phase == domain.PhaseReview {
		return [2]string{domain.StepRoleReviewer, st.Author()} // the independent review of the step's own work
	}
	return [2]string{ps.StepRole(), author(e, ps)}
}

// author is the AI CLI that did the work a step reviews: the CLI the Control Plane assigned to the latest claim of
// a succeeded dependency (never what a runner reports), the most recently finished one first; "" when none is
// known (mock, no dependency).
func author(e *domain.Execution, ps domain.PlanStep) string {
	if ps.StepRole() != domain.StepRoleReviewer {
		return ""
	}
	var best string
	var at time.Time
	for _, key := range ps.DependsOn {
		d := e.StepByKey(key)
		if d == nil || d.State != domain.StepSucceeded || d.Agent == "" || d.Agent == AgentMock || len(d.Attempts) == 0 {
			continue
		}
		last := d.Attempts[len(d.Attempts)-1]
		if f := last.FinishedAt; best == "" || f != nil && f.After(at) {
			best = d.Agent
			if a := d.Author(); a != "" {
				best = a // the step ran its own review loop (KIN-35): its implementer wrote the work, not its reviewer
			}
			if f != nil {
				at = *f
			}
		}
	}
	return best
}

// stepClaim decides the review loop for a claim (KIN-35): a routed implementer step on an AI CLI runs it (so does a
// mock plan's implementer step when mockLoop, KIN-169 demo mode), and its implementation attempts get the
// repository's test command.
func (s *Service) stepClaim(ctx context.Context, routed, mockLoop bool, projectID string, ps domain.PlanStep, st *domain.Step,
	choice domain.AgentChoice) (domain.StepClaim, error) {
	implementer := ps.StepRole() == domain.StepRoleImplementer
	c := domain.StepClaim{Agent: choice,
		Review: routed && implementer && choice.Agent != "" && choice.Agent != AgentMock || mockLoop && implementer}
	if (c.Review || st.Review) && st.Phase == domain.PhaseImplement && s.TestCommands != nil {
		cmd, err := s.TestCommands.TestCommand(ctx, projectID, ps.Repository)
		if err != nil {
			return domain.StepClaim{}, fmt.Errorf("test command of %s: %w", ps.Repository, err)
		}
		c.TestCommand = cmd
	}
	return c, nil
}

// stepAssignment is the execution.assign of a claimed step: outside the review loop the plain step prompt; in it the
// implementer's prompt (plan step, test command, fix feedback) or the reviewer's (the work base..head, the runner's
// test evidence, the implementer's handoff).
func stepAssignment(e *domain.Execution, t domain.Task, plan domain.Plan, ps domain.PlanStep, st *domain.Step,
	choice domain.AgentChoice, fence int64, mayRead bool, req planRequest, answers []domain.Decision, outcomes []domain.TrackerOutcome) Assignment {
	earlier := e.EarlierSteps(plan, ps)
	var others []string
	if mayRead {
		others = plan.ReadsOf(ps)
	}
	reads := len(others) > 0
	a := Assignment{StepID: st.ID, StepKey: st.Key, Fence: fence, ExecutionID: e.ID, TaskID: t.ID, ProjectID: t.ProjectID,
		Repository: ps.Repository, Scope: ps.Scope, Agent: choice.Agent, Model: choice.Model, Role: ps.StepRole(),
		Prompt: domain.StepPromptTracked(t, plan, ps, req.Context, earlier, reads, answers, outcomes, req.Notes...), Reads: others,
		CommitMessage: domain.WorkTitle(t, ps.Title)}
	switch {
	case !st.Review:
	case st.Phase == domain.PhasePublish:
		// KIN-36: push exactly the reviewed head; the runner derives the branch from the task and step.
		impl, _ := st.LastImplementation()
		a.Role, a.Model, a.Prompt, a.DiffHead, a.Reads = domain.StepRolePublisher, "", "", impl.HeadSHA, nil
	case st.Phase == domain.PhaseReview:
		impl, _ := st.LastImplementation()
		a.Role, a.DiffBase, a.DiffHead = domain.StepRoleReviewer, impl.BaseSHA, impl.HeadSHA
		a.Prompt = domain.ReviewPrompt(domain.ReviewInput{Task: t, Plan: plan, Step: ps,
			Handoff: domain.ParseHandoff(impl.Report.Result), Files: impl.Files, Tests: impl.Tests, BaseSHA: impl.BaseSHA,
			HeadSHA: impl.HeadSHA, Round: st.Round, Earlier: earlier, Reads: reads, Context: req.Context, Attachments: len(req.Files)})
		if st.Resolving { // KIN-389
			a.Prompt += domain.ConflictReviewNote
		}
	default:
		a.TestCommand, a.BranchHead, a.Attachments = st.TestCommand, st.PublishedHead(), req.Files
		if st.MergesBase() { // KIN-389
			a.Merge, a.Timeout = true, domain.ConflictTimeout
		}
		a.Prompt = domain.ImplementerPrompt(domain.ImplementerInput{Task: t, Plan: plan, Step: ps, TestCommand: st.TestCommand,
			Feedback: st.RetryFeedback(), Round: st.Round, Earlier: earlier, Reads: reads, Context: req.Context, Attachments: len(req.Files),
			Notes: req.Notes, Decisions: answers, TrackerOutcomes: outcomes})
	}
	return a
}

func executionEqual(a, b domain.Execution) bool {
	if len(a.Steps) != len(b.Steps) {
		return false
	}
	for i := range a.Steps {
		x, y := a.Steps[i], b.Steps[i]
		if x.State != y.State || x.Fence != y.Fence || x.WaitReason != y.WaitReason || x.RunnerID != y.RunnerID ||
			x.Agent != y.Agent || x.Model != y.Model || x.Review != y.Review || x.Phase != y.Phase || x.Round != y.Round ||
			x.PinnedRunner != y.PinnedRunner || x.TestCommand != y.TestCommand || x.AttemptBase != y.AttemptBase ||
			x.CIRound != y.CIRound || x.CIFeedback != y.CIFeedback || x.ConflictRound != y.ConflictRound ||
			x.Resolving != y.Resolving || x.ResolveFrom != y.ResolveFrom || !slices.Equal(x.Conflicts, y.Conflicts) ||
			x.ConflictStop != y.ConflictStop || x.ConflictAllowed != y.ConflictAllowed || x.ConflictBeyond != y.ConflictBeyond ||
			!reflect.DeepEqual(x.Resolved, y.Resolved) || x.Bypass != y.Bypass {
			return false
		}
	}
	return true
}

// blockIfStuck saves the task BLOCKED while a step waits for a runner, an AI CLI or a CLI limit and none is claimed
// or running, and resumes it otherwise. The reason is the first waiting step's (why: this pass's routing reasons
// by step id; nil keeps the task's current reason); a blocked task whose reason changed is re-blocked with the new
// one. t is saved only when it changed (or was resumed above).
func (s *Service) blockIfStuck(ctx context.Context, e *domain.Execution, t *domain.Task, why map[string]domain.Reason) error {
	waiting, lost, active := false, false, false
	var reason *domain.Reason
	for i := range e.Steps {
		st := &e.Steps[i]
		switch {
		case st.State == domain.StepClaimed || st.State == domain.StepRunning:
			active = true
		case st.State == domain.StepWaiting && routedWait(st.WaitReason):
			waiting = true
			lost = lost || st.AttemptUnknown()
			if r, ok := why[st.ID]; ok && reason == nil {
				reason = &r
			}
		}
	}
	now := s.now()
	stored, err := s.Repo.Task(ctx, t.ID)
	if err != nil {
		return err
	}
	stuck := waiting && !active
	want := domain.Reason{Code: domain.WaitRunner, Detail: DetailNoRunner}
	switch {
	case lost:
		want.Detail = DetailRunnerLost
	case reason != nil:
		want = *reason
	}
	ours := t.State == domain.TaskBlocked && routedWait(t.BlockReason) && t.BlockedFrom == domain.TaskRunning
	switch {
	case stuck && t.State == domain.TaskRunning:
		if err := t.Transition(domain.TaskBlocked, want, now); err != nil {
			return err
		}
	case stuck && ours && (lost || reason != nil) && t.Reason != want:
		if err := t.Resume(now); err != nil {
			return err
		}
		if err := t.Transition(domain.TaskBlocked, want, now); err != nil {
			return err
		}
	case !stuck && ours:
		if err := t.Resume(now); err != nil {
			return err
		}
	}
	if t.State == stored.State && t.Reason == stored.Reason {
		return nil
	}
	return s.saveTask(ctx, t)
}

// RenewRunnerLeases extends the lease of every RUNNING step the runner holds (its heartbeat, KIN-20). A CLAIMED
// step is not renewed: its runner has not started it, so if the assignment was lost the lease returns it to READY
// (a late start is then stale and cancelled). A lease that already ran out is not renewed either: that attempt is
// reconciled instead.
func (s *Service) RenewRunnerLeases(ctx context.Context, runnerID string) error {
	ids, err := s.Repo.ExecutionsHeldBy(ctx, runnerID)
	if err != nil {
		return err
	}
	var errs []error
	if err := s.renewPlanningLeases(ctx, runnerID); err != nil {
		errs = append(errs, err)
	}
	for _, id := range ids {
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			e, err := s.Repo.Execution(ctx, id)
			if err != nil {
				return err
			}
			now, renewed := s.now(), false
			for _, st := range e.Steps {
				if st.RunnerID != runnerID || st.State != domain.StepRunning {
					continue
				}
				if _, err := e.Renew(st.ID, runnerID, st.Fence, now, s.leaseTTL()); err == nil {
					renewed = true
				}
			}
			if !renewed {
				return nil
			}
			return s.Repo.SaveExecution(ctx, &e)
		})
		if err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// AttemptReport is one attempt in a runner's reconciliation response.
type AttemptReport struct {
	StepID  string
	Fence   int64
	Running bool // the process is alive
	Result  bool // finished; its terminal event is still in the runner's spool and arrives as an event
}

// ReconcileRunner applies a runner's reconciliation (sent whenever its session opens, KIN-22/23). For every step
// the runner holds: a live process brings an unknown attempt back to RUNNING under the same token (no second
// process); a kept result is left to its spooled event; no process and no result fails the attempt (retried within
// the budget). A CLAIMED step the runner does not know yet is left alone: its assignment may still be in flight,
// and its lease returns it to READY otherwise. A running process the Control Plane no longer assigns to the runner
// (superseded token, finished execution) gets an execution.cancel.
func (s *Service) ReconcileRunner(ctx context.Context, runnerID string, reports []AttemptReport) error {
	if _, err := s.ExpireLeases(ctx); err != nil {
		return err
	}
	var planning, chats, written []AttemptReport
	reports = slices.DeleteFunc(slices.Clone(reports), func(r AttemptReport) bool {
		if _, ok := domain.ChatTurnID(r.StepID); ok { // KIN-419
			chats = append(chats, r)
			return true
		}
		if _, ok := domain.ReportID(r.StepID); ok { // KIN-701
			written = append(written, r)
			return true
		}
		_, ok := domain.PlanningRunID(r.StepID)
		if ok {
			planning = append(planning, r)
		}
		return ok
	})
	planErr := errors.Join(s.reconcilePlanning(ctx, runnerID, planning), s.reconcileChats(ctx, runnerID, chats),
		s.reconcileReports(ctx, runnerID, written))
	ids, err := s.Repo.ExecutionsHeldBy(ctx, runnerID)
	if err != nil {
		return err
	}
	type ak struct {
		step  string
		fence int64
	}
	byKey := map[ak]AttemptReport{}
	for _, r := range reports {
		byKey[ak{r.StepID, r.Fence}] = r
	}
	matched := map[ak]bool{}
	var errs []error
	for _, id := range ids {
		err := s.updateExecutionByID(ctx, id, func(_ context.Context, e *domain.Execution, now time.Time) error {
			for i := range e.Steps {
				st := &e.Steps[i]
				if st.RunnerID != runnerID || !st.Holding() {
					continue
				}
				k := ak{st.ID, st.Fence}
				r, known := byKey[k]
				matched[k] = known
				switch {
				case known && r.Result:
				case known && r.Running && st.AttemptUnknown():
					if err := e.Reconcile(st.ID, domain.ProcessAlive, now, s.leaseTTL(), s.maxAttempts()); err != nil {
						return err
					}
				case known && r.Running && st.State == domain.StepRunning:
					if _, err := e.Renew(st.ID, runnerID, st.Fence, now, s.leaseTTL()); err != nil &&
						!errors.Is(err, domain.ErrLeaseExpired) {
						return err
					}
				case known || st.State == domain.StepClaimed:
				case st.AttemptUnknown():
					if err := e.Reconcile(st.ID, domain.ProcessGone, now, s.leaseTTL(), s.maxAttempts()); err != nil {
						return err
					}
				default: // RUNNING, but the runner has no such process and no result
					if err := e.Fail(st.ID, runnerID, st.Fence, "process lost: the runner has no process and no result for this attempt",
						now, s.maxAttempts()); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("reconciling execution %s: %w", id, err))
		}
	}
	if s.Dispatcher != nil {
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			for _, r := range reports {
				if !r.Running || matched[ak{r.StepID, r.Fence}] {
					continue
				}
				if err := s.Dispatcher.Cancel(ctx, runnerID, r.StepID, r.Fence, CancelReasonStale); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, planErr)...)
}

// Release reasons of ReleaseRunner (KIN-63).
const (
	ReleaseDisabled = "disabled"
	ReleaseRevoked  = "revoked"
)

// ReleaseRunner takes every attempt away from a runner the Owner disabled or revoked (KIN-63). It joins the
// caller's transaction, so the attempts end together with the runner's status change: a running or unknown attempt
// fails ("runner disabled/revoked by the Owner") and is retried on another runner within the budget, a claimed step
// returns to READY. A disabled runner gets an execution.cancel (runner_disabled) for every released attempt, delivered
// from its command log when it connects again. A revoked runner never connects again, so nothing is queued for it
// (it would stay in the log for good): it stops its processes itself (fail-closed, close code 4410).
func (s *Service) ReleaseRunner(ctx context.Context, runnerID, reason string) error {
	if reason != ReleaseDisabled && reason != ReleaseRevoked {
		return fmt.Errorf("unknown runner release reason %q", reason)
	}
	cancel := CancelReasonRunnerDisabled
	if reason == ReleaseRevoked {
		cancel = "" // it never connects again
	}
	msg := "runner " + reason + " by the Owner"
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if _, err := s.releaseReports(ctx, cancel, func(r domain.Report) bool { return r.RunnerID == runnerID }); err != nil {
			return err
		}
		return s.releaseRunner(ctx, runnerID, cancel, func(e *domain.Execution, now time.Time) []domain.Released {
			return e.ReleaseRunner(runnerID, msg, now, s.maxAttempts())
		})
	})
}

// releaseOfflineRunners moves the work of runners offline for longer than the grace period (KIN-118): the steps
// whose lease they lost fail and are retried elsewhere, the review loops pinned to them start over on another runner
// (continuing from the published branch head, KIN-106). Each released attempt gets an execution.cancel(stale_fence),
// delivered from the command log if the runner reconnects; its old token is stale, so it never runs twice.
func (s *Service) releaseOfflineRunners(ctx context.Context) error {
	if s.Presence == nil {
		return nil
	}
	ids, err := s.Repo.RunnersWithWork(ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	offline, err := s.Presence.Offline(ctx, ids)
	if err != nil {
		return fmt.Errorf("runner presence: %w", err)
	}
	grace := s.offlineRunnerGrace()
	msg := fmt.Sprintf("runner offline for more than %s: the step moves to another runner", graceText(grace))
	var errs []error
	for _, id := range ids {
		since, ok := offline[id]
		if !ok || s.now().Sub(since) < grace {
			continue
		}
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			// Look again inside the transaction: a runner that reconnected meanwhile keeps its work.
			again, err := s.Presence.Offline(ctx, []string{id})
			if err != nil {
				return fmt.Errorf("runner presence: %w", err)
			}
			if since, ok := again[id]; !ok || s.now().Sub(since) < grace {
				return nil
			}
			return s.releaseRunner(ctx, id, CancelReasonStale, func(e *domain.Execution, now time.Time) []domain.Released {
				return e.ReleaseOfflineRunner(id, msg, now, s.maxAttempts())
			})
		})
		if err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, fmt.Errorf("releasing offline runner %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// graceText is the grace period in the attempt's error: whole minutes as "10 min", anything else as a duration.
func graceText(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		return fmt.Sprintf("%d min", int(d/time.Minute))
	}
	return d.String()
}

// releaseRunner applies release to every running execution the runner holds a step of or is pinned in, and queues
// an execution.cancel with cancelReason ("" none) for each released attempt, all in one transaction.
func (s *Service) releaseRunner(ctx context.Context, runnerID, cancelReason string,
	release func(e *domain.Execution, now time.Time) []domain.Released) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ids, err := s.Repo.ExecutionsHeldBy(ctx, runnerID)
		if err != nil {
			return err
		}
		// A step pinned to the runner but not held by it (a CI fix round waiting for it) starts over elsewhere too
		// (KIN-106: from its published branch head).
		pinned, err := s.Repo.ExecutionsPinnedTo(ctx, runnerID)
		if err != nil {
			return err
		}
		ids = append(ids, pinned...)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		for _, id := range ids {
			var released []domain.Released
			err := s.updateExecutionByID(ctx, id, func(ctx context.Context, e *domain.Execution, now time.Time) error {
				waiting := waitingDecisions(e)
				released = release(e, now)
				return s.decisionsLost(ctx, waiting, e, DecisionRunnerLost, now) // KIN-480
			})
			if err != nil {
				return fmt.Errorf("releasing execution %s: %w", id, err)
			}
			if s.Dispatcher == nil || cancelReason == "" {
				continue
			}
			for _, r := range released {
				if err := s.Dispatcher.Cancel(ctx, runnerID, r.StepID, r.Fence, cancelReason); err != nil {
					return fmt.Errorf("queueing the cancel of step %s: %w", r.StepID, err)
				}
			}
		}
		return nil
	})
}

// cancelReleased asks runners to stop the processes of steps the change cancelled (an execution that failed or
// was cancelled cancels its other steps).
func (s *Service) cancelReleased(ctx context.Context, before, after *domain.Execution) error {
	if s.Dispatcher == nil {
		return nil
	}
	for _, b := range before.Steps {
		a := after.Step(b.ID)
		if !b.Holding() || a == nil || a.State != domain.StepCancelled {
			continue
		}
		if err := s.Dispatcher.Cancel(ctx, b.RunnerID, b.ID, b.Fence, CancelReasonCancelled); err != nil {
			return fmt.Errorf("queueing the cancel of step %s: %w", b.Key, err)
		}
	}
	return nil
}

// RevokeBypass takes the AI CLI's permission bypass from the project's attempts that no longer may have it (KIN-479:
// the Owner switched it off, paused the project or held a task): each held step whose claim carries it is asked about
// anew and, refused, taken from its runner — claimed ones return to READY, running ones are cancelled without using the
// retry budget — and the runner gets an execution.cancel (bypass_revoked) in the same transaction. The next pass
// assigns them again without the bypass. It joins the caller's transaction.
func (s *Service) RevokeBypass(ctx context.Context, projectID string) error {
	if s.Permissions == nil {
		return nil
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ids, err := s.Repo.RunningExecutions(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			var released []domain.AgentReleased
			err := s.updateExecutionByID(ctx, id, func(ctx context.Context, e *domain.Execution, now time.Time) error {
				if !slices.ContainsFunc(e.Steps, func(st domain.Step) bool { return st.Bypass && st.Holding() }) {
					return nil
				}
				t, err := s.Repo.Task(ctx, e.TaskID)
				if err != nil || t.ProjectID != projectID {
					return err
				}
				rev, err := s.Repo.Revision(ctx, t.ID, e.PlanRevision)
				if err != nil {
					return err
				}
				plan := rev.Plan()
				for _, ps := range plan.Steps {
					st := e.StepByKey(ps.Key)
					if st == nil || !st.Bypass || !st.Holding() {
						continue
					}
					on, err := s.Permissions.MayBypassPermissions(ctx, t.ID, append([]string{ps.Repository}, plan.ReadsOf(ps)...))
					if err != nil {
						return fmt.Errorf("permission bypass of %s: %w", ps.Repository, err)
					}
					if on {
						continue
					}
					if r, ok := e.TakeBypass(st.ID, "the Owner switched the AI CLI's permission bypass off", now); ok {
						released = append(released, r)
					}
				}
				return nil
			})
			if err != nil {
				return fmt.Errorf("revoking the permission bypass in execution %s: %w", id, err)
			}
			for _, r := range released {
				if err := s.Dispatcher.Cancel(ctx, r.RunnerID, r.StepID, r.Fence, CancelReasonBypassRevoked); err != nil {
					return fmt.Errorf("queueing the cancel of step %s: %w", r.StepID, err)
				}
			}
		}
		return nil
	})
}

// StopAgent is the Owner's emergency stop of an AI CLI (KIN-33): every attempt running (or claimed) with it is taken
// away at once — claimed steps return to READY, running or unknown attempts are cancelled without using the retry
// budget and their steps WAIT for an agent — and each runner gets an execution.cancel (agent_stopped) in the same
// transaction. The steps are routed again by the next pass. It joins the caller's transaction (the routing context
// disables the CLI globally in the same one) and returns the number of attempts stopped.
func (s *Service) StopAgent(ctx context.Context, agent string) (int, error) {
	n := 0
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		stopped, err := s.releaseReports(ctx, CancelReasonAgentStopped, func(r domain.Report) bool { return r.Agent == agent })
		if err != nil {
			return err
		}
		n += stopped
		ids, err := s.Repo.RunningExecutions(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			var released []domain.AgentReleased
			err := s.updateExecutionByID(ctx, id, func(_ context.Context, e *domain.Execution, now time.Time) error {
				released = e.ReleaseAgent(agent, "AI CLI "+agent+" stopped by the Owner (emergency stop)", now)
				return nil
			})
			if err != nil {
				return fmt.Errorf("stopping %s in execution %s: %w", agent, id, err)
			}
			n += len(released)
			if s.Dispatcher == nil {
				continue
			}
			for _, r := range released {
				if err := s.Dispatcher.Cancel(ctx, r.RunnerID, r.StepID, r.Fence, CancelReasonAgentStopped); err != nil {
					return fmt.Errorf("queueing the cancel of step %s: %w", r.StepID, err)
				}
			}
		}
		return nil
	})
	return n, err
}
