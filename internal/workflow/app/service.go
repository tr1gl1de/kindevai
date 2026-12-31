// Package app holds the workflow use cases: tasks move through their FSM, planners submit immutable plan
// revisions, and runners claim, start, renew, complete or fail execution steps under a lease and fencing token
// (KIN-A-14, KIN-A-15). Every use case is one transaction over whole aggregates.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Defaults from the KIN-21 decisions (KIN-A-14 "Durable execution").
const (
	// DefaultLeaseTTL: a claim or run lease; the runner renews it with every heartbeat.
	DefaultLeaseTTL = 60 * time.Second
	// DefaultMaxAttempts: one retry after a confirmed failure (KIN-23 decision).
	DefaultMaxAttempts = 2
	// DefaultOfflineRunnerGrace: how long a runner may stay offline (no live session or no heartbeat) before the
	// steps it holds or is pinned to move to another runner (KIN-118). Long enough for a runner restart, an upgrade
	// or a short network or laptop-sleep outage (its leases already expired after 60 s, so nothing runs twice), short
	// enough that a review or CI fix round does not stall for long.
	DefaultOfflineRunnerGrace = 10 * time.Minute
)

// ErrDuplicateIssue: the project already has a task for this YouTrack issue.
var ErrDuplicateIssue = errors.New("task for this YouTrack issue already exists")

// Repository stores the workflow aggregates. Every method runs on the caller's transaction (db.Conn). Save
// methods compare Version with the stored one (domain.ErrConflict when it changed) and increment it.
type Repository interface {
	CreateTask(ctx context.Context, t *domain.Task) error // ErrDuplicateIssue; domain.ErrNotFound for an unknown project
	Task(ctx context.Context, id string) (domain.Task, error)
	TaskByIssue(ctx context.Context, projectID, youtrackIssue string) (domain.Task, error) // domain.ErrNotFound
	// TaskByRequestKey finds the task a creator's submission made in the project (KIN-397); domain.ErrNotFound.
	TaskByRequestKey(ctx context.Context, projectID, createdBy, key string) (domain.Task, error)
	// ForgetRequestKey lets go of the key of the task's submission (past its window).
	ForgetRequestKey(ctx context.Context, taskID string) error
	// TaskDescription is what the person asked for (KIN-368); Task leaves it out.
	TaskDescription(ctx context.Context, id string) (string, error)
	// TaskByLocalIssue loads a local card's task (KIN-242); domain.ErrNotFound when it has none.
	TaskByLocalIssue(ctx context.Context, issueID string) (domain.Task, error)
	// UnlinkLocalIssue lets a finished task go of its card, so a new task can take the card.
	UnlinkLocalIssue(ctx context.Context, taskID string) error
	// ReleaseIssue lets a finished task go of its YouTrack issue, so a new task can take the issue (KIN-379).
	ReleaseIssue(ctx context.Context, taskID string) error
	SaveTask(ctx context.Context, t *domain.Task) error

	CreateRevision(ctx context.Context, r domain.PlanRevision) error // revisions are never updated
	Revision(ctx context.Context, taskID string, number int) (domain.PlanRevision, error)

	CreateExecution(ctx context.Context, e *domain.Execution) error // domain.ErrConflict if the task has a running one
	Execution(ctx context.Context, id string) (domain.Execution, error)
	ExecutionByStep(ctx context.Context, stepID string) (domain.Execution, error)
	RunningExecution(ctx context.Context, taskID string) (domain.Execution, error)
	SaveExecution(ctx context.Context, e *domain.Execution) error
	// ExpiredLeaseExecutions lists running executions with a step lease that ran out at now.
	ExpiredLeaseExecutions(ctx context.Context, now time.Time) ([]string, error)
	RunningExecutions(ctx context.Context) ([]string, error)
	// ExecutionQueue and ReadyQueue list the running executions and the READY tasks, oldest first, with their card's
	// priority (KIN-251): what Schedule puts in the start order.
	ExecutionQueue(ctx context.Context) ([]StartEntry, error)
	ReadyQueue(ctx context.Context) ([]StartEntry, error)
	// SetTaskPaused sets or clears the pause of a task (KIN-533) and reports whether that changed it; by is the user.
	SetTaskPaused(ctx context.Context, taskID string, paused bool, by string, at time.Time) (bool, error)
	// TaskPaused reports the pause of one task; PausedTasks lists the ids of every paused one.
	TaskPaused(ctx context.Context, taskID string) (bool, error)
	// SetTaskPin pins the task at at (pinned) or unpins it, and reports whether that changed it (KIN-538); TaskPinned
	// reads it. SetTaskRaise stores the arrival time the start order uses for the task instead of its own.
	SetTaskPin(ctx context.Context, taskID string, pinned bool, at time.Time) (bool, error)
	TaskPinned(ctx context.Context, taskID string) (bool, error)
	SetTaskRaise(ctx context.Context, taskID string, since time.Time) error
	PausedTasks(ctx context.Context) (map[string]bool, error)
	TasksInState(ctx context.Context, s domain.TaskState) ([]string, error)
	// ExecutionsHeldBy lists running executions with a step whose claim or unknown attempt is the runner's.
	ExecutionsHeldBy(ctx context.Context, runnerID string) ([]string, error)
	// ExecutionsPinnedTo lists running executions with a step pinned to the runner (its review loop's branch lives
	// there), held or not (KIN-106).
	ExecutionsPinnedTo(ctx context.Context, runnerID string) ([]string, error)
	// RunnersWithWork lists the runners that hold a step of a running execution (CLAIMED, RUNNING or an unknown
	// attempt) or that an unfinished step of one is pinned to (KIN-118).
	RunnersWithWork(ctx context.Context) ([]string, error)
	// HeldSteps counts, per runner id, the steps of running executions the runner holds (Step.Holding: CLAIMED,
	// RUNNING or an unknown attempt) — the scheduler's load measure (KIN-65).
	HeldSteps(ctx context.Context) (map[string]int, error)
	// RecentFailures counts, per runner id, the attempts that FAILED or were lost (UNKNOWN) since (KIN-76).
	RecentFailures(ctx context.Context, since time.Time) (map[string]int, error)
	ListTasks(ctx context.Context, f TaskFilter, limit int) ([]domain.Task, error) // newest first
	// TaskStandings and TaskCounts read the projects' tasks in states, without their texts (KIN-627).
	TaskStandings(ctx context.Context, projectIDs []string, states []domain.TaskState) ([]TaskStanding, error)
	TaskCounts(ctx context.Context, projectIDs []string, states []domain.TaskState) (map[domain.TaskState]int, error)
	LatestExecution(ctx context.Context, taskID string) (domain.Execution, error) // domain.ErrNotFound
	// AgentTimes returns the agent time (KIN-25: attempts' work periods and plan discussion answers) of the tasks
	// ids and the sum over every task f selects, a running period counting up to now. It reads a per-task aggregate,
	// not every attempt (KIN-75).
	AgentTimes(ctx context.Context, f TaskFilter, ids []string, now time.Time) (map[string]domain.AgentTime, domain.AgentTime, error)
	// ExecutionSpans returns, per task, when its first execution started and its last one ended.
	ExecutionSpans(ctx context.Context, taskIDs []string) (map[string]ExecutionSpan, error)
}

// TxRunner runs fn in one database transaction; repositories called with fn's ctx join it.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Projects is the projects context's API as the workflow needs it.
type Projects interface {
	// Repositories lists the repositories of the project a plan may use; domain.ErrNotFound for an unknown project.
	Repositories(ctx context.Context, projectID string) ([]string, error)
}

// RepositoryCatalog tells what the project's repositories are (KIN-325), in the order of Projects.Repositories.
type RepositoryCatalog interface {
	RepositoryInfo(ctx context.Context, projectID string) ([]domain.RepositoryInfo, error)
}

// ReadAccess is the Owner's switch that lets the project's agents read its other repositories (KIN-329).
type ReadAccess interface {
	ReadAccessOf(ctx context.Context, projectID string) (bool, error)
}

// mayRead reports whether an attempt on runner c gets copies of the project's other repositories: the switch is on and the
// runner's agent can make them. The switch is checked again when the credentials are issued.
func (s *Service) mayRead(ctx context.Context, projectID string, c Candidate) (bool, error) {
	if s.ReadAccess == nil || !c.ReadsOthers {
		return false, nil
	}
	on, err := s.ReadAccess.ReadAccessOf(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("reading access of project %s: %w", projectID, err)
	}
	return on, nil
}

// repositories are the project's repositories with what is known of them: their names alone without a catalog.
func (s *Service) repositories(ctx context.Context, projectID string) ([]domain.RepositoryInfo, error) {
	if s.Catalog != nil {
		return s.Catalog.RepositoryInfo(ctx, projectID)
	}
	names, err := s.Projects.Repositories(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.RepositoryInfo, 0, len(names))
	for _, n := range names {
		out = append(out, domain.RepositoryInfo{Name: n})
	}
	return out, nil
}

// chosenRepository checks the repository a person chose for a task of the project; "" stays "".
func (s *Service) chosenRepository(ctx context.Context, projectID, name string) (string, error) {
	names, err := s.Projects.Repositories(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("project %s: %w", projectID, err)
	}
	if name == "" {
		return "", nil
	}
	i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
	if i < 0 {
		return "", &domain.ValidationError{Field: "repository", Code: "repository_not_in_project"}
	}
	return names[i], nil
}

// ProjectRepositories lists the repositories of a project p may see, to choose one for a task.
func (s *Service) ProjectRepositories(ctx context.Context, p auth.Principal, projectID string) ([]domain.RepositoryInfo, error) {
	v, err := s.visible(ctx, p)
	if err != nil {
		return nil, err
	}
	if _, ok := v[projectID]; !ok {
		return nil, domain.ErrNotFound
	}
	return s.repositories(ctx, projectID)
}

// RiskPolicy is the deterministic Policy Evaluator (approvals context, KIN-24). The planner's proposed risk is
// never trusted on its own: the effective risk of a revision always comes from here, and a result below the
// proposal is refused.
type RiskPolicy interface {
	EffectiveRisk(ctx context.Context, projectID string, plan domain.Plan) (domain.Risk, error)
}

// Events receives workflow domain events inside the use case's transaction; an error rolls the use case back.
// The approvals context requests approvals for a new revision and retires those of older revisions or of a
// closed task.
type Events interface {
	PlanAccepted(ctx context.Context, t domain.Task, rev domain.PlanRevision) error
	TaskClosed(ctx context.Context, t domain.Task) error // CANCELLED or FAILED
	// TaskVerifying: the task entered VERIFYING on its current plan revision; a pending integrate_dev approval of it
	// is now actionable and its Owner is notified (KIN-106).
	TaskVerifying(ctx context.Context, t domain.Task) error
}

// StartDecision is the approvals context's answer to "may this plan run now" (KIN-291).
type StartDecision string

// Start decisions.
const (
	StartAllowed       StartDecision = "allowed"
	StartNeedsApproval StartDecision = "needs_approval" // the Owner has been asked
	StartPaused        StartDecision = "paused"         // the project's automatic starts are paused
)

// StartGate is the approvals context's say over a plan running, each call in the use case's transaction. It is asked
// when a plan is accepted and again when the task starts, so a tighter setting reaches a task that is READY already.
type StartGate interface {
	// PlanNeedsOwner reports whether the revision waits for the Owner's approval.
	PlanNeedsOwner(ctx context.Context, t domain.Task, rev domain.PlanRevision) (bool, error)
	// RequestStart makes sure the Owner is asked.
	RequestStart(ctx context.Context, t domain.Task, rev domain.PlanRevision) error
	AuthorizeStart(ctx context.Context, t domain.Task, rev domain.PlanRevision) (StartDecision, error)
	// TaskStarted is told who starts, re-plans or retries the task or writes in its plan chat, before that has any effect
	// (KIN-384): the Owner decides the start and the merge of a member's task.
	TaskStarted(ctx context.Context, t domain.Task, userID string) error
}

// ErrStartHeld: the task did not start; it waits for the Owner's approval or for the project's pause to end.
var ErrStartHeld = errors.New("the task may not start now")

// TaskNotifier is told, inside the use case's transaction, about a task's lifecycle event (KIN-62, KIN-144): it
// finished (COMPLETED or FAILED; a cancellation is someone's own decision and is not announced), its pull request
// was opened or merged, it needs input or got blocked, or the agent returned files. It runs once per change, so the
// notification (an outbox message) commits or rolls back with the task.
type TaskNotifier interface {
	TaskEvent(ctx context.Context, t domain.Task, e TaskEvent) error
}

// Service implements the workflow use cases.
type Service struct {
	Repo     Repository
	Projects Projects
	Policy   RiskPolicy   // required for SubmitPlan
	Events   Events       // optional
	Starts   StartGate    // agent autonomy (KIN-291); nil: L2/L3 plans wait for the Owner, READY tasks start
	Notifier TaskNotifier // optional: task lifecycle notifications (KIN-62, KIN-144)
	Chat     ChatPoster   // optional: the project chat's finish summaries (KIN-541); assign only a non-nil adapter (a typed nil panics)
	// Viewers remembers who has a task's plan discussion open (KIN-144): an AI answer is announced only to the
	// participants who are not on the page. nil: everyone is away.
	Viewers    *Viewers
	Runners    RunnerPool  // required for Schedule
	Agents     AgentRouter // AI CLI routing (KIN-33); nil: steps are not routed (every attempt runs the mock agent)
	Dispatcher Dispatcher  // runner commands; required for Schedule, optional otherwise
	// EgressGroups (KIN-653) names the strict network profile of a project's runs on a runner ("" for an open one), so a
	// run over several projects never mixes two; nil: none is strict.
	EgressGroups func(ctx context.Context) (func(runnerID, projectID, agent string) string, error)
	Access       Access     // project visibility for the task API (KIN-23)
	Outbox       Outbox     // alert hooks (KIN-60); nil: none
	CLILimits    CLILimits  // KIN-79: a CLI that hit its limit (KIN-33 routing cool-downs); nil: none
	Log          AttemptLog // attempt events for the task API (KIN-25); optional
	// Thinking is the live thinking of running attempts (KIN-371); nil: switched off.
	Thinking LiveThinking
	// Answers is the task chat's answers while they are written (KIN-420); nil: not shown.
	Answers LiveAnswers
	// Tools reads the agent's tool calls of an attempt for the chats (KIN-497); nil: not shown.
	Tools ToolLog
	// ToolCache keeps finished attempts' tool calls (KIN-497); nil: they are read every time.
	ToolCache *ToolCache
	// TrackerActionsSeen receives the tracker actions an attempt's agent asked for (KIN-477, the integrations context),
	// with the step's task, project and repository as the Control Plane knows them; nil: not taken.
	TrackerActionsSeen func(ctx context.Context, run TrackerRun, raw []byte) error
	// TrackerOutcomes reads what became of the task's tracker actions, oldest first (KIN-487, the integrations context):
	// the task page lists them and the implementer's prompt tells the rejected ones; nil: none are shown or told.
	TrackerOutcomes func(ctx context.Context, taskID string) ([]domain.TrackerOutcome, error)
	// Logger gets the use cases' warnings that are no error of the caller (KIN-487); nil: none are logged.
	Logger *slog.Logger
	// Decisions stores the agents' decision requests (KIN-480); nil: an agent that asks fails its step with the reason.
	// DecisionTTL is how long a request waits for the owner (domain.DefaultDecisionTTL when zero).
	Decisions   DecisionRepository
	DecisionTTL time.Duration
	// DecisionNotices is told when a request that waited for the owner closes (KIN-498: its Telegram messages lose
	// their option buttons and say how it ended); nil: not told.
	DecisionNotices DecisionNotifier
	Tx              TxRunner
	Now             func() time.Time
	NewID           func() string
	LeaseTTL        time.Duration // DefaultLeaseTTL when zero
	MaxAttempts     int           // DefaultMaxAttempts when zero
	// MockReviewLoop runs mock plans through the review loop (implement → review → publish, all by the mock agent);
	// set only in demo mode, where the in-process demo runner plays them (KIN-169).
	MockReviewLoop bool
	// StartAllReady starts every READY task in a pass, without wave planning (KIN-536); only the demo seed's fixtures.
	StartAllReady bool
	// SlotCeiling is the platform's highest parallel-step limit of a runner (KIN-537); an unlimited runner counts as
	// this many slots. 0: DefaultSlotCeiling.
	SlotCeiling int
	// Touches caches what plan revisions touch for the start decision (KIN-536); nil: read on every pass.
	Touches *TouchCache
	// DemoPlanner answers "Plan with AI" (StartPlanning) with the mock planner's happy path, which the in-process demo
	// runner plays to the merge; set only in demo mode (KIN-184), where no AI planner can run.
	DemoPlanner bool
	// Presence tells which runners are offline and since when (KIN-118); nil: an offline runner keeps its steps
	// until the Owner disables or revokes it. OfflineRunnerGrace is DefaultOfflineRunnerGrace when zero.
	Presence           RunnerPresence
	OfflineRunnerGrace time.Duration
	Pause              Pause // optional: maintenance mode (KIN-41)
	// Planning stores planner runs (KIN-34); nil: the planner step is off. IssueContext reads a YouTrack issue's
	// context package from the outbox handler (with Outbox); nil: planners get the task title only.
	// Holds tells the task list what holds its tasks (KIN-627); nil: only the states and their reasons do.
	Holds        TaskHolds
	Relations    TaskRelations // nil: the task list says nothing about links (KIN-688)
	Planning     PlanningRepository
	IssueContext IssueContextSource
	// TestCommands gives a repository's test command for the review loop's implementer attempts (KIN-35); nil: none.
	TestCommands TestCommands
	// PullSections writes the links between the pull requests of a task over several repositories (KIN-326); nil: none.
	PullSections PullRequestSections
	// Catalog describes the project's repositories for the planner and the task form; nil: names only.
	Catalog RepositoryCatalog
	// ReadAccess says whether a project's agents may read its other repositories (KIN-329); nil: never.
	ReadAccess ReadAccess
	// Discussion stores the plan discussion (KIN-43; with Planning); nil: the plan chat is off. Audit records its
	// messages, answers and limits (KIN-16); nil: not audited.
	Discussion DiscussionRepository
	// AgentNotes stores the person's messages to the agent while a task works (KIN-398); nil turns them off.
	AgentNotes AgentNoteRepository
	// Chats stores the task chat (KIN-417; with Discussion for its limits); nil turns it off.
	Chats TaskChatRepository
	// Reports stores the projects' reports (KIN-701; with Discussion for their limits and Artifacts for their files); nil
	// turns them off.
	Reports ReportRepository
	// ReportCheckout says whether the runner prepared a checkout for a report's attempt (KIN-707); nil: not checked.
	ReportCheckout func(ctx context.Context, runnerID, stepID string, fence int64) (bool, error)
	// ReportChat tells the chat that asked for a report (KIN-704); nil: nobody is told.
	ReportChat *ReportChat
	Audit      AuditLog
	// Attachments and AttachmentFiles store the plan chat's attachments and Uploads bounds the uploads in progress
	// (KIN-123; with Discussion); any of them nil: the chat takes text only. AttachmentLimits are
	// domain.DefaultAttachmentLimits when zero.
	Attachments      AttachmentRepository
	AttachmentFiles  AttachmentFiles
	Uploads          *UploadGate
	AttachmentLimits domain.AttachmentLimits
	// SessionPurges and RunnerSessions remove finished tasks' CLI sessions from the runners in SweepSessions (KIN-239);
	// any of them nil: the runners' own expiry only.
	SessionPurges  SessionPurges
	RunnerSessions RunnerSessions
	// Cards gives a task created on the Tasks page its card on the built-in board (KIN-296); nil: no cards.
	Cards TaskCards
	// CardFiles are the local tracker's card attachments (KIN-250; optional): a card's task's planner gets them, the
	// leak guard lists them and they count against the attachments quota.
	CardFiles CardFiles
	// ChatFiles are the files of the orchestrator's chat messages (optional): the run that answers a message gets its
	// files, and they count against the attachments quota.
	ChatFiles ChatFiles
	// Artifacts and ArtifactFiles store agent artifacts and ArtifactUploads bounds the uploads in progress (KIN-131);
	// any of them nil: artifacts are off. ArtifactLimits are domain.DefaultArtifactLimits when zero; ArtifactRetention
	// (0: keep with the task) deletes older artifacts in SweepArtifacts.
	Artifacts         ArtifactRepository
	ArtifactFiles     AttachmentFiles
	ArtifactUploads   *ArtifactGate
	ArtifactLimits    domain.ArtifactLimits
	ArtifactRetention time.Duration
	// ArtifactDownloads remembers audited downloads, so a resumed range is not audited again (KIN-198); nil: every
	// download that sends bytes, ranges included, is audited.
	ArtifactDownloads *ArtifactDownloads
	// Shares stores the artifacts' external links (KIN-133; nil: --artifact-shares off), ShareLinkBase is the origin
	// links are built on ("" refuses new links: public_url_required), ShareAccounts says whether a link's creator may
	// still share (required with Shares: without it every link is dead) and ShareTokens reads the tokens' random
	// bytes (crypto/rand when nil).
	Shares        ArtifactShareRepository
	ShareLinkBase string
	ShareAccounts ShareAccounts
	ShareTokens   io.Reader
	// ChangeSets stores published branches and their pull requests, PullRequests opens them (KIN-36; with Outbox).
	// Both are required once a review-loop step publishes: without them its publish cannot be recorded.
	ChangeSets   ChangeSets
	PullRequests PullRequests
	Releases     ReleasePullRequests // the pull request into main/master (KIN-292; with Integrate); nil: none
	// CI reads CI on the change set's heads and merges pull requests; Integrate is the integrate_dev gate (KIN-37;
	// with ChangeSets and Outbox). Without them CI is not followed and nothing is merged.
	// IssueSync writes task changes back to their YouTrack issue, Docs keeps the documentation decisions and
	// TaskLinkBase (the public URL) makes the links in the comments (KIN-38). nil/"": none.
	IssueSync    IssueSync
	Docs         DocsStore
	TaskLinkBase string
	CI           CIChecks
	Integrate    IntegrateGate
	// Permissions is the Owner's full-autonomy switch (KIN-479); nil: no assignment asks for the permission bypass.
	Permissions PermissionGate
	// SDKInstall is the project's setting "runners install a missing SDK" (sdkinstall.go); nil: allowed everywhere.
	SDKInstall SDKPolicy
	// AutoDecide is the Owner's "take the agent's recommended option" switch (KIN-482); nil: every decision request
	// waits for the owner.
	AutoDecide DecisionGate
}

// Pause reports whether the scheduler must not hand out new work (maintenance mode, KIN-41). Running attempts
// continue (drain); leases still expire and runners still reconcile.
type Pause interface {
	SchedulingPaused(ctx context.Context) (bool, error)
}

func (s *Service) now() time.Time { return s.Now().UTC() }

func (s *Service) leaseTTL() time.Duration {
	if s.LeaseTTL > 0 {
		return s.LeaseTTL
	}
	return DefaultLeaseTTL
}

func (s *Service) offlineRunnerGrace() time.Duration {
	if s.OfflineRunnerGrace > 0 {
		return s.OfflineRunnerGrace
	}
	return DefaultOfflineRunnerGrace
}

func (s *Service) maxAttempts() int {
	if s.MaxAttempts > 0 {
		return s.MaxAttempts
	}
	return DefaultMaxAttempts
}

// CreateTask creates a CREATED task, optionally linked to a YouTrack issue (one task per issue and project).
func (s *Service) CreateTask(ctx context.Context, projectID, title, youtrackIssue, createdBy string) (domain.Task, error) {
	t, err := s.newTask(ctx, projectID, title, youtrackIssue, createdBy)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.Repo.CreateTask(ctx, &t); err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

// newTask validates a task of an existing project; it is not stored yet.
// earlier finds the task an earlier try of the same submission created (KIN-397): a retry whose first answer was lost
// gets it instead of a second task. A key past its window is let go of, and the try creates anew. Call it in the
// creating transaction (writes are serialized, so two tries at once cannot both create).
func (s *Service) earlier(ctx context.Context, projectID, createdBy, key string) (domain.Task, bool, error) {
	if key == "" || createdBy == "" {
		return domain.Task{}, false, nil
	}
	t, err := s.Repo.TaskByRequestKey(ctx, projectID, createdBy, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Task{}, false, nil
	case err != nil:
		return domain.Task{}, false, err
	case requestkey.Live(t.CreatedAt, s.now()):
		return t, true, nil
	}
	return domain.Task{}, false, s.Repo.ForgetRequestKey(ctx, t.ID)
}

// validRequestKey refuses a malformed submission key as a validation error of the field requestKey.
func validRequestKey(key string) error {
	if requestkey.Valid(key) != nil {
		return &domain.ValidationError{Field: "requestKey", Code: "invalid"}
	}
	return nil
}

func (s *Service) newTask(ctx context.Context, projectID, title, youtrackIssue, createdBy string) (domain.Task, error) {
	t, err := domain.NewTask(s.NewID(), projectID, title, youtrackIssue, createdBy, s.now())
	if err != nil {
		return domain.Task{}, err
	}
	if _, err := s.Projects.Repositories(ctx, projectID); err != nil {
		return domain.Task{}, fmt.Errorf("project %s: %w", projectID, err)
	}
	return t, nil
}

// Task returns a task.
func (s *Service) Task(ctx context.Context, id string) (domain.Task, error) {
	return s.Repo.Task(ctx, id)
}

// TaskForIssue returns the project's task for a YouTrack issue; domain.ErrNotFound if there is none.
func (s *Service) TaskForIssue(ctx context.Context, projectID, youtrackIssue string) (domain.Task, error) {
	return s.Repo.TaskByIssue(ctx, projectID, youtrackIssue)
}

// RetitleTask follows a changed YouTrack summary; it reports whether the title changed. Only a task nobody started
// follows it (KIN-384): the title is part of what every attempt is told, so one written later would reach them unseen by
// the planner, the risk policy and the approval.
func (s *Service) RetitleTask(ctx context.Context, taskID, title string) (bool, error) {
	var changed bool
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		if t.State != domain.TaskCreated {
			return nil
		}
		if changed, err = t.Retitle(title, s.now()); err != nil || !changed {
			return err
		}
		return s.saveTask(ctx, &t)
	})
	return changed, err
}

// Execution returns an execution with its steps and attempts.
func (s *Service) Execution(ctx context.Context, id string) (domain.Execution, error) {
	return s.Repo.Execution(ctx, id)
}

// ChangedFiles is what the agents really changed for the plan revision of a task: per repository the union of the
// files every attempt of the revision's steps reported (KIN-514). Truncated: a report listed fewer files than it
// counted, so the list is incomplete.
type ChangedFiles struct {
	Repository string
	Files      []string
	Truncated  bool
	Head       string // the head commit of the step's latest attempt that reported one
}

// TaskChangedFiles returns the changed files of the latest execution when it runs plan revision revision; nothing
// before the task has an execution of that revision. Besides the steps it lists the head of every pull request
// artifact of the execution (an entry without files): a conflict-resolution, CI-fix or publish commit moves the
// head the merge would take, so the Owner's approval must notice it (KIN-514).
func (s *Service) TaskChangedFiles(ctx context.Context, taskID string, revision int) ([]ChangedFiles, error) {
	e, err := s.Repo.LatestExecution(ctx, taskID)
	if errors.Is(err, domain.ErrNotFound) || err == nil && e.PlanRevision != revision {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []ChangedFiles
	for _, st := range e.Steps {
		cf := ChangedFiles{Repository: st.Repository}
		for _, a := range st.Attempts {
			cf.Files = append(cf.Files, a.Files...)
			cf.Truncated = cf.Truncated || a.FilesTotal > len(a.Files)
			if a.HeadSHA != "" {
				cf.Head = a.HeadSHA
			}
		}
		slices.Sort(cf.Files)
		cf.Files = slices.Compact(cf.Files)
		if len(cf.Files) > 0 || cf.Truncated || cf.Head != "" {
			out = append(out, cf)
		}
	}
	if s.ChangeSets != nil {
		arts, err := s.ChangeSets.TaskArtifacts(ctx, taskID)
		if err != nil {
			return nil, err
		}
		for _, a := range arts {
			if a.ExecutionID == e.ID && a.HeadSHA != "" {
				out = append(out, ChangedFiles{Repository: a.Repository, Head: a.HeadSHA})
			}
		}
	}
	return out, nil
}

// updateTask loads the task, applies fn and saves it in one transaction.
func (s *Service) updateTask(ctx context.Context, id string, fn func(ctx context.Context, t *domain.Task, now time.Time) error) (domain.Task, error) {
	var t domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if t, err = s.Repo.Task(ctx, id); err != nil {
			return err
		}
		from := t.State
		if err := fn(ctx, &t, s.now()); err != nil {
			return err
		}
		if err := s.saveTask(ctx, &t); err != nil {
			return err
		}
		return s.finished(ctx, from, t)
	})
	if err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

// StartAnalysis moves a CREATED task to ANALYZING (the planner takes it).
func (s *Service) StartAnalysis(ctx context.Context, taskID string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(_ context.Context, t *domain.Task, now time.Time) error {
		return t.Transition(domain.TaskAnalyzing, domain.Reason{}, now)
	})
}

// SubmitPlan stores plan as the task's next immutable revision and routes the task by its effective risk, which
// the Policy Evaluator computes from the plan (it may only raise the planner's proposal): L0/L1 READY, L2/L3
// AWAITING_APPROVAL. The DAG is validated against the project's repositories. Approvals of older revisions are
// retired by the Events listener in the same transaction.
func (s *Service) SubmitPlan(ctx context.Context, taskID string, plan domain.Plan, author string) (domain.PlanRevision, error) {
	if s.Policy == nil {
		return domain.PlanRevision{}, errors.New("workflow: risk policy not configured")
	}
	var rev domain.PlanRevision
	_, err := s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		repos, err := s.Projects.Repositories(ctx, t.ProjectID)
		if err != nil {
			return fmt.Errorf("project %s: %w", t.ProjectID, err)
		}
		if err := t.CanAcceptPlan(); err != nil {
			return err
		}
		if err := domain.ValidatePlan(plan, repos); err != nil {
			return err
		}
		// KIN-405: a capability no runner can report would hold its step forever; it is dropped with a note instead.
		plan = plan.DropUnknownCapabilities(protocol.KnownStepCapability).Cleaned() // KIN-618: the policy judges what is seen
		risk, err := s.Policy.EffectiveRisk(ctx, t.ProjectID, plan.Normalize())
		if err != nil {
			return fmt.Errorf("evaluating plan risk: %w", err)
		}
		if rev, err = domain.NewPlanRevision(t.ID, t.PlanRevision+1, plan, risk, repos, author, now); err != nil {
			return err
		}
		needsOwner, err := s.planNeedsOwner(ctx, *t, rev)
		if err != nil {
			return err
		}
		if err := t.AcceptPlan(rev.Number(), rev.Risk(), needsOwner, now); err != nil {
			return err
		}
		if err := s.Repo.CreateRevision(ctx, rev); err != nil {
			return err
		}
		if s.Events != nil {
			return s.Events.PlanAccepted(ctx, *t, rev)
		}
		return nil
	})
	if err != nil {
		return domain.PlanRevision{}, err
	}
	return rev, nil
}

func (s *Service) planNeedsOwner(ctx context.Context, t domain.Task, rev domain.PlanRevision) (bool, error) {
	if s.Starts == nil {
		return rev.Risk().RequiresApproval(), nil
	}
	return s.Starts.PlanNeedsOwner(ctx, t, rev)
}

// StartExecution runs the current plan revision of a READY task: the task goes RUNNING and the plan's root steps
// become READY for claims. ErrStartHeld when the start gate says no: a task the Owner must approve now goes back to
// AWAITING_APPROVAL, a paused one stays READY.
func (s *Service) StartExecution(ctx context.Context, taskID string) (domain.Execution, error) {
	var e domain.Execution
	held := false
	var hidden error
	_, err := s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		if !domain.TaskTransitionAllowed(t.State, domain.TaskRunning) {
			return t.Transition(domain.TaskRunning, domain.Reason{}, now)
		}
		rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
		if err != nil {
			return fmt.Errorf("plan revision %d: %w", t.PlanRevision, err)
		}
		if paused, err := s.Repo.TaskPaused(ctx, t.ID); err != nil {
			return err
		} else if paused {
			return ErrStartHeld // KIN-533: a person paused it; Resume lets it start in the normal order
		}
		// KIN-618: a plan stored before, whose paths read as others, does not start: the Owner is asked, and can only
		// reject it.
		if rev.Plan().HasHiddenPaths() {
			if s.Starts == nil || t.State != domain.TaskReady {
				return domain.ErrHiddenText
			}
			if err := s.Starts.RequestStart(ctx, *t, rev); err != nil {
				return err
			}
			held, hidden = true, domain.ErrHiddenText
			return t.Transition(domain.TaskAwaitingApproval, domain.Reason{}, now)
		}
		if s.Starts != nil && t.State == domain.TaskReady {
			switch d, err := s.Starts.AuthorizeStart(ctx, *t, rev); {
			case err != nil:
				return fmt.Errorf("authorizing the start: %w", err)
			case d == StartNeedsApproval:
				held = true
				return t.Transition(domain.TaskAwaitingApproval, domain.Reason{}, now)
			case d != StartAllowed:
				return ErrStartHeld
			}
		}
		if err := t.Transition(domain.TaskRunning, domain.Reason{}, now); err != nil {
			return err
		}
		e = domain.NewExecution(s.NewID(), rev, s.NewID, now)
		return s.Repo.CreateExecution(ctx, &e)
	})
	if err == nil && held { // the move to AWAITING_APPROVAL is committed
		err = errors.Join(ErrStartHeld, hidden)
	}
	if err != nil {
		return domain.Execution{}, err
	}
	return e, nil
}

// updateExecution loads the execution owning stepID, applies fn, saves it and carries a finished execution over
// to its task, all in one transaction. Nothing is saved when fn fails.
func (s *Service) updateExecution(ctx context.Context, stepID string, fn func(ctx context.Context, e *domain.Execution, now time.Time) error) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, err := s.Repo.ExecutionByStep(ctx, stepID)
		if err != nil {
			return err
		}
		return s.applyExecution(ctx, e, fn)
	})
}

// updateExecutionByID is updateExecution for an execution id.
func (s *Service) updateExecutionByID(ctx context.Context, id string, fn func(ctx context.Context, e *domain.Execution, now time.Time) error) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, err := s.Repo.Execution(ctx, id)
		if err != nil {
			return err
		}
		return s.applyExecution(ctx, e, fn)
	})
}

func (s *Service) applyExecution(ctx context.Context, e domain.Execution, fn func(ctx context.Context, e *domain.Execution, now time.Time) error) error {
	now := s.now()
	before := e.Clone()
	if err := fn(ctx, &e, now); err != nil {
		return err
	}
	if executionEqual(before, e) && before.State == e.State && attemptsEqual(before, e) {
		return nil
	}
	if err := s.Repo.SaveExecution(ctx, &e); err != nil {
		return err
	}
	if err := s.cancelReleased(ctx, &before, &e); err != nil {
		return err
	}
	if err := s.published(ctx, &before, &e, now); err != nil {
		return err
	}
	if err := s.syncTask(ctx, &e, now); err != nil {
		return err
	}
	return s.resolutionsEnded(ctx, &before, &e) // KIN-389
}

func attemptsEqual(a, b domain.Execution) bool {
	for i := range a.Steps {
		x, y := a.Steps[i], b.Steps[i]
		if len(x.Attempts) != len(y.Attempts) || !ptrTimeEqual(x.LeaseExpiresAt, y.LeaseExpiresAt) {
			return false
		}
		for j := range x.Attempts {
			if a, b := x.Attempts[j], y.Attempts[j]; a.State != b.State || a.Error != b.Error || a.Agent != b.Agent || !a.Report.Equal(b.Report) ||
				a.WorkIncomplete != b.WorkIncomplete || !ptrTimeEqual(a.WorkStart, b.WorkStart) || !ptrTimeEqual(a.WorkEnd, b.WorkEnd) ||
				a.Role != b.Role || a.Round != b.Round || a.TestCommand != b.TestCommand || !reflect.DeepEqual(a.Tests, b.Tests) ||
				a.BaseSHA != b.BaseSHA || a.HeadSHA != b.HeadSHA || !slices.Equal(a.Files, b.Files) || a.FilesTotal != b.FilesTotal ||
				a.PushedBranch != b.PushedBranch || a.MergedInto != b.MergedInto || !slices.Equal(a.Unresolved, b.Unresolved) ||
				a.DecisionError != b.DecisionError || !reflect.DeepEqual(a.Decision, b.Decision) {
				return false
			}
		}
	}
	return true
}

func ptrTimeEqual(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

// syncTask moves the task when its execution finished: SUCCEEDED -> VERIFYING, FAILED -> FAILED. A task blocked
// while running is resumed first.
func (s *Service) syncTask(ctx context.Context, e *domain.Execution, now time.Time) error {
	var to domain.TaskState
	var r domain.Reason
	switch e.State {
	case domain.ExecutionSucceeded:
		to = domain.TaskVerifying
	case domain.ExecutionFailed:
		to, r = domain.TaskFailed, domain.Reason{Detail: e.Reason}
	default:
		return nil
	}
	t, err := s.Repo.Task(ctx, e.TaskID)
	if err != nil {
		return err
	}
	if to == domain.TaskVerifying {
		// KIN-533: a paused task does not move on to verification, CI and the merge; Resume does it.
		if paused, err := s.Repo.TaskPaused(ctx, t.ID); err != nil || paused {
			return err
		}
	}
	if to == domain.TaskVerifying && s.ChangeSets != nil { // KIN-611: everything was merged on GitHub while the rest ran
		_, _, arts, err := s.mergeScope(ctx, e.ID)
		if err != nil {
			return err
		}
		if domain.AllMerged(arts) {
			if s.Integrate != nil { // what was asked for the whole task is moot now that no step can publish any more
				if err := s.Integrate.MergedOnGitHub(ctx, t.ID, "", true); err != nil {
					return err
				}
			}
			return s.completeMerged(ctx, t, arts, arts[len(arts)-1].PRNumber)
		}
	}
	from := t.State
	if t.State == domain.TaskBlocked && t.BlockedFrom == domain.TaskRunning {
		if err := t.Resume(now); err != nil {
			return err
		}
	}
	if err := t.Transition(to, r, now); err != nil {
		return err
	}
	if err := s.saveTask(ctx, &t); err != nil {
		return err
	}
	if to == domain.TaskFailed && s.Events != nil {
		if err := s.Events.TaskClosed(ctx, t); err != nil {
			return err
		}
	}
	return s.finished(ctx, from, t)
}

// finished tells the notifier when the saved task has just entered COMPLETED or FAILED.
func (s *Service) finished(ctx context.Context, from domain.TaskState, t domain.Task) error {
	return s.finishedAs(ctx, from, t, TaskEvent{Kind: EventCompleted})
}

// finishedAs is finished with the event of a completion (EventMerged, with its pull request, when the completion is the
// merge into dev).
func (s *Service) finishedAs(ctx context.Context, from domain.TaskState, t domain.Task, ev TaskEvent) error {
	if from == t.State || (t.State != domain.TaskCompleted && t.State != domain.TaskFailed) {
		return nil
	}
	if t.State == domain.TaskFailed {
		ev = TaskEvent{Kind: EventFailed}
	}
	kind := ev.Kind
	ev.Seq = versionSeq(t)
	if kind != EventFailed { // KIN-390: what was done, in the agent's words for the person
		e, err := s.Repo.LatestExecution(ctx, t.ID)
		switch {
		case err == nil:
			ev.Summary = e.HumanSummary()
		case !errors.Is(err, domain.ErrNotFound):
			return err
		}
	}
	if kind == EventMerged && s.Integrate != nil { // KIN-291: the one message about the task says what nobody approved
		var err error
		if ev.Auto, err = s.Integrate.AutoActions(ctx, t.ID); err != nil {
			return err
		}
	}
	return s.notify(ctx, t, ev)
}

// Claim gives runnerID the READY step with a new fencing token and a lease, only while the task is RUNNING (not
// BLOCKED). Concurrent claims of one step are serialized by the transaction and the aggregate version: exactly one
// wins. runnerID must come from the authenticated runner channel, and the caller (the scheduler, KIN-23) checks the
// runner is approved for the project and has the step's capabilities.
func (s *Service) Claim(ctx context.Context, stepID, runnerID string) (domain.Lease, error) {
	var l domain.Lease
	err := s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return err
		}
		if t.State != domain.TaskRunning {
			return fmt.Errorf("task %s is %s: claim: %w", t.ID, t.State, domain.ErrInvalidTransition)
		}
		l, err = e.Claim(stepID, runnerID, now, s.leaseTTL())
		return err
	})
	return l, err
}

// ReconcileStep resolves a step whose attempt became UNKNOWN when its lease ran out (KIN-23 reconciliation).
func (s *Service) ReconcileStep(ctx context.Context, stepID string, p domain.ProcessState) error {
	return s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		return e.Reconcile(stepID, p, now, s.leaseTTL(), s.maxAttempts())
	})
}

// StartStep records that the runner launched the claimed step (at the Control Plane's time; see StartStepAt).
func (s *Service) StartStep(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.StartStepAt(ctx, stepID, runnerID, fence, s.now(), "")
}

// StartStepAt records that the runner launched the claimed step: at is the execution.started event's time on the
// runner's clock and agent the CLI adapter running it; both start the attempt's agent time (KIN-25).
func (s *Service) StartStepAt(ctx context.Context, stepID, runnerID string, fence int64, at time.Time, agent string) error {
	return s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		if err := e.Start(stepID, runnerID, fence, now, s.leaseTTL()); err != nil {
			return err
		}
		e.MarkWorkStart(stepID, runnerID, fence, agent, at, now)
		return nil
	})
}

// RenewLease extends the step's lease (runner heartbeat) and returns the new expiry.
func (s *Service) RenewLease(ctx context.Context, stepID, runnerID string, fence int64) (time.Time, error) {
	var exp time.Time
	err := s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		var err error
		exp, err = e.Renew(stepID, runnerID, fence, now, s.leaseTTL())
		return err
	})
	return exp, err
}

// CompleteStep records the step's success and promotes its dependents (see CompleteStepAt).
func (s *Service) CompleteStep(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.CompleteStepAt(ctx, stepID, runnerID, fence, s.now())
}

// CompleteStepAt is CompleteStep with the event's time on the runner's clock, which ends the attempt's agent time.
func (s *Service) CompleteStepAt(ctx context.Context, stepID, runnerID string, fence int64, at time.Time) error {
	err := s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		if err := e.SucceedWithin(stepID, runnerID, fence, now, s.maxAttempts()); err != nil {
			return refusedReport{err}
		}
		e.MarkWorkEnd(stepID, runnerID, fence, at, now)
		if err := s.decisionAsked(ctx, e, stepID, runnerID, fence, now); err != nil { // KIN-480
			return err
		}
		return s.cliWorked(ctx, e.Step(stepID), runnerID)
	})
	return s.lateWorkEnd(ctx, err, stepID, runnerID, fence, at)
}

// cliWorked tells routing that the step's CLI worked on the runner (KIN-83: its hold streak is over).
func (s *Service) cliWorked(ctx context.Context, st *domain.Step, runnerID string) error {
	if s.CLILimits == nil || st == nil || len(st.Attempts) == 0 {
		return nil
	}
	if agent := st.Attempts[len(st.Attempts)-1].Agent; agent != "" {
		return s.CLILimits.CLIWorked(ctx, runnerID, agent)
	}
	return nil
}

// FailStep records a failed attempt; the step is retried within the attempt budget, else the task fails.
func (s *Service) FailStep(ctx context.Context, stepID, runnerID string, fence int64, msg string) error {
	return s.FailStepAt(ctx, stepID, runnerID, fence, msg, s.now())
}

// FailStepAt is FailStep with the event's time on the runner's clock, which ends the attempt's agent time.
func (s *Service) FailStepAt(ctx context.Context, stepID, runnerID string, fence int64, msg string, at time.Time) error {
	err := s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		if domain.InterruptedReport(msg) && e.InterruptRequested(stepID, runnerID, fence) { // KIN-532
			if err := e.Interrupted(stepID, runnerID, fence, now); err != nil {
				return refusedReport{err}
			}
			e.MarkWorkEnd(stepID, runnerID, fence, at, now)
			return nil
		}
		if err := e.Fail(stepID, runnerID, fence, msg, now, s.maxAttempts()); err != nil {
			return refusedReport{err}
		}
		e.MarkWorkEnd(stepID, runnerID, fence, at, now)
		return nil
	})
	return s.lateWorkEnd(ctx, err, stepID, runnerID, fence, at)
}

// HoldStepForNetwork parks a step whose runner could not build or verify the strict egress sandbox (KIN-31): the
// attempt never ran unconfined; the step WAITs with reason network (no retry budget used) and the scheduler
// assigns it again after domain.NetworkRetryDelayAfter its holds in a row; from domain.NetworkAlertAfter holds in a
// row on the runner the Owner gets an egress alert (KIN-81). at ends the attempt's agent time.
func (s *Service) HoldStepForNetwork(ctx context.Context, stepID, runnerID string, fence int64, msg string, at time.Time) error {
	err := s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		if err := e.HoldForNetwork(stepID, runnerID, fence, msg, now); err != nil {
			return refusedReport{err}
		}
		e.MarkWorkEnd(stepID, runnerID, fence, at, now)
		return s.alertNetworkHolds(ctx, e.Step(stepID), runnerID) // KIN-81
	})
	return s.lateWorkEnd(ctx, err, stepID, runnerID, fence, at)
}

// CLILimits is routing's per-runner CLI hold (KIN-33, KIN-79, KIN-83), in the report's transaction: CLILimitHit
// records a cli_limit report (cause rate_limit | auth | billing, the reset the CLI named or zero) and returns the
// pair's hold; CLIWorked ends the pair's streak after a successful attempt.
type CLILimits interface {
	CLILimitHit(ctx context.Context, runnerID, agent, cause string, resetsAt time.Time, reason string) (CLIHold, error)
	CLIWorked(ctx context.Context, runnerID, agent string) error
}

// CLIHold is a runner's CLI hold as routing decided it: until when, or (NeedsOwner) until the Owner marks the CLI
// ready again. Known is false when routing keeps no hold for the attempt's agent (the mock adapter).
type CLIHold struct {
	Known      bool
	Until      time.Time
	NeedsOwner bool
}

// HoldStepForCLILimit parks a step whose AI CLI hit its subscription/rate limit or is logged out (KIN-79): the
// attempt never counts against the retry budget, the step WAITs with reason cli_limit (until resetsAt, see
// domain.Execution.HoldForCLILimit, or the hold routing decided: a logged-out or billing-refused CLI backs off and
// finally waits for the Owner, KIN-83) and the task is BLOCKED(cli_limit) (an alert for the Owner) until the
// scheduler assigns the step again. cause is the runner's (rate_limit | auth | billing). at ends the attempt's
// agent time.
func (s *Service) HoldStepForCLILimit(ctx context.Context, stepID, runnerID string, fence int64, cause, msg string, resetsAt, at time.Time) error {
	err := s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		if err := e.HoldForCLILimit(stepID, runnerID, fence, msg, resetsAt, now); err != nil {
			return refusedReport{err}
		}
		e.MarkWorkEnd(stepID, runnerID, fence, at, now)
		st := e.Step(stepID)
		var hold CLIHold
		if s.CLILimits != nil && st != nil {
			agent := ""
			if a := st.Attempts; len(a) > 0 {
				agent = a[len(a)-1].Agent
			}
			h, err := s.CLILimits.CLILimitHit(ctx, runnerID, agent, cause, resetsAt, msg)
			if err != nil {
				return err
			}
			if hold = h; h.Known {
				if err := e.RetryCLILimitAt(stepID, h.Until); err != nil {
					return err
				}
			}
		}
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return err
		}
		if t.State != domain.TaskRunning {
			return nil
		}
		detail := msg
		switch {
		case hold.NeedsOwner:
			detail += " (waiting for the Owner: log the CLI in on runner " + runnerID +
				" or fix its billing, then mark it ready again on the Agents page)"
		case st != nil && st.WaitUntil != nil:
			detail += " (retry at " + st.WaitUntil.Format(time.RFC3339) + ")"
		}
		if err := t.Transition(domain.TaskBlocked, domain.Reason{Code: domain.WaitCLILimit, Detail: detail}, now); err != nil {
			return err
		}
		return s.saveTask(ctx, &t)
	})
	return s.lateWorkEnd(ctx, err, stepID, runnerID, fence, at)
}

// RecordAgentReport stores what the attempt's AI CLI reported (usage, native session, model, version; KIN-79,
// agent time accounting of KB KIN-A-16) with the attempt of runnerID under fence, whatever the step's state now.
// An attempt the runner does not hold is domain.ErrStaleFence.
func (s *Service) RecordAgentReport(ctx context.Context, stepID, runnerID string, fence int64, r domain.AgentReport) error {
	return s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, _ time.Time) error {
		st := e.Step(stepID)
		if st == nil {
			return domain.ErrNotFound
		}
		if !slices.ContainsFunc(st.Attempts, func(a domain.Attempt) bool { return a.RunnerID == runnerID && a.Fence == fence }) {
			return fmt.Errorf("attempt %d of step %s on runner %s: %w", fence, st.Key, runnerID, domain.ErrStaleFence)
		}
		e.RecordAgentReport(stepID, runnerID, fence, r)
		return nil
	})
}

// RecordTests stores the runner's test evidence (KIN-35) with the attempt of runnerID under fence, whatever the
// step's state now; an attempt the runner does not hold is domain.ErrStaleFence.
func (s *Service) RecordTests(ctx context.Context, stepID, runnerID string, fence int64, r domain.TestRun) error {
	return s.updateAttempt(ctx, stepID, runnerID, fence, func(e *domain.Execution) { e.RecordTests(stepID, runnerID, fence, r) })
}

// RecordChanges stores an attempt's final workspace report (base, head, changed files; KIN-35 handoff artifact).
func (s *Service) RecordChanges(ctx context.Context, stepID, runnerID string, fence int64, c domain.WorkChanges) error {
	return s.updateAttempt(ctx, stepID, runnerID, fence, func(e *domain.Execution) { e.RecordChanges(stepID, runnerID, fence, c) })
}

func (s *Service) updateAttempt(ctx context.Context, stepID, runnerID string, fence int64, fn func(e *domain.Execution)) error {
	return s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, _ time.Time) error {
		st := e.Step(stepID)
		if st == nil {
			return domain.ErrNotFound
		}
		if !slices.ContainsFunc(st.Attempts, func(a domain.Attempt) bool { return a.RunnerID == runnerID && a.Fence == fence }) {
			return fmt.Errorf("attempt %d of step %s on runner %s: %w", fence, st.Key, runnerID, domain.ErrStaleFence)
		}
		fn(e)
		return nil
	})
}

// refusedReport marks the execution's own refusal of a terminal report (stale token, step already moved on), as
// opposed to an error from saving or from the task's follow-up transition: only a refusal records a late end.
type refusedReport struct{ err error }

func (r refusedReport) Error() string { return r.err.Error() }
func (r refusedReport) Unwrap() error { return r.err }

// lateWorkEnd handles a terminal report the workflow refused (stale token or a step that already moved on, e.g.
// after a cancellation or a lost-process reconciliation): the runner still says when the attempt's process ended,
// so its agent time is closed (once) even though the step's state is not changed. The refusal err is returned.
func (s *Service) lateWorkEnd(ctx context.Context, err error, stepID, runnerID string, fence int64, at time.Time) error {
	var refused refusedReport
	if !errors.As(err, &refused) {
		return err
	}
	err = refused.err
	if !errors.Is(err, domain.ErrStaleFence) && !errors.Is(err, domain.ErrInvalidTransition) {
		return err
	}
	lerr := s.Tx.InTx(ctx, func(ctx context.Context) error {
		e, err := s.Repo.ExecutionByStep(ctx, stepID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !e.MarkWorkEnd(stepID, runnerID, fence, at, s.now()) {
			return nil
		}
		return s.Repo.SaveExecution(ctx, &e)
	})
	if lerr != nil {
		return fmt.Errorf("recording the attempt's end: %w", lerr)
	}
	return err
}

// ExpireLeases handles every lease that ran out (one transaction per execution) and returns how many steps changed.
func (s *Service) ExpireLeases(ctx context.Context) (int, error) {
	ids, err := s.Repo.ExpiredLeaseExecutions(ctx, s.now())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		err := s.Tx.InTx(ctx, func(ctx context.Context) error {
			e, err := s.Repo.Execution(ctx, id)
			if err != nil {
				return err
			}
			changed := e.ExpireLeases(s.now())
			if len(changed) == 0 {
				return nil
			}
			n += len(changed)
			return s.Repo.SaveExecution(ctx, &e)
		})
		if err != nil {
			return n, fmt.Errorf("expiring leases of execution %s: %w", id, err)
		}
	}
	return n, nil
}

// BlockTask parks the task with a wait reason (runner, network, cli_limit, approval).
func (s *Service) BlockTask(ctx context.Context, taskID string, reason domain.WaitReason, detail string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(_ context.Context, t *domain.Task, now time.Time) error {
		return t.Transition(domain.TaskBlocked, domain.Reason{Code: reason, Detail: detail}, now)
	})
}

// ResumeTask returns a blocked task to the state it was blocked in.
func (s *Service) ResumeTask(ctx context.Context, taskID string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(_ context.Context, t *domain.Task, now time.Time) error {
		return t.Resume(now)
	})
}

// CancelTask cancels the task and its running execution, if any.
func (s *Service) CancelTask(ctx context.Context, taskID, reason string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		if err := t.Transition(domain.TaskCancelled, domain.Reason{Detail: reason}, now); err != nil {
			return err
		}
		if s.Events != nil {
			if err := s.Events.TaskClosed(ctx, *t); err != nil {
				return err
			}
		}
		if err := s.cancelPlanning(ctx, t.ID, reason, now); err != nil {
			return err
		}
		e, err := s.Repo.RunningExecution(ctx, t.ID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		before := e.Clone()
		if err := e.Cancel(reason, now); err != nil {
			return err
		}
		if err := s.Repo.SaveExecution(ctx, &e); err != nil {
			return err
		}
		return s.cancelReleased(ctx, &before, &e)
	})
}

// Revision returns a stored plan revision of a task.
func (s *Service) Revision(ctx context.Context, taskID string, number int) (domain.PlanRevision, error) {
	return s.Repo.Revision(ctx, taskID, number)
}

// currentRevision checks that (revision, hash) is the task's current plan revision.
func (s *Service) currentRevision(ctx context.Context, t *domain.Task, revision int, hash string) error {
	if revision != t.PlanRevision {
		return domain.ErrStaleRevision
	}
	rev, err := s.Repo.Revision(ctx, t.ID, revision)
	if err != nil {
		return err
	}
	if rev.Hash() != hash {
		return domain.ErrStaleRevision
	}
	return nil
}

// ApprovePlan applies the Owner's execute approval of (revision, planHash): AWAITING_APPROVAL -> READY. Anything
// but the current revision and its hash is domain.ErrStaleRevision. The approvals context records the decision.
func (s *Service) ApprovePlan(ctx context.Context, taskID string, revision int, hash string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		if err := s.currentRevision(ctx, t, revision, hash); err != nil {
			return err
		}
		// KIN-618: a revision stored before could hold what the Owner cannot see; its hash stays, the approval does not.
		rev, err := s.Repo.Revision(ctx, t.ID, revision)
		if err != nil {
			return err
		}
		if rev.Plan().HasHiddenText() {
			return domain.ErrHiddenText
		}
		return t.Approve(revision, now)
	})
}

// RejectPlan applies the Owner's rejection of (revision, planHash): AWAITING_APPROVAL -> ANALYZING for a new plan.
func (s *Service) RejectPlan(ctx context.Context, taskID string, revision int, hash string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		if err := s.currentRevision(ctx, t, revision, hash); err != nil {
			return err
		}
		return t.RejectPlan(revision, now)
	})
}

// StepInfo is a step with the task and plan revision it runs under (its approved scope is in the revision).
type StepInfo struct {
	Task      domain.Task
	Execution domain.Execution
	Step      domain.Step
	Revision  domain.PlanRevision
}

// PlanStep returns the plan step of the revision with the step's key.
func (i StepInfo) PlanStep() (domain.PlanStep, bool) {
	for _, p := range i.Revision.Plan().Steps {
		if p.Key == i.Step.Key {
			return p, true
		}
	}
	return domain.PlanStep{}, false
}

// TrackerRun is the attempt tracker actions come from (KIN-477).
type TrackerRun struct {
	TaskID, StepID, RunnerID, ProjectID, Repository string
	OwnIssue                                        string // the task's own YouTrack issue, "" for none
	Fence                                           int64
}

// StepInfo returns the step with its task and plan revision.
func (s *Service) StepInfo(ctx context.Context, stepID string) (StepInfo, error) {
	e, err := s.Repo.ExecutionByStep(ctx, stepID)
	if err != nil {
		return StepInfo{}, err
	}
	st := e.Step(stepID)
	if st == nil {
		return StepInfo{}, domain.ErrNotFound
	}
	t, err := s.Repo.Task(ctx, e.TaskID)
	if err != nil {
		return StepInfo{}, err
	}
	rev, err := s.Repo.Revision(ctx, e.TaskID, e.PlanRevision)
	if err != nil {
		return StepInfo{}, err
	}
	return StepInfo{Task: t, Execution: e, Step: *st, Revision: rev}, nil
}

// HoldStep stops a step whose runner changed files beyond the approved scope until a new approval: the attempt is
// cancelled, the step WAITs with reason approval and the runner is told to stop the attempt's process in the same
// transaction (KIN-51). runnerID and fence come from the authenticated runner report.
func (s *Service) HoldStep(ctx context.Context, stepID, runnerID string, fence int64, msg string) error {
	return s.updateExecution(ctx, stepID, func(ctx context.Context, e *domain.Execution, now time.Time) error {
		if err := e.HoldForApproval(stepID, runnerID, fence, msg, now); err != nil {
			return err
		}
		if s.Dispatcher == nil {
			return nil
		}
		return s.Dispatcher.Cancel(ctx, runnerID, stepID, fence, CancelReasonScopeExceeded)
	})
}

// ResumeHeldStep returns a step held for approval (WAITING approval) to READY after the Owner approved the
// extended scope; a step waiting for anything else is domain.ErrInvalidTransition.
func (s *Service) ResumeHeldStep(ctx context.Context, stepID string) error {
	return s.updateExecution(ctx, stepID, func(_ context.Context, e *domain.Execution, now time.Time) error {
		if st := e.Step(stepID); st != nil && (st.State != domain.StepWaiting || st.WaitReason != domain.WaitApproval) {
			return fmt.Errorf("step %s is not held for approval: %w", st.Key, domain.ErrInvalidTransition)
		}
		return e.ResumeStep(stepID, now)
	})
}

// FinishedSteps returns, of stepIDs, the steps whose execution has finished with the time it finished; a step
// that does not exist (its task was deleted) maps to the zero time. Steps of a running execution are absent: the
// runners context keeps their records for fencing and reconciliation (KIN-52 retention).
func (s *Service) FinishedSteps(ctx context.Context, stepIDs []string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	wanted, known := map[string]bool{}, map[string]bool{}
	for _, id := range stepIDs {
		wanted[id] = true
	}
	for _, id := range stepIDs {
		if known[id] {
			continue
		}
		if _, ok := domain.ChatTurnID(id); ok { // KIN-419
			at, done, err := s.finishedChatStep(ctx, id)
			if err != nil {
				return nil, err
			}
			if known[id] = true; done {
				out[id] = at
			}
			continue
		}
		if _, ok := domain.ReportID(id); ok { // KIN-701
			at, done, err := s.finishedReportStep(ctx, id)
			if err != nil {
				return nil, err
			}
			if known[id] = true; done {
				out[id] = at
			}
			continue
		}
		if _, ok := domain.PlanningRunID(id); ok {
			at, done, err := s.finishedPlanningStep(ctx, id)
			if err != nil {
				return nil, err
			}
			if known[id] = true; done {
				out[id] = at
			}
			continue
		}
		e, err := s.Repo.ExecutionByStep(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			known[id], out[id] = true, time.Time{}
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, st := range e.Steps { // one load answers for every step of the execution
			known[st.ID] = true
			if e.FinishedAt != nil && wanted[st.ID] {
				out[st.ID] = *e.FinishedAt
			}
		}
	}
	return out, nil
}
