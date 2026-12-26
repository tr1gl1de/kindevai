package domain

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The board of a linked YouTrack project (KIN-376): YouTrack stays the source of truth, the panel keeps a copy of what a
// board shows and nothing else. Descriptions, comments and attachments are never part of the copy. Every text is
// untrusted: it only ever becomes text on a screen.

// BoardAccess says who sees the board. The copy holds what the token's user sees in YouTrack, which may be more than a
// member of the project may see there, so the Owner decides.
type BoardAccess string

const (
	BoardForOwner   BoardAccess = "owner"
	BoardForMembers BoardAccess = "members" // the Owner and everybody in the project
)

// NewBoardAccess validates a choice; "" is the closed one.
func NewBoardAccess(s string) (BoardAccess, error) {
	switch a := BoardAccess(s); a {
	case "":
		return BoardForOwner, nil
	case BoardForOwner, BoardForMembers:
		return a, nil
	}
	return "", invalid("boardAccess", "board_access_unknown")
}

// BoardSource is where a board's columns come from.
type BoardSource string

const (
	BoardFromAgile  BoardSource = "agile"  // the project's agile board
	BoardFromField  BoardSource = "field"  // the values of its state field
	BoardFromIssues BoardSource = "issues" // neither can be read: the states its issues have
)

// Bounds of a board and its copy.
const (
	MaxBoardIssues  = 10_000 // the most recently changed ones are kept
	MaxBoardColumns = 60
	MaxColumnStates = 60
	MaxBoardText    = 300 // a summary, in characters
	MaxBoardName    = 100 // a state, tag, priority or person, in characters
	MaxBoardTags    = 20
)

// OtherColumn is the id of the column for issues whose state no column has.
const OtherColumn = "other"

// BoardColumn is a column of the board: the states it holds.
type BoardColumn struct {
	ID       string   `json:"id"` // stable while the columns stay the same
	Name     string   `json:"name"`
	States   []string `json:"states"`
	Resolved bool     `json:"resolved"`
	WIPLimit int      `json:"wipLimit,omitempty"`
}

// BoardSchema is the board's shape: the field whose values are the states, and the columns in order.
type BoardSchema struct {
	Source  BoardSource   `json:"source"`
	Field   string        `json:"field"`           // "" when unknown
	Board   string        `json:"board,omitempty"` // the agile board's name
	Columns []BoardColumn `json:"columns"`
}

// Normalize makes a schema read from YouTrack fit to show: bounded one-line names, no empty or repeated states, ids.
func (s BoardSchema) Normalize() BoardSchema {
	out := BoardSchema{Source: s.Source, Field: boardName(s.Field), Board: boardName(s.Board), Columns: []BoardColumn{}}
	seen := map[string]bool{}
	for _, c := range s.Columns {
		if len(out.Columns) == MaxBoardColumns {
			break
		}
		n := BoardColumn{ID: "c" + strconv.Itoa(len(out.Columns)), Name: boardName(c.Name), Resolved: c.Resolved, WIPLimit: max(c.WIPLimit, 0)}
		for _, st := range c.States {
			if st = boardName(st); st == "" || seen[stateKey(st)] || len(n.States) == MaxColumnStates {
				continue
			}
			seen[stateKey(st)] = true
			n.States = append(n.States, st)
		}
		if len(n.States) == 0 {
			continue
		}
		n.Name = cmp.Or(n.Name, strings.Join(n.States, ", "))
		out.Columns = append(out.Columns, n)
	}
	return out
}

func stateKey(s string) string { return strings.ToLower(s) }

// ColumnOf returns the column that holds the state, OtherColumn when none does.
func (s BoardSchema) ColumnOf(state string) string {
	for _, c := range s.Columns {
		if slices.ContainsFunc(c.States, func(x string) bool { return strings.EqualFold(x, state) }) {
			return c.ID
		}
	}
	return OtherColumn
}

// Equal reports the same shape.
func (s BoardSchema) Equal(o BoardSchema) bool {
	return s.Source == o.Source && s.Field == o.Field && s.Board == o.Board &&
		slices.EqualFunc(s.Columns, o.Columns, func(a, b BoardColumn) bool {
			return a.ID == b.ID && a.Name == b.Name && a.Resolved == b.Resolved && a.WIPLimit == b.WIPLimit && slices.Equal(a.States, b.States)
		})
}

// BoardIssue is an issue as the copy keeps it.
type BoardIssue struct {
	ID            string // readable, e.g. "SHOP-7"
	Project       string // short name; not stored
	Summary       string
	State         string
	Priority      string
	AssigneeLogin string
	AssigneeName  string
	Tags          []string
	Updated       int64 // Unix ms
	Resolved      bool
	Restricted    bool // visible to some people only in YouTrack: the panel shows it to the Owner alone
	Links         []BoardLink
}

// Number is the issue's number in its project.
func (i BoardIssue) Number() int64 {
	_, n, _ := strings.Cut(i.ID, "-")
	v, _ := strconv.ParseInt(n, 10, 64)
	return v
}

// Of checks that the issue belongs to the YouTrack project and returns it with bounded one-line texts.
func (i BoardIssue) Of(shortName string) (BoardIssue, bool) {
	id, err := NewIssueID(i.ID)
	if err != nil || id != i.ID || i.Project != shortName || !strings.HasPrefix(id, shortName+"-") || i.Updated <= 0 {
		return BoardIssue{}, false
	}
	i.Summary = clipRunes(OneLine(i.Summary), MaxBoardText)
	i.State, i.Priority = boardName(i.State), boardName(i.Priority)
	i.AssigneeLogin, i.AssigneeName = boardName(i.AssigneeLogin), boardName(i.AssigneeName)
	tags := make([]string, 0, min(len(i.Tags), MaxBoardTags))
	for _, t := range i.Tags {
		if t = boardName(t); t != "" && len(tags) < MaxBoardTags && !slices.Contains(tags, t) {
			tags = append(tags, t)
		}
	}
	i.Tags = tags
	i.Links = ownLinks(id, shortName, i.Links)
	return i, true
}

func boardName(s string) string { return clipRunes(OneLine(s), MaxBoardName) }

func clipRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// BoardProblem is why the last reading failed; the UI says what to do about it.
type BoardProblem string

const (
	ProblemProjectMissing BoardProblem = "project_missing" // no such project, or the token's user cannot see it
	ProblemUnauthorized   BoardProblem = "unauthorized"    // the token is refused, or lacks a right
	ProblemRateLimited    BoardProblem = "rate_limited"
	ProblemUnreachable    BoardProblem = "unreachable"
	ProblemBadResponse    BoardProblem = "bad_response"
	ProblemIssueMissing   BoardProblem = "issue_missing" // an issue's page: deleted, moved, or hidden from the token's user
)

// How often the parts that change rarely are read again.
const (
	BoardSchemaEvery    = time.Hour
	BoardReconcileEvery = 6 * time.Hour
)

// BoardSync is where the copy of one project's issues stands. A pass reads the issues from the newest change back to
// Cursor (0: all of them); it may take several cycles and goes on after a restart.
type BoardSync struct {
	ProjectID string
	ShortName string
	Schema    BoardSchema
	SchemaAt  *time.Time

	Cursor     int64 // everything changed up to here is in the copy; 0 until the first pass is over
	PassSkip   int   // issues the pass under way has read; 0: none is
	PassNewest int64 // the newest change the pass saw at its start: the next Cursor

	ReadyAt      *time.Time // the first pass ended: the board is complete
	SyncedAt     *time.Time // the last pass that ended: how old the copy is
	ReconciledAt *time.Time
	Truncated    bool // YouTrack has more than MaxBoardIssues issues

	CheckedAt *time.Time // the last attempt
	Problem   BoardProblem
	Failures  int        // in a row
	RetryAt   *time.Time // not before this, after a failure
	Version   int64      // grows with every change of what the board shows
}

// Due reports whether the board is to be read at now: a pass under way goes on at once, a failed one waits for RetryAt.
func (b BoardSync) Due(now time.Time, interval time.Duration) bool {
	switch {
	case b.RetryAt != nil:
		return !now.Before(*b.RetryAt)
	case b.PassSkip > 0 || b.CheckedAt == nil:
		return true
	}
	return !now.Before(b.CheckedAt.Add(interval))
}

// SchemaDue reports whether the columns are to be read again.
func (b BoardSync) SchemaDue(now time.Time) bool {
	return b.SchemaAt == nil || now.Sub(*b.SchemaAt) >= BoardSchemaEvery
}

// UseSchema takes a schema just read. Issues hold the value of the schema's field, so another field means reading them all
// again.
func (b *BoardSync) UseSchema(s BoardSchema, now time.Time) {
	if b.Schema.Field != s.Field {
		b.Restart()
	}
	if !b.Schema.Equal(s) {
		b.Version++
	}
	b.Schema, b.SchemaAt = s, &now
}

// Restart has the next pass read every issue again.
func (b *BoardSync) Restart() { b.Cursor, b.PassSkip, b.PassNewest = 0, 0, 0 }

// Advance takes a page of a pass (newest change first) and reports whether the pass is over. full: the page had as many
// issues as were asked for. limit: how many issues the copy keeps (MaxBoardIssues); a pass that has read so many has seen
// all of them, whatever the cursor says.
func (b *BoardSync) Advance(page []BoardIssue, full bool, limit int, now time.Time) (done bool) {
	if b.PassSkip == 0 {
		b.PassNewest = b.Cursor
		if len(page) > 0 {
			b.PassNewest = max(b.PassNewest, page[0].Updated)
		}
	}
	b.PassSkip += len(page)
	first := b.Cursor == 0
	switch {
	case !full:
		done = true
		if first {
			b.Truncated = false
		}
	case page[len(page)-1].Updated < b.Cursor:
		done = true
	case b.PassSkip >= limit:
		done, b.Truncated = true, true
	}
	if !done {
		return false
	}
	b.Cursor, b.PassSkip, b.PassNewest = b.PassNewest, 0, 0
	b.SyncedAt = &now
	if b.ReadyAt == nil {
		b.ReadyAt = &now
	}
	return true
}

// Succeeded ends an attempt without a problem.
func (b *BoardSync) Succeeded(now time.Time) {
	b.CheckedAt, b.Problem, b.Failures, b.RetryAt = &now, "", 0, nil
}

// Failed ends an attempt that YouTrack refused or did not answer; what was read stays.
func (b *BoardSync) Failed(p BoardProblem, now, retryAt time.Time) {
	b.CheckedAt, b.Problem, b.RetryAt = &now, p, &retryAt
	b.Failures++
}
