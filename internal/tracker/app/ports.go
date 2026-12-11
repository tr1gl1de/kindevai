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
	// Respread rewrites the ranks of a column in its current order (after domain.ErrRankExhausted).
	Respread(ctx context.Context, columnID string) error

	Labels(ctx context.Context, projectID string) ([]domain.Label, error)
	SaveLabel(ctx context.Context, l domain.Label) error

	Links(ctx context.Context, issueID string) ([]domain.Link, error)
	AddLink(ctx context.Context, l domain.Link) error
	RemoveLink(ctx context.Context, l domain.Link) error
	// OpenBlockers lists, per card, the cards that block it and are not in a done column.
	OpenBlockers(ctx context.Context, issueIDs []string) (map[string][]string, error)

	Comments(ctx context.Context, issueID string) ([]domain.Comment, error)
	SaveComment(ctx context.Context, c domain.Comment) error

	AppendEvents(ctx context.Context, events []domain.IssueEvent) error
	Events(ctx context.Context, issueID string, limit int) ([]domain.IssueEvent, error)
}

// Access resolves an actor's standing in a project (the projects context): CanView, CanEditIssues,
// CanManageTracker, CanRunIssueAgent.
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
	Actor     projects.Actor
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
