package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Task blockers (KIN-244, RFC KB KIN-A-34 §4): what holds each workflow task, derived from the records that hold it
// (approvals, waiting steps, planning runs, the change set, a failed run). Nothing is stored for it but
// tasks.blocked_at. The tracker context adds the cards' own blockers (links, a blocked column) and says who acts.

// BlockerKind is what holds a task.
type BlockerKind string

const (
	BlockerApprovalPlan         BlockerKind = "approval_plan"          // the plan revision waits for the Owner's approval
	BlockerDecision             BlockerKind = "decision"               // a step's agent asked the Owner a question (KIN-480)
	BlockerApprovalScope        BlockerKind = "approval_scope"         // a step changed files beyond its approved scope
	BlockerApprovalMerge        BlockerKind = "approval_merge"         // the merge into the integration branch waits for the Owner
	BlockerCIFailing            BlockerKind = "ci_failing"             // CI still fails after the last CI fix round
	BlockerCINoChecks           BlockerKind = "ci_no_checks"           // the repository has no CI: nothing is merged without it
	BlockerMergeFailed          BlockerKind = "merge_failed"           // GitHub refused the merge
	BlockerPRFailed             BlockerKind = "pr_failed"              // the pull request could not be opened
	BlockerRunnerOffline        BlockerKind = "runner_offline"         // every runner of the project is offline
	BlockerRunnerDisabled       BlockerKind = "runner_disabled"        // … or disabled
	BlockerPinnedRunnerOffline  BlockerKind = "pinned_runner_offline"  // the runner holding the work branch is offline
	BlockerPinnedRunnerDisabled BlockerKind = "pinned_runner_disabled" // … or disabled or revoked
	BlockerRunnerLost           BlockerKind = "runner_lost"            // the outcome of a running attempt is unknown until its runner reconnects
	BlockerNoRunner             BlockerKind = "no_runner"              // no online runner can do the work (capabilities, CLI, disk)
	BlockerSDKInstallFailed     BlockerKind = "sdk_install_failed"     // a runner could not install an SDK the step needs; the Owner acts
	BlockerRunnersAtLimit       BlockerKind = "runners_at_limit"       // the runners able to do it are busy
	BlockerCLILimit             BlockerKind = "cli_limit"              // the AI CLI's usage limit, or its login (NeedsOwner)
	BlockerAgentUnavailable     BlockerKind = "agent_unavailable"      // no AI CLI is enabled for the role
	BlockerNetwork              BlockerKind = "network"                // the runner's egress; NeedsOwner once it keeps failing
	BlockerPlanningQueued       BlockerKind = "planning_queued"        // the planner run waits for its context or a runner
	BlockerPlanNeeded           BlockerKind = "plan_needed"            // the plan was rejected and nobody plans the task again
	BlockerReviewFindings       BlockerKind = "review_findings"        // the review still requests changes after the last fix round
	BlockerFailed               BlockerKind = "failed"                 // the task failed
)

// AllBlockerKinds lists every kind.
var AllBlockerKinds = []BlockerKind{BlockerApprovalPlan, BlockerApprovalScope, BlockerApprovalMerge, BlockerCIFailing,
	BlockerCINoChecks, BlockerMergeFailed, BlockerPRFailed, BlockerRunnerOffline, BlockerRunnerDisabled,
	BlockerPinnedRunnerOffline, BlockerPinnedRunnerDisabled, BlockerRunnerLost, BlockerNoRunner, BlockerRunnersAtLimit,
	BlockerCLILimit, BlockerAgentUnavailable, BlockerNetwork, BlockerPlanningQueued, BlockerPlanNeeded,
	BlockerReviewFindings, BlockerFailed, BlockerDecision, BlockerSDKInstallFailed}

// TaskBlocker is one thing that holds a task.
type TaskBlocker struct {
	ID         string // stable while the same thing holds the task
	Kind       BlockerKind
	Task       domain.Task
	StepKey    string
	StepTitle  string
	ApprovalID string
	RunnerID   string // the runner that must come back ("" for any)
	Agent      string // the AI CLI waited for
	Since      time.Time
	Detail     string
	RetryAt    *time.Time // when the platform tries again by itself
	// NeedsOwner: a wait that normally ends by itself does not (a logged-out CLI, egress that keeps failing).
	NeedsOwner bool
	// Planned: the task has a plan, so a failed one is retried rather than planned.
	Planned bool
	// MissingTools (no_runner, KIN-405): the tools the step needs that no runner of the project has; LackingRunners are
	// the project's online runners without them, where they can be installed. Tool names come only from the known list.
	MissingTools   []string
	LackingRunners []LackingRunner
	// SDK (sdk_install_failed): what the runner RunnerID could not install and the fixed failure code; names of the
	// platform's closed lists only.
	SDK *BlockerSDK
}

// BlockerSDK is the failed SDK install of a blocker: the SDK ("" when the runner named none of the list), the
// version it was to be ("" when none was chosen) and why (a protocol.SDKInstallCodes value).
type BlockerSDK struct {
	Name    string
	Version string
	Code    string
}

// LackingRunner is an online runner of the project without some of the tools a step needs, with its reported system.
type LackingRunner struct {
	ID      string
	Name    string
	Missing []string
	OS      string
	WSL     bool
}

// BlockedStep is a WAITING step of a running execution, or the FAILED step of a failed task's last run. Its Attempts
// hold only the last one.
type BlockedStep struct {
	TaskID  string
	Started time.Time // its execution's start
	Step    domain.Step
}

// BlockerState is the records the blockers derive from.
type BlockerState struct {
	// Tasks are the projects' ANALYZING, AWAITING_APPROVAL, RUNNING, VERIFYING and BLOCKED tasks, and the FAILED ones
	// whose card is not done or that, without a card, failed at or after failedSince; oldest first.
	Tasks []domain.Task
	Steps []BlockedStep
	// Planning are the active planner runs (kind plan), with only their id, task, kind, state, agent, wait (reason,
	// detail, NotBefore) and CreatedAt: the rest, the context above all, is left empty.
	Planning []domain.PlanningRun
	// Artifacts are the unmerged pull requests of the current run of VERIFYING tasks and tasks BLOCKED on CI.
	Artifacts []domain.GitArtifact
	// Questions are the open decision requests' questions by step id (KIN-568): the agent's text, untrusted.
	Questions map[string]string
}

// BlockerRepository reads BlockerState in a fixed number of queries (none per task).
type BlockerRepository interface {
	BlockerState(ctx context.Context, projectIDs []string, failedSince time.Time) (BlockerState, error)
}

// PendingApproval is an approval the Owner has not decided.
type PendingApproval struct {
	ID          string
	TaskID      string
	Revision    int
	Merge       bool   // into the integration branch; otherwise to execute
	StepID      string // the step that exceeded its scope ("" for a plan)
	RequestedAt time.Time
}

// PendingApprovals is the approvals context's API as the blockers need it.
type PendingApprovals interface {
	PendingApprovals(ctx context.Context, projectIDs []string) ([]PendingApproval, error)
}

// TaskBlockers is the workflow's part of the blockers read model.
type TaskBlockers struct {
	Service   *Service
	Repo      BlockerRepository
	Runners   RunnerDirectory
	Approvals PendingApprovals
}

// Blockers lists what holds the projects' tasks, oldest task first. Trusted: the caller checked that its user sees
// the projects.
func (b *TaskBlockers) Blockers(ctx context.Context, projectIDs []string) ([]TaskBlocker, error) {
	if len(projectIDs) == 0 {
		return nil, nil
	}
	now := b.Service.now()
	st, err := b.Repo.BlockerState(ctx, projectIDs, now.Add(-domain.FailedBlockerAge))
	if err != nil {
		return nil, fmt.Errorf("blockers: %w", err)
	}
	if len(st.Tasks) == 0 {
		return nil, nil
	}
	pending, err := b.Approvals.PendingApprovals(ctx, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("blockers: approvals: %w", err)
	}
	runners, err := b.Runners.QueueRunners(ctx)
	if err != nil {
		return nil, fmt.Errorf("blockers: runners: %w", err)
	}
	held, err := b.Service.heldSlots(ctx)
	if err != nil {
		return nil, fmt.Errorf("blockers: runner load: %w", err)
	}
	s := blockerScan{now: now, held: held, steps: map[string][]BlockedStep{}, planning: map[string]domain.PlanningRun{},
		artifacts: map[string][]domain.GitArtifact{}, approvals: map[string][]PendingApproval{}, questions: st.Questions,
		queues: replay{s: b.Service, now: now, runners: runners, byID: map[string]QueueRunner{}}}
	for _, r := range runners {
		s.queues.byID[r.ID] = r
	}
	for _, x := range st.Steps {
		s.steps[x.TaskID] = append(s.steps[x.TaskID], x)
	}
	for _, r := range st.Planning {
		s.planning[r.TaskID] = r
	}
	for _, a := range st.Artifacts {
		s.artifacts[a.TaskID] = append(s.artifacts[a.TaskID], a)
	}
	for _, a := range pending {
		s.approvals[a.TaskID] = append(s.approvals[a.TaskID], a)
	}
	var out []TaskBlocker
	for _, t := range st.Tasks {
		if t.State == domain.TaskBlocked && t.BlockedAt.IsZero() {
			t.BlockedAt = t.UpdatedAt
		}
		seen := map[string]bool{}
		for _, x := range s.task(t) {
			x.Task, x.Planned = t, t.PlanRevision > 0
			x.ID = string(x.Kind) + "/" + t.ID
			if at := x.ApprovalID + x.RunnerID; at != "" {
				x.ID += "/" + at
			}
			if !seen[x.ID] { // several steps held by the same thing are one blocker
				seen[x.ID] = true
				out = append(out, x)
			}
		}
	}
	return out, nil
}

// blockerScan indexes one BlockerState by task.
type blockerScan struct {
	now       time.Time
	held      map[string]int // steps each runner holds
	queues    replay         // only its runner classification (classify)
	steps     map[string][]BlockedStep
	planning  map[string]domain.PlanningRun
	artifacts map[string][]domain.GitArtifact
	approvals map[string][]PendingApproval
	questions map[string]string // by step id
}

func (s *blockerScan) task(t domain.Task) []TaskBlocker {
	if run, ok := s.planning[t.ID]; ok && (t.State == domain.TaskAnalyzing || t.State == domain.TaskBlocked &&
		t.BlockedFrom == domain.TaskAnalyzing) {
		return s.planningRun(t, run)
	}
	switch t.State {
	case domain.TaskAnalyzing:
		return []TaskBlocker{{Kind: BlockerPlanNeeded, Since: t.UpdatedAt}}
	case domain.TaskAwaitingApproval:
		x := TaskBlocker{Kind: BlockerApprovalPlan, Since: t.UpdatedAt}
		if a, ok := s.approval(t, func(a PendingApproval) bool { return !a.Merge && a.StepID == "" }); ok {
			x.ApprovalID, x.Since = a.ID, a.RequestedAt
		}
		return []TaskBlocker{x}
	case domain.TaskVerifying:
		return s.verifying(t)
	case domain.TaskFailed:
		for _, x := range s.steps[t.ID] {
			if x.Step.ReviewRejected() {
				return []TaskBlocker{{Kind: BlockerReviewFindings, StepKey: x.Step.Key, StepTitle: x.Step.Title,
					Since: t.UpdatedAt, Detail: t.Reason.Detail}}
			}
		}
		return []TaskBlocker{{Kind: BlockerFailed, Since: t.UpdatedAt, Detail: t.Reason.Detail}}
	case domain.TaskBlocked:
		if t.BlockReason == domain.WaitCI {
			return s.ci(t)
		}
	case domain.TaskRunning:
	default:
		return nil
	}
	var out []TaskBlocker
	for _, x := range s.steps[t.ID] {
		out = append(out, s.step(t, x))
	}
	if len(out) == 0 && t.State == domain.TaskBlocked { // the step moved on between the reads
		x := s.wait(t, t.Reason, "")
		x.Since = t.BlockedAt
		out = append(out, x)
	}
	return out
}

// approval is the task's pending approval of its current plan revision that ok accepts.
func (s *blockerScan) approval(t domain.Task, ok func(PendingApproval) bool) (PendingApproval, bool) {
	for _, a := range s.approvals[t.ID] {
		if a.Revision == t.PlanRevision && ok(a) {
			return a, true
		}
	}
	return PendingApproval{}, false
}

// verifying: CI running on an open pull request is progress, not a blocker.
func (s *blockerScan) verifying(t domain.Task) []TaskBlocker {
	var out []TaskBlocker
	if a, ok := s.approval(t, func(a PendingApproval) bool { return a.Merge }); ok {
		// The approval is requested with the plan; it holds the task only once the work is ready to merge.
		since := a.RequestedAt
		if t.UpdatedAt.After(since) {
			since = t.UpdatedAt
		}
		out = append(out, TaskBlocker{Kind: BlockerApprovalMerge, ApprovalID: a.ID, Since: since})
	}
	for _, a := range s.artifacts[t.ID] {
		if a.State == domain.ArtifactFailed {
			out = append(out, TaskBlocker{Kind: BlockerPRFailed, Since: a.UpdatedAt, Detail: a.Error})
			break
		}
	}
	return out
}

// ci says why a task is BLOCKED on CI, from its unmerged pull requests.
func (s *blockerScan) ci(t domain.Task) []TaskBlocker {
	kind := BlockerCIFailing
	for _, a := range s.artifacts[t.ID] {
		switch {
		case a.Merge == domain.MergeFailed:
			kind = BlockerMergeFailed
		case a.State == domain.ArtifactFailed:
			kind = BlockerPRFailed
		case a.CI == domain.CIFailed && a.CIHeadSHA == a.HeadSHA:
			kind = BlockerCIFailing
		case a.NoChecksOnHead():
			kind = BlockerCINoChecks
		default:
			continue // merged next, or its CI runs
		}
		break
	}
	return []TaskBlocker{{Kind: kind, Since: t.BlockedAt, Detail: t.Reason.Detail}}
}

// planningRun: a wait that needs someone, or has a date, is that blocker; everything else is the planner's queue.
func (s *blockerScan) planningRun(t domain.Task, run domain.PlanningRun) []TaskBlocker {
	since := run.CreatedAt
	if !t.BlockedAt.IsZero() {
		since = t.BlockedAt
	}
	switch run.State {
	case domain.PlanningRunning:
		return nil
	case domain.PlanningQueued:
		if run.WaitReason == "" {
			break
		}
		x := s.wait(t, domain.Reason{Code: run.WaitReason, Detail: run.WaitDetail}, "")
		if x.Kind == BlockerRunnersAtLimit {
			break
		}
		x.Since, x.RetryAt = since, run.NotBefore
		if x.Agent = run.Agent; x.NeedsOwner {
			x.RetryAt = nil
		}
		return []TaskBlocker{x}
	}
	return []TaskBlocker{{Kind: BlockerPlanningQueued, Since: since, Detail: run.WaitDetail}}
}

// step is what a WAITING step waits for.
func (s *blockerScan) step(t domain.Task, b BlockedStep) TaskBlocker {
	st := &b.Step
	if st.AttemptUnknown() {
		x := TaskBlocker{Kind: BlockerRunnerLost, StepKey: st.Key, StepTitle: st.Title, RunnerID: st.RunnerID,
			Since: waitingSince(st, b.Started), Detail: DetailRunnerLost}
		if !t.BlockedAt.IsZero() {
			x.Since = t.BlockedAt
		}
		return x
	}
	reason := domain.Reason{Code: st.WaitReason, Detail: st.Reason}
	since := waitingSince(st, b.Started)
	if t.State == domain.TaskBlocked && t.BlockReason == st.WaitReason {
		reason, since = t.Reason, t.BlockedAt // the scheduler keeps the detail with the task
	}
	x := s.wait(t, reason, st.PinnedRunner)
	x.StepKey, x.StepTitle, x.Since = st.Key, st.Title, since
	switch x.Kind {
	case BlockerDecision:
		x.Detail = questionLine(s.questions[st.ID])
	case BlockerApprovalScope:
		if a, ok := s.approval(t, func(a PendingApproval) bool { return a.StepID == st.ID }); ok {
			x.ApprovalID, x.Since = a.ID, a.RequestedAt
		}
	case BlockerCLILimit:
		x.Agent = st.Agent
		if !x.NeedsOwner {
			x.RetryAt = st.WaitUntil
		}
	case BlockerNetwork:
		x.NeedsOwner, x.RetryAt = st.NetworkHolds >= domain.NetworkAlertAfter, st.NetworkRetryAt()
	}
	return x
}

// wait maps a wait reason onto a blocker, looking at the runners (as the agent queues do) for a runner wait.
func (s *blockerScan) wait(t domain.Task, reason domain.Reason, pinned string) TaskBlocker {
	if f, ok := domain.SDKFailureFrom(reason); ok {
		// Read back through the closed lists: a detail is text, and only known names leave this function.
		c := SDKInstallFailure{SDK: f.SDK, Version: f.Version, Code: f.Code}.checked()
		return TaskBlocker{Kind: BlockerSDKInstallFailed, Detail: reason.Detail, NeedsOwner: true, RunnerID: f.RunnerID,
			SDK: &BlockerSDK{Name: c.SDK, Version: c.Version, Code: c.Code}}
	}
	w, detail := s.queues.classify(reason, t.ProjectID, pinned)
	if w == WaitNoCompatibleRunner && detail == "" && s.atLimit(t.ProjectID, pinned) {
		// The scheduler explains a step's runner wait only with a BLOCKED task. This task runs other steps, so its
		// runners can do the work: a full one explains the wait.
		w = WaitRunnersBusy
	}
	x := TaskBlocker{Detail: detail, NeedsOwner: reason.NeedsOwner()}
	switch w {
	case WaitForApproval:
		x.Kind = BlockerApprovalScope
	case WaitForCI:
		x.Kind = BlockerCIFailing
	case WaitForDecision:
		x.Kind, x.NeedsOwner = BlockerDecision, true
	case WaitRunnersBusy, WaitPinnedRunnerBusy:
		x.Kind = BlockerRunnersAtLimit
	case WaitRunnerOffline:
		x.Kind = BlockerRunnerOffline
	case WaitRunnerDisabled:
		x.Kind = BlockerRunnerDisabled
	case WaitPinnedRunnerOffline:
		x.Kind, x.RunnerID = BlockerPinnedRunnerOffline, pinned
	case WaitPinnedRunnerDisabled:
		x.Kind, x.RunnerID = BlockerPinnedRunnerDisabled, pinned
	case WaitNoAgent:
		x.Kind = BlockerAgentUnavailable
	case WaitCLILimit:
		x.Kind = BlockerCLILimit
	case WaitNetwork:
		x.Kind = BlockerNetwork
	default:
		x.Kind = BlockerNoRunner
		tools, runner := domain.ToolsMissingFrom(reason)
		if x.MissingTools = protocol.KnownStepCapabilities(tools); len(x.MissingTools) == 0 {
			x.MissingTools = nil
			break
		}
		x.LackingRunners = s.lacking(t.ProjectID, x.MissingTools)
		if runner != "" { // a pinned step: only its runner can take it (KIN-405 review)
			x.RunnerID = runner
			x.LackingRunners = slices.DeleteFunc(x.LackingRunners, func(r LackingRunner) bool { return r.ID != runner })
		}
	}
	return x
}

// maxQuestionLine bounds the question a blocker carries, in characters.
const maxQuestionLine = 200

// questionLine is the agent's question as one bounded line without control and format (bidi) characters.
func questionLine(q string) string {
	q = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.In(r, unicode.Cc, unicode.Cf):
			return -1
		}
		return r
	}, q)
	q = strings.Join(strings.Fields(q), " ")
	if r := []rune(q); len(r) > maxQuestionLine {
		return string(r[:maxQuestionLine-1]) + "…"
	}
	return q
}

// lacking lists the project's online runners without some of tools, in the directory's order.
func (s *blockerScan) lacking(projectID string, tools []string) []LackingRunner {
	var out []LackingRunner
	for _, r := range s.queues.runners {
		if r.Availability != RunnerOnline || !slices.Contains(r.ProjectIDs, projectID) {
			continue
		}
		missing := slices.DeleteFunc(slices.Clone(tools), func(tool string) bool { return slices.Contains(r.Tools, tool) })
		if len(missing) > 0 {
			out = append(out, LackingRunner{ID: r.ID, Name: r.Name, Missing: missing, OS: r.OS, WSL: r.WSL})
		}
	}
	return out
}

// atLimit reports an online runner of the project (the pinned one only, when pinned) that holds as many steps as it
// may run.
func (s *blockerScan) atLimit(projectID, pinned string) bool {
	return slices.ContainsFunc(s.queues.runners, func(r QueueRunner) bool {
		return r.Availability == RunnerOnline && slices.Contains(r.ProjectIDs, projectID) &&
			(pinned == "" || r.ID == pinned) && r.MaxParallel > 0 && s.held[r.ID] >= r.MaxParallel
	})
}
