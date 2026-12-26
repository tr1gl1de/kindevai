// Package domain is the tracker bounded context (epic KIN-237, RFC KB KIN-A-34): the local kanban tracker's
// issues (cards), columns, labels, links, comments and per-project settings. Pure Go, no I/O.
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	// ErrNotFound: no such issue, column, label, comment or settings.
	ErrNotFound = errors.New("not found")
	// ErrConflict: the aggregate changed since it was loaded (optimistic concurrency, HTTP 409).
	ErrConflict = errors.New("concurrent modification")
	// ErrLinkCycle: the blocks link would close a cycle of blocked-by dependencies.
	ErrLinkCycle = errors.New("blocks link would create a cycle")
	// ErrHasParent: the card is a subtask of another card already; it has one parent at most.
	ErrHasParent = errors.New("the card already has a parent")
	// ErrParentCycle: the parent link would put a card above itself.
	ErrParentCycle = errors.New("parent link would create a cycle")
	// ErrColumnNotEmpty: only an empty column may be deleted.
	ErrColumnNotEmpty = errors.New("column is not empty")
	// ErrKeyLocked: the project key changes only while the project has no cards.
	ErrKeyLocked = errors.New("project key is locked once the project has cards")
	// ErrActiveTasks: the tracker provider switches only while the project has no active workflow tasks
	// (owner decision §12-3).
	ErrActiveTasks = errors.New("project has active tasks")
	// ErrBlockedByOpenIssue: a blocking card is not done, so the agent does not start (owner decision §12-5);
	// the Owner may override.
	ErrBlockedByOpenIssue = errors.New("blocked by an issue that is not done")
	// ErrForbidden: the actor sees the project but may not do this (HTTP 403).
	ErrForbidden = errors.New("forbidden")
	// ErrKeyTaken: another project already uses the key.
	ErrKeyTaken = errors.New("project key is taken")
	// ErrActiveTask: the card's workflow task is active, so it is not deleted, nor moved to backlog/todo/done
	// without cancelling the task (RFC §3.5).
	ErrActiveTask = errors.New("card has an active agent task")
	// ErrWorkflowUnavailable: the workflow context is not wired (yet), so the tracker cannot tell or change the
	// state of agent tasks.
	ErrWorkflowUnavailable = errors.New("workflow is not available")
	// ErrLinkExists: the two cards are already linked that way.
	ErrLinkExists = errors.New("link exists")
	// ErrTooManyIssues: the project reached MaxIssuesPerProject.
	ErrTooManyIssues = errors.New("project has too many issues")
)

// ValidationError reports invalid input for one field with a stable code (API error {error, message, field}).
type ValidationError struct {
	Field string
	Code  string
}

func (e *ValidationError) Error() string { return fmt.Sprintf("invalid %s: %s", e.Field, e.Code) }

func invalid(field, code string) error { return &ValidationError{Field: field, Code: code} }

// Limits (RFC §3.4, §11).
const (
	MaxTitleLen         = 200      // runes
	MaxDescriptionBytes = 64 << 10 // Markdown
	MaxLabels           = 20       // per card
	MaxLabelNameLen     = 40       // runes
	MaxColumns          = 12       // per board
	MaxColumnNameLen    = 40       // runes
	MaxCommentBytes     = 16 << 10
	MaxBlockedNoteLen   = 1000 // runes
	MaxIssuesPerProject = 10_000
	MaxCommentsPerIssue = 2000
	MaxLinksPerIssue    = 200 // in either direction
)

// printable reports UTF-8 text of at most maxLen runes without control characters other than newline and tab.
func printable(s string, maxLen int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > maxLen {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

func singleLine(s string, maxLen int) bool {
	return s != "" && !strings.ContainsAny(s, "\n\t") && printable(s, maxLen)
}

// Provider is where a project's issues live; a project has exactly one (owner decision §12-2).
type Provider string

const (
	ProviderLocal    Provider = "local"
	ProviderYouTrack Provider = "youtrack"
)

// Valid reports a known provider.
func (p Provider) Valid() bool { return p == ProviderLocal || p == ProviderYouTrack }

// Key is a project's issue key prefix: 2–10 characters, an upper-case letter then upper-case letters or digits.
type Key string

var keyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)

// ParseKey validates a project key.
func ParseKey(s string) (Key, error) {
	if !keyRe.MatchString(s) {
		return "", invalid("key", "key_format")
	}
	return Key(s), nil
}

// KeyFromSlug is the default key of a project (the tracker migration derives it the same way): the slug in upper
// case without dashes, P before a leading digit, at most 10 characters. Callers make it unique.
func KeyFromSlug(slug string) Key {
	s := strings.ToUpper(strings.ReplaceAll(slug, "-", ""))
	if s != "" && s[0] >= '0' && s[0] <= '9' {
		s = "P" + s
	}
	if len(s) > 10 {
		s = s[:10]
	}
	return Key(s)
}

// IssueKey is a card's human key "<KEY>-<number>".
type IssueKey struct {
	Key    Key
	Number int
}

var issueKeyRe = regexp.MustCompile(`^([A-Z][A-Z0-9]{1,9})-([1-9][0-9]{0,9})$`)

// ParseIssueKey parses "<KEY>-<number>".
func ParseIssueKey(s string) (IssueKey, error) {
	m := issueKeyRe.FindStringSubmatch(s)
	if m == nil {
		return IssueKey{}, invalid("key", "issue_key_format")
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return IssueKey{}, invalid("key", "issue_key_format")
	}
	return IssueKey{Key: Key(m[1]), Number: n}, nil
}

func (k IssueKey) String() string { return string(k.Key) + "-" + strconv.Itoa(k.Number) }

// Category is what a column means to the platform: the workflow state map and the blockers read model work on it.
type Category string

const (
	CategoryBacklog    Category = "backlog"
	CategoryTodo       Category = "todo"
	CategoryInProgress Category = "in_progress"
	CategoryReview     Category = "review"
	CategoryBlocked    Category = "blocked"
	CategoryDone       Category = "done"
)

// AllCategories lists the column categories in board order.
var AllCategories = []Category{CategoryBacklog, CategoryTodo, CategoryInProgress, CategoryReview, CategoryBlocked,
	CategoryDone}

// Valid reports a known category.
func (c Category) Valid() bool { return slices.Contains(AllCategories, c) }

// Priority of a card. It orders the agent queue: queued work starts by priority, then first in first out; running
// work is never preempted (owner decision §12-4).
type Priority string

const (
	PriorityCritical Priority = "critical"
	PriorityHigh     Priority = "high"
	PriorityNormal   Priority = "normal"
	PriorityLow      Priority = "low"
)

// AllPriorities lists the priorities, most urgent first.
var AllPriorities = []Priority{PriorityCritical, PriorityHigh, PriorityNormal, PriorityLow}

// Valid reports a known priority.
func (p Priority) Valid() bool { return slices.Contains(AllPriorities, p) }

// Order is the priority's place in the start order (lower starts first); no priority (a task without a card)
// queues as normal.
func (p Priority) Order() int {
	if i := slices.Index(AllPriorities, p); i >= 0 {
		return i
	}
	return slices.Index(AllPriorities, PriorityNormal)
}

// Assignee of a card: nobody, a platform user ("user:<id>") or the agent ("agent": the platform's AI agent under the
// current routing; per-card CLI choice comes later, owner decision §12-6).
type Assignee string

const (
	AssigneeNone  Assignee = ""
	AssigneeAgent Assignee = "agent"
	userPrefix             = "user:"
)

// UserAssignee assigns a platform user.
func UserAssignee(userID string) Assignee { return Assignee(userPrefix + userID) }

// IsAgent reports the agent assignee.
func (a Assignee) IsAgent() bool { return a == AssigneeAgent }

// UserID is the assigned user's id ("" for none or the agent).
func (a Assignee) UserID() string {
	id, _ := strings.CutPrefix(string(a), userPrefix)
	if id == string(a) {
		return ""
	}
	return id
}

// Validate reports a well-formed assignee.
func (a Assignee) Validate() error {
	if a == AssigneeNone || a == AssigneeAgent {
		return nil
	}
	if id := a.UserID(); id == "" || !singleLine(id, 64) || strings.ContainsRune(id, ' ') {
		return invalid("assignee", "assignee")
	}
	return nil
}
