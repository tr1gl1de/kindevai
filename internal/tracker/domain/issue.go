package domain

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Issue is a card of the local tracker (RFC §3.4): the unit of work people and agents track; not every card runs
// AI. Its workflow task, if any, links back through tasks.local_issue_id.
type Issue struct {
	ID              string
	ProjectID       string
	Number          int // the key is "<project key>-<Number>"
	ColumnID        string
	Rank            Rank
	Title           string
	Description     string // Markdown, untrusted
	Priority        Priority
	Assignee        Assignee
	Labels          []string // label ids
	EstimateMinutes *int     // nil: no estimate
	BlockedNote     string   // why it sits in a blocked column (manual blocker)
	Repository      string   // where the agent starts ("owner/name"; "": the project's main repository, KIN-325)
	CreatedBy       string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int64 // optimistic concurrency, maintained by the repository
	// RequestKey is the key of the submission that created the card (KIN-397, platform/requestkey); "": none. It is
	// written with the card and only read to find it again.
	RequestKey string
}

// MaxRepositoryLen bounds a repository's "owner/name".
const MaxRepositoryLen = 200

// IssueInput is the editable part of a card.
type IssueInput struct {
	Title           string
	Description     string
	Priority        Priority // "" = normal
	Assignee        Assignee
	Labels          []string
	EstimateMinutes *int
	BlockedNote     string
	Repository      string
}

// NewIssue validates the input and returns a new card at the given place.
func NewIssue(id, projectID string, number int, columnID string, rank Rank, in IssueInput, createdBy string,
	now time.Time) (Issue, error) {
	i := Issue{ID: id, ProjectID: projectID, Number: number, ColumnID: columnID, Rank: rank, CreatedBy: createdBy,
		CreatedAt: now}
	if err := i.Edit(in, now); err != nil {
		return Issue{}, err
	}
	return i, nil
}

// Edit replaces the editable fields after validating them.
func (i *Issue) Edit(in IssueInput, now time.Time) error {
	next := *i
	next.Title, next.Description = strings.TrimSpace(in.Title), in.Description
	next.Priority, next.Assignee = in.Priority, in.Assignee
	if next.Priority == "" {
		next.Priority = PriorityNormal
	}
	next.Labels, next.EstimateMinutes = slices.Clone(in.Labels), in.EstimateMinutes
	next.BlockedNote, next.Repository, next.UpdatedAt = strings.TrimSpace(in.BlockedNote), in.Repository, now
	if err := next.Validate(); err != nil {
		return err
	}
	*i = next
	return nil
}

// Validate checks the card's invariants (the schema checks the same bounds).
func (i Issue) Validate() error {
	switch {
	case i.ProjectID == "":
		return invalid("projectId", "project_required")
	case i.Number < 1:
		return invalid("number", "number")
	case i.ColumnID == "":
		return invalid("columnId", "column_required")
	}
	if err := i.Rank.Validate(); err != nil {
		return err
	}
	if !singleLine(strings.TrimSpace(i.Title), MaxTitleLen) {
		return invalid("title", "title_format")
	}
	if len(i.Description) > MaxDescriptionBytes {
		return invalid("description", "description_too_long")
	}
	if !printable(i.Description, utf8.RuneCountInString(i.Description)) {
		return invalid("description", "description_format")
	}
	if !i.Priority.Valid() {
		return invalid("priority", "priority")
	}
	if err := i.Assignee.Validate(); err != nil {
		return err
	}
	if len(i.Labels) > MaxLabels {
		return invalid("labels", "too_many_labels")
	}
	seen := make(map[string]bool, len(i.Labels))
	for _, l := range i.Labels {
		if l == "" || seen[l] {
			return invalid("labels", "duplicate_label")
		}
		seen[l] = true
	}
	if i.EstimateMinutes != nil && *i.EstimateMinutes < 0 {
		return invalid("estimateMinutes", "estimate")
	}
	if !printable(i.BlockedNote, MaxBlockedNoteLen) {
		return invalid("blockedNote", "blocked_note_format")
	}
	if len(i.Repository) > MaxRepositoryLen || !singleLine(i.Repository, MaxRepositoryLen) && i.Repository != "" {
		return invalid("repository", "repository_not_in_project")
	}
	return nil
}

// Key is the card's human key in a project with key k.
func (i Issue) Key(k Key) IssueKey { return IssueKey{Key: k, Number: i.Number} }

// EventRun is the history field of "the agent started on the card" (KIN-246): New is the workflow task's id, Old how
// it started ("", RunForced or RunAuto).
const (
	EventRun  = "run"
	RunForced = "forced"          // the Owner started it despite open blocking cards
	RunAuto   = "auto_run_column" // the card entered the auto-run column
)

// IssueRun is a workflow task the agent ran (or runs) for a card; its first start.
type IssueRun struct {
	TaskID string
	At     time.Time
	Actor  string // "user:<id>"; "" when the start was not recorded
}

// IssueEvent is one entry of a card's history feed (tracker_issue_events): a changed field.
type IssueEvent struct {
	IssueID string
	At      time.Time
	Actor   string // "user:<id>", "agent" or "system"
	Field   string
	Old     string
	New     string
}
