// Package httpapi is the tracker's HTTP API (RFC KB KIN-A-34 §7; conventions of /api: JSON, errors
// {error, message, field}, access checked in the app layer). KIN-240 fixes the wire models; the handlers come with
// KIN-241/242. The models are mirrored by web/src/api/types.ts and pinned by the golden files in testdata/, which
// the web test web/src/api/tracker.contract.test.ts compares with the TypeScript types.
package httpapi

import "time"

// IssueRefView is the tracker issue a workflow task came from (TaskView.issue): provider youtrack or local, the
// human key, and a link (the YouTrack issue or /issues/<key>) when one is known.
type IssueRefView struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	Href     string `json:"href,omitempty"`
}

// ColumnView is a board column; Count is the number of its cards (before filters), WIPLimit 0 = none.
type ColumnView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
	Category string `json:"category"` // backlog | todo | in_progress | review | blocked | done
	WIPLimit int    `json:"wipLimit,omitempty"`
	Count    int    `json:"count"`
}

// LabelView is a project label.
type LabelView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// IssueTaskView is the workflow task of a card.
type IssueTaskView struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	BlockReason string `json:"blockReason,omitempty"`
}

// IssueCardView is a card on the board (no description).
type IssueCardView struct {
	ID              string         `json:"id"`
	Key             string         `json:"key"` // "<KEY>-<number>"
	Number          int            `json:"number"`
	ColumnID        string         `json:"columnId"`
	Rank            string         `json:"rank"`
	Title           string         `json:"title"`
	Priority        string         `json:"priority"`           // critical | high | normal | low
	Assignee        string         `json:"assignee,omitempty"` // "agent" | "user:<id>"
	AssigneeName    string         `json:"assigneeName,omitempty"`
	LabelIDs        []string       `json:"labelIds"`
	EstimateMinutes *int           `json:"estimateMinutes,omitempty"`
	BlockedNote     string         `json:"blockedNote,omitempty"`
	Repository      string         `json:"repository,omitempty"` // where the agent starts; none: the project's main one
	BlockedBy       []string       `json:"blockedBy,omitempty"`  // keys of open (not done) cards blocking this one
	Blocks          []string       `json:"blocks,omitempty"`     // keys of open cards this open one blocks, on the board only (KIN-278)
	Relations       *RelationsView `json:"relations,omitempty"`  // the links in numbers, on the board only (KIN-688)
	Task            *IssueTaskView `json:"task,omitempty"`
	// Blockers is what holds the card now, on the board only (KIN-244; GET /api/blockers has the details).
	Blockers  []CardBlockerView `json:"blockers,omitempty"`
	UpdatedAt time.Time         `json:"updatedAt"`
	Version   int64             `json:"version"`
}

// CardBlockerView is one thing that holds a card, as the board shows it.
type CardBlockerView struct {
	Kind      string         `json:"kind"`
	Since     time.Time      `json:"since"`
	Who       BlockerWhoView `json:"who"`
	Action    string         `json:"action"`
	BlockedBy string         `json:"blockedBy,omitempty"` // dependency: the blocking card's key
}

// BoardView is GET /api/projects/{id}/board; Version is the board's ETag (304 while unchanged).
type BoardView struct {
	ProjectID string          `json:"projectId"`
	Provider  string          `json:"provider"`
	Version   int64           `json:"version"`
	Columns   []ColumnView    `json:"columns"`
	Issues    []IssueCardView `json:"issues"`
	Labels    []LabelView     `json:"labels"`
	// DoneTruncated: done columns show only their newest cards (RFC §6).
	DoneTruncated bool `json:"doneTruncated"`
	// YouTrackProject: an archived board (provider youtrack) points to the linked project, if there is one (KIN-261).
	YouTrackProject *LinkedProjectView `json:"youtrackProject,omitempty"`
}

// LinkedProjectView is the YouTrack project a project's tasks come from.
type LinkedProjectView struct {
	Key  string `json:"key"`
	Href string `json:"href"`
}

// LinkedIssueView is the other end of a link.
type LinkedIssueView struct {
	ID    string `json:"id"`
	Key   string `json:"key"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

// LinkView is a link seen from the card: it blocks the other card, is blocked by it, is its parent, is its subtask, or
// relates to it.
type LinkView struct {
	Kind  string          `json:"kind"` // blocks | blocked_by | parent | subtask | relates
	Issue LinkedIssueView `json:"issue"`
}

// IssueView is GET /api/issues/{key}: the card with its description and links.
type IssueView struct {
	IssueCardView
	ProjectID     string     `json:"projectId"`
	Description   string     `json:"description"`
	CreatedBy     string     `json:"createdBy,omitempty"`
	CreatedByName string     `json:"createdByName,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	Links         []LinkView `json:"links"`
	CanRun        bool       `json:"canRun"`    // the viewer may start the agent (Owner / project admin)
	CanManage     bool       `json:"canManage"` // the viewer may delete the card
	// RunVersion is what the viewer sees of the card (fields, comments, files); "Run with agent" sends it back as
	// version, and a card that changed since is 409 card_changed (KIN-385).
	RunVersion string `json:"runVersion"`
	// Provider youtrack: the card is in an archive, nobody changes it (KIN-261); canRun and canManage are false.
	Provider        string             `json:"provider"`
	YouTrackProject *LinkedProjectView `json:"youtrackProject,omitempty"`
	// Source is the YouTrack issue an imported card was made from (KIN-252).
	Source *IssueRefView `json:"source,omitempty"`
}

// CommentView is a comment on a card; a deleted one keeps its place without its body.
type CommentView struct {
	ID         string     `json:"id"`
	AuthorKind string     `json:"authorKind"` // user | agent | system
	AuthorID   string     `json:"authorId,omitempty"`
	AuthorName string     `json:"authorName,omitempty"`
	TaskID     string     `json:"taskId,omitempty"`
	Body       string     `json:"body"`
	CreatedAt  time.Time  `json:"createdAt"`
	EditedAt   *time.Time `json:"editedAt,omitempty"`
	Deleted    bool       `json:"deleted"`
}

// IssueEventView is one entry of a card's history.
type IssueEventView struct {
	At    time.Time `json:"at"`
	Actor string    `json:"actor"`
	Field string    `json:"field"`
	Old   string    `json:"old"`
	New   string    `json:"new"`
	// The names behind the ids (KIN-246): the actor's login; for assignee, labels and column events the old and new
	// values as people know them.
	ActorName string `json:"actorName,omitempty"`
	OldText   string `json:"oldText,omitempty"`
	NewText   string `json:"newText,omitempty"`
}

// IssueRunView is one entry of GET /api/issues/{key}/runs (KIN-246): a workflow task the agent ran for the card, with
// its state now. Current is the card's own task; a later run of a finished card leaves the others behind.
type IssueRunView struct {
	TaskID        string     `json:"taskId"`
	State         string     `json:"state"`
	BlockReason   string     `json:"blockReason,omitempty"`
	Current       bool       `json:"current"`
	StartedAt     *time.Time `json:"startedAt,omitempty"` // absent: the start was not recorded
	StartedBy     string     `json:"startedBy,omitempty"`
	StartedByName string     `json:"startedByName,omitempty"`
}

// TrackerSettingsView is GET|PUT /api/projects/{id}/tracker.
type TrackerSettingsView struct {
	ProjectID       string            `json:"projectId"`
	Provider        string            `json:"provider"` // local | youtrack
	Key             string            `json:"key"`
	KeyLocked       bool              `json:"keyLocked"` // the project has cards
	Version         int64             `json:"version"`   // the settings token; PUT sends it back (409 when stale)
	AutoRunColumnID string            `json:"autoRunColumnId,omitempty"`
	StateMap        map[string]string `json:"stateMap"` // workflow task state -> column category: the project's overrides
	// DefaultStateMap applies to the states without an override; a state absent here leaves the card in place.
	DefaultStateMap map[string]string `json:"defaultStateMap"`
	Columns         []ColumnView      `json:"columns"`
}

// CreateIssueRequest is POST /api/projects/{id}/issues; no column means the first backlog/todo column.
type CreateIssueRequest struct {
	Title           string   `json:"title"`
	Description     string   `json:"description,omitempty"`
	ColumnID        string   `json:"columnId,omitempty"`
	Priority        string   `json:"priority,omitempty"`
	Assignee        string   `json:"assignee,omitempty"`
	LabelIDs        []string `json:"labelIds,omitempty"`
	EstimateMinutes *int     `json:"estimateMinutes,omitempty"`
	Repository      string   `json:"repository,omitempty"`
	// RequestKey is the form submission's key (KIN-397): a retry with it answers with the card the first try created.
	RequestKey string `json:"requestKey,omitempty"`
}

// PatchIssueRequest is PATCH /api/issues/{key}: absent fields stay; Version is required (409 when stale).
type PatchIssueRequest struct {
	Version         int64     `json:"version"`
	Title           *string   `json:"title,omitempty"`
	Description     *string   `json:"description,omitempty"`
	Priority        *string   `json:"priority,omitempty"`
	Assignee        *string   `json:"assignee,omitempty"`
	LabelIDs        *[]string `json:"labelIds,omitempty"`
	EstimateMinutes *int      `json:"estimateMinutes,omitempty"` // -1 clears it
	BlockedNote     *string   `json:"blockedNote,omitempty"`
	Repository      *string   `json:"repository,omitempty"` // "" clears it
}

// MoveIssueRequest is POST /api/issues/{key}/move: the card goes to the column between afterId and beforeId (none:
// the end). Moving a card with an active task to backlog/todo/done needs CancelTask (RFC §3.5), otherwise 409.
type MoveIssueRequest struct {
	ColumnID   string `json:"columnId"`
	AfterID    string `json:"afterId,omitempty"`
	BeforeID   string `json:"beforeId,omitempty"`
	Version    int64  `json:"version"`
	CancelTask bool   `json:"cancelTask,omitempty"`
}

// RunIssueRequest is POST /api/issues/{key}/run; Force (Owner only) starts despite open blocked-by cards.
type RunIssueRequest struct {
	Force bool `json:"force,omitempty"`
	// Version is the card's runVersion the person saw (KIN-385); a card that changed since is 409 card_changed.
	// Omitted: no check (API clients that show no card).
	Version string `json:"version,omitempty"`
}

// RunIssueResponse names the started (or retried) workflow task.
type RunIssueResponse struct {
	TaskID string `json:"taskId"`
}

// AddLinkRequest is POST /api/issues/{key}/links (DELETE takes the same body).
type AddLinkRequest struct {
	Kind     string `json:"kind"` // blocks | blocked_by | parent | subtask | relates
	IssueKey string `json:"issueKey"`
}

// CommentRequest is POST /api/issues/{key}/comments and PATCH …/comments/{id}.
type CommentRequest struct {
	Body string `json:"body"`
}

// ColumnRequest is one column of PUT /api/projects/{id}/tracker: an existing column keeps its id, a new one has
// none; the position is the column's place in the list. WIPLimit 0 = no limit.
type ColumnRequest struct {
	ID       string `json:"id,omitempty"`
	Name     string `json:"name"`
	Category string `json:"category"`
	WIPLimit int    `json:"wipLimit,omitempty"`
}

// TrackerSettingsRequest is PUT /api/projects/{id}/tracker (Owner / project admin): the whole configuration.
// Columns left out are deleted (only empty ones); the key changes only while the project has no cards; Version is
// the settings token read with them (required; 409 when stale).
type TrackerSettingsRequest struct {
	Version         int64             `json:"version"`
	Provider        string            `json:"provider"`
	Key             string            `json:"key"`
	AutoRunColumnID string            `json:"autoRunColumnId,omitempty"`
	StateMap        map[string]string `json:"stateMap,omitempty"`
	Columns         []ColumnRequest   `json:"columns"`
}

// LabelRequest is POST /api/projects/{id}/labels and PATCH …/labels/{labelId}.
type LabelRequest struct {
	Name  string `json:"name"`
	Color string `json:"color"` // #rrggbb, lower case
}

// CardAttachmentView is one file of a card (KIN-250): the plan chat's attachment shape plus its uploader. A purged
// one (purgedAt, purgeReason task_finished | card_done | expired | deleted) keeps its metadata; its download is 410.
type CardAttachmentView struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Size         int64      `json:"size"`
	ContentType  string     `json:"contentType"`
	Kind         string     `json:"kind"` // image | video | text | document | archive
	CreatedAt    time.Time  `json:"createdAt"`
	UploadedBy   string     `json:"uploadedBy"`
	UploaderName string     `json:"uploaderName,omitempty"`
	PurgedAt     *time.Time `json:"purgedAt,omitempty"`
	PurgeReason  string     `json:"purgeReason,omitempty"`
	CanDelete    bool       `json:"canDelete"`
}

// CardAttachmentLimitsView bounds a card's files.
type CardAttachmentLimitsView struct {
	MaxFileBytes int64 `json:"maxFileBytes"`
	MaxCardBytes int64 `json:"maxCardBytes"`
	MaxCardFiles int   `json:"maxCardFiles"`
}

// CardAttachmentsView is GET /api/issues/{key}/attachments.
type CardAttachmentsView struct {
	Attachments []CardAttachmentView     `json:"attachments"`
	Limits      CardAttachmentLimitsView `json:"limits"`
	CanUpload   bool                     `json:"canUpload"`
}

// AttachmentErrorBody refuses a file: error is the code (file_too_large | card_too_large | too_many_files |
// unsupported_type | empty_file | quota_exceeded | upload_busy), limit the limit reached.
type AttachmentErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Limit   int64  `json:"limit,omitempty"`
}

// RelationsView is a card's links in numbers (KIN-688); absent when there is nothing to count.
type RelationsView struct {
	BlockedBy int           `json:"blockedBy,omitempty"` // open cards blocking it
	Blocks    int           `json:"blocks,omitempty"`    // open cards it blocks while it is open
	Subtasks  *SubtasksView `json:"subtasks,omitempty"`
	Parent    bool          `json:"parent,omitempty"` // it is a subtask
}

// SubtasksView is how many of a card's subtasks are done.
type SubtasksView struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}
