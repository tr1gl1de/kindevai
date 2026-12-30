// Package app holds the tracker context's use cases (KIN-241) and the ports they depend on. KIN-240 fixes the
// contracts only: the ports below, the audit kinds and the board query; the services come with KIN-241 (issues,
// board, comments, links), KIN-242 (workflow routing, Run with agent) and KIN-244 (blockers). Ports may grow
// additively; changing a signature here is a cross-task change.
package app

import (
	"context"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Audit event kinds of the tracker (RFC KB KIN-A-34 §11). The card's own feed is tracker_issue_events.
const (
	KindIssueCreated     = "tracker.issue_created"
	KindIssueDeleted     = "tracker.issue_deleted"
	KindIssueMoved       = "tracker.issue_moved"
	KindRunStarted       = "tracker.run_started"
	KindRunForced        = "tracker.run_forced" // the Owner started the agent despite open blocked-by cards (§12-5)
	KindSettingsChanged  = "tracker.settings_changed"
	KindProviderSwitched = "tracker.provider_switched"
	KindColumnChanged    = "tracker.column_changed"
	KindCommentDeleted   = "tracker.comment_deleted" // KIN-241
	KindLabelDeleted     = "tracker.label_deleted"   // KIN-241
	KindBlockerRemoved   = "tracker.blocker_removed" // a blocked-by link was taken off a card (KIN-253)
	// KIN-252: the import of YouTrack issues (one record per phase, not per card).
	KindImportStarted   = "tracker.import_started"
	KindImportFinished  = "tracker.import_finished"
	KindImportFailed    = "tracker.import_failed"
	KindImportCancelled = "tracker.import_cancelled"
)

// BoardFilter selects the cards of a board (GET /api/projects/{id}/board); empty fields do not filter.
type BoardFilter struct {
	ProjectID   string
	Assignee    domain.Assignee
	LabelID     string
	Priority    domain.Priority
	BlockedOnly bool
	Query       string // case-insensitive substring of the title or the key
	DoneLimit   int    // the newest cards shown in done columns (default 50)
	Unassigned  bool   // only cards without an assignee (KIN-241)
	Number      int    // only the card with this number (a search for its key, KIN-241)
}

// Repository stores the tracker's aggregates (adapters/sqlite, KIN-241). Every method runs on db.Conn(ctx), so it
// joins the caller's transaction. Saves are optimistic: a stale Version is domain.ErrConflict.
type Repository interface {
	Settings(ctx context.Context, projectID string) (domain.Settings, error)
	// SaveSettings creates the row or updates it, bumping BoardVersion.
	SaveSettings(ctx context.Context, s *domain.Settings) error
	Columns(ctx context.Context, projectID string) ([]domain.Column, error)
	SaveColumns(ctx context.Context, projectID string, cols []domain.Column) error

	CreateIssue(ctx context.Context, i *domain.Issue) error
	Issue(ctx context.Context, id string) (domain.Issue, error)
	IssueByNumber(ctx context.Context, projectID string, number int) (domain.Issue, error)
	SaveIssue(ctx context.Context, i *domain.Issue) error
	DeleteIssue(ctx context.Context, id string, version int64) error
	// Board lists the filtered cards without descriptions, by column and rank.
	Board(ctx context.Context, f BoardFilter) ([]domain.Issue, error)
	// ColumnRanks lists the ranks of a column in order (to place a card between neighbours).
	ColumnRanks(ctx context.Context, columnID string) ([]domain.Rank, error)
	// LastRank is the rank of the column's last card other than exceptID ("" = none).
	LastRank(ctx context.Context, columnID, exceptID string) (domain.Rank, error)
	// Respread rewrites the ranks of a column in its current order (after domain.ErrRankExhausted).
	Respread(ctx context.Context, columnID string) error

	Labels(ctx context.Context, projectID string) ([]domain.Label, error)
	SaveLabel(ctx context.Context, l domain.Label) error

	Links(ctx context.Context, issueID string) ([]domain.Link, error)
	AddLink(ctx context.Context, l domain.Link) error
	RemoveLink(ctx context.Context, l domain.Link) error
	// OpenBlockers lists, per card, the cards that block it and are not in a done column.
	OpenBlockers(ctx context.Context, issueIDs []string) (map[string][]string, error)

	// RecentHumanComments lists the newest limit live comments people wrote (imported ones too), oldest first.
	RecentHumanComments(ctx context.Context, issueID string, limit int) ([]domain.Comment, error)
	CountComments(ctx context.Context, issueID string) (int, error)
	SaveComment(ctx context.Context, c domain.Comment) error

	AppendEvents(ctx context.Context, events []domain.IssueEvent) error
	Events(ctx context.Context, issueID string, limit int) ([]domain.IssueEvent, error)

	// Added by KIN-241.

	// SettingsByKey finds a project by its issue key prefix (GET /api/issues/{key}).
	SettingsByKey(ctx context.Context, key domain.Key) (domain.Settings, error)
	// BumpBoard advances the board version (the board's ETag) after a change of its cards.
	BumpBoard(ctx context.Context, projectID string) error
	CountIssues(ctx context.Context, projectID string) (int, error)
	// ColumnCounts is the number of cards per column of a project (before filters).
	ColumnCounts(ctx context.Context, projectID string) (map[string]int, error)
	// IssuesByIDs loads cards without descriptions (link ends, names of blockers).
	IssuesByIDs(ctx context.Context, ids []string) ([]domain.Issue, error)
	// BlocksGraph is a project's blocks links: card id -> the cards it blocks (cycle check).
	BlocksGraph(ctx context.Context, projectID string) (map[string][]string, error)
	// LinkEnds lists the blocks and parent links of the cards, each as it reads from the card it was asked for.
	LinkEnds(ctx context.Context, issueIDs []string) ([]domain.LinkEnd, error)
	// Parents is a project's parent links: subtask id -> its parent's id.
	Parents(ctx context.Context, projectID string) (map[string]string, error)
	Comment(ctx context.Context, id string) (domain.Comment, error)
	// CommentsPage lists a card's comments oldest first.
	CommentsPage(ctx context.Context, issueID string, offset, limit int) ([]domain.Comment, error)
	// LabelIssues lists the cards that carry a label.
	LabelIssues(ctx context.Context, labelID string) ([]string, error)
	// IssueRuns lists the workflow tasks the agent ran for a card, newest first (KIN-246): its run events, and the
	// tasks of its agent comments for runs older than those events.
	IssueRuns(ctx context.Context, issueID string, limit int) ([]domain.IssueRun, error)
	// DeleteLabel removes a label from the project and from its cards.
	DeleteLabel(ctx context.Context, projectID, id string) error

	// SourceOfIssue is the issue a card was imported from (KIN-252); domain.ErrNotFound for a card made here.
	SourceOfIssue(ctx context.Context, issueID string) (domain.IssueSource, error)
	// CardStamp is what the agent would read of the card: its version, comments and files (KIN-385).
	CardStamp(ctx context.Context, issueID string) (domain.CardStamp, error)

	// IssueByRequestKey finds the card a creator's submission made in the project (KIN-397); domain.ErrNotFound.
	IssueByRequestKey(ctx context.Context, projectID, createdBy, key string) (domain.Issue, error)
	// ForgetIssueRequestKey lets go of the key of the card's submission (past its window).
	ForgetIssueRequestKey(ctx context.Context, issueID string) error
}

// TxRunner runs fn in one database transaction; repositories called with fn's ctx join it.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// ProjectInfo is what the tracker needs of a project to set up its board.
type ProjectInfo struct {
	Slug     string
	YouTrack bool // bound to a YouTrack project: its provider starts as youtrack
}

// LinkedProjects finds the YouTrack project linked to a project: domain.ErrImportUnlinked, ErrSourceNotConnected.
type LinkedProjects interface {
	LinkedProject(ctx context.Context, projectID string) (domain.ImportProject, error)
}

// ProjectCatalog looks projects up for the lazy tracker bootstrap (domain.ErrNotFound for an unknown project).
type ProjectCatalog interface {
	Project(ctx context.Context, id string) (ProjectInfo, error)
}

// People resolves the users a card names (assignee, author) through the identity and projects contexts.
type People interface {
	// Names maps user ids to logins; unknown ids are left out.
	Names(ctx context.Context, ids []string) (map[string]string, error)
	// CanAssign reports whether the user may be a card's assignee: an enabled account that sees the project.
	CanAssign(ctx context.Context, projectID, userID string) (bool, error)
}

// Repositories lists the project's repositories ("owner/name") a card may name (KIN-325).
type Repositories interface {
	Repositories(ctx context.Context, projectID string) ([]string, error)
}

// TaskCanceller is implemented by a Workflow adapter that can cancel a card's task: a move to
// backlog/todo/done with cancelTask (RFC §3.5). Without it such a move is refused with domain.ErrActiveTask.
type TaskCanceller interface {
	CancelForIssue(ctx context.Context, issueID string, actor projects.Actor) error
}

// TaskLookup is implemented by a Workflow adapter that reads tasks by their own id (KIN-246): a card's previous runs
// are no longer linked to it. Unknown tasks are left out.
type TaskLookup interface {
	TasksByID(ctx context.Context, taskIDs []string) (map[string]TaskSummary, error)
}

// Access resolves an actor's standing in a project (the projects context): CanView, CanEditIssues,
// CanManageTracker, CanStartAgent.
type Access interface {
	Access(ctx context.Context, actor projects.Actor, projectID string) (projects.Access, error)
}

// AuditLog records audit events in the caller's transaction (KIN-16).
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// TaskSummary is what a card shows of its workflow task.
type TaskSummary struct {
	TaskID      string
	State       string // workflow TaskState
	BlockReason string // workflow WaitReason while BLOCKED
	BlockedAt   time.Time
	UpdatedAt   time.Time
}

// RunRequest starts the agent for a card (POST /api/issues/{key}/run or an auto-run column).
type RunRequest struct {
	ProjectID string
	IssueID   string
	IssueKey  string // "<KEY>-<n>": the workflow task's IssueRef (provider local)
	Title     string
	// Repository is the one chosen on the card; "" = the project's main one (KIN-325).
	Repository string
	Actor      projects.Actor
	// Force: the Owner starts despite open blocked-by cards (owner decision §12-5); audited as KindRunForced.
	Force bool
}

// Workflow is the tracker's view of the workflow context (adapter in internal/tracker/adapters/workflow,
// KIN-242). A card has at most one workflow task (tasks.local_issue_id); a second run of a failed or cancelled task
// is the existing task's retry.
type Workflow interface {
	// StartForIssue creates (or retries) the card's task with IssueRef{local, IssueKey} and starts planning.
	StartForIssue(ctx context.Context, r RunRequest) (taskID string, err error)
	// Tasks returns the workflow task of each card that has one, keyed by card id.
	Tasks(ctx context.Context, issueIDs []string) (map[string]TaskSummary, error)
	// ActiveTasks lists the project's workflow tasks in a non-terminal state (the provider switch refuses while
	// there are any: owner decision §12-3, domain.ErrActiveTasks).
	ActiveTasks(ctx context.Context, projectID string) ([]string, error)
}

// AutoRunner starts the agent when a card enters the project's auto-run column (KIN-242 implements it: it checks
// the assignee, the actor's right to run and the blockers). It runs in the move's transaction.
type AutoRunner interface {
	AutoRun(ctx context.Context, a projects.Actor, s domain.Settings, i domain.Issue) error
}
