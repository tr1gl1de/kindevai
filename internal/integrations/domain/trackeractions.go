package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Tracker actions (KIN-477): the agent has no YouTrack token. It hands the Control Plane a structured list of what it
// wants done to issues of its project — close one, move its stage, comment — with a commit as evidence; the Control
// Plane checks every action and applies the ones it accepts through the write-back outbox as the integration user. The
// list is untrusted input: its scope (task, project, repository) never comes from it, and nothing in it can name
// another project or carry a YouTrack command.

// TrackerActionKind is what an action asks for.
type TrackerActionKind string

const (
	TrackerClose   TrackerActionKind = "close"   // set the state the project maps COMPLETED to
	TrackerStage   TrackerActionKind = "stage"   // set one of the project's mapped states
	TrackerComment TrackerActionKind = "comment" // post a comment
	// TrackerReport is the record of a whole report refused before its actions were read (malformed, too large).
	TrackerReport TrackerActionKind = "report"
)

// TrackerActionStatus is where an action stands.
type TrackerActionStatus string

const (
	TrackerPending  TrackerActionStatus = "pending"  // accepted, waiting for the delivery's checks
	TrackerApplied  TrackerActionStatus = "applied"  // its writes are in the write-back outbox (or nothing had to change)
	TrackerRejected TrackerActionStatus = "rejected" // Reason says why
)

// Bounds of a report.
const (
	TrackerActionsVersion  = 1
	MaxTrackerActionsBytes = 16 << 10
	MaxTrackerActions      = 10 // per report
	MaxTaskTrackerActions  = 50 // per task, all reports together
	MaxTrackerText         = 4 << 10
)

// TrackerAction is one action of a report. Rejected is the stable reason it is refused ("" while it stands).
type TrackerAction struct {
	Index    int // its place in the report
	Kind     TrackerActionKind
	Issue    string
	Stage    string
	Commit   string // lowercase hex SHA-1 or SHA-256
	Text     string
	Rejected string
}

var commitRE = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// Key is the action's idempotency key within the task: the same action asked for again (a repeated report, a later
// attempt) is the same action.
func (a TrackerAction) Key(taskID string) string {
	h := sha256.New()
	for _, s := range []string{string(a.Kind), a.Issue, a.Stage, a.Commit, a.Text} {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	return "tracker/" + taskID + "/" + hex.EncodeToString(h.Sum(nil)[:12])
}

type trackerReport struct {
	Version *int              `json:"version"`
	Actions []json.RawMessage `json:"actions"`
}

type trackerItem struct {
	Kind   string `json:"kind"`
	Issue  string `json:"issue"`
	Stage  string `json:"stage"`
	Commit string `json:"commit"`
	Text   string `json:"text"`
}

// strict decodes one JSON value into v: unknown fields and trailing data are errors.
func strict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	var extra json.RawMessage
	if dec.Decode(&extra) == nil {
		return errors.New("trailing data")
	}
	return nil
}

// ParseTrackerActions reads a report for the project whose YouTrack short name is shortName. A report that is not
// well formed is a ValidationError (field trackerActions, code too_large | malformed | version); otherwise every
// action comes back, the ones that cannot stand with their Rejected reason.
func ParseTrackerActions(raw []byte, shortName string) ([]TrackerAction, error) {
	if len(raw) > MaxTrackerActionsBytes {
		return nil, invalid("trackerActions", "too_large")
	}
	var r trackerReport
	if !utf8.Valid(raw) || strict(raw, &r) != nil {
		return nil, invalid("trackerActions", "malformed")
	}
	if r.Version == nil || *r.Version != TrackerActionsVersion {
		return nil, invalid("trackerActions", "version")
	}
	out := make([]TrackerAction, 0, len(r.Actions))
	seen := map[string]bool{}
	for i, item := range r.Actions {
		a := parseTrackerAction(item, shortName)
		a.Index = i
		switch {
		case a.Rejected != "":
		case i >= MaxTrackerActions:
			a.Rejected = "too_many"
		case seen[a.Key("")]:
			a.Rejected = "duplicate"
		default:
			seen[a.Key("")] = true
		}
		out = append(out, a)
	}
	return out, nil
}

func parseTrackerAction(raw json.RawMessage, shortName string) TrackerAction {
	var it trackerItem
	if err := strict(raw, &it); err != nil {
		if strings.Contains(err.Error(), "unknown field") {
			return TrackerAction{Rejected: "unknown_field"}
		}
		return TrackerAction{Rejected: "malformed"}
	}
	a := TrackerAction{Kind: TrackerActionKind(it.Kind), Issue: clipRunes(OneLine(it.Issue), 64),
		Stage: it.Stage, Commit: strings.ToLower(strings.TrimSpace(it.Commit)), Text: strings.TrimSpace(it.Text)}
	a.Rejected = a.check(shortName)
	if a.Rejected != "" { // keep what is stored of a refused action short and printable
		a.Stage, a.Text = clipRunes(OneLine(a.Stage), MaxBoardName), clipRunes(a.Text, 200)
		if !commitRE.MatchString(a.Commit) {
			a.Commit = clipRunes(OneLine(a.Commit), 64)
		}
	}
	return a
}

func (a *TrackerAction) check(shortName string) string {
	if !slices.Contains([]TrackerActionKind{TrackerClose, TrackerStage, TrackerComment}, a.Kind) {
		a.Kind = ""
		return "kind"
	}
	id, err := NewIssueID(a.Issue)
	if err != nil {
		return "issue_format"
	}
	a.Issue = id
	if prefix, _, _ := strings.Cut(id, "-"); shortName == "" || prefix != strings.ToUpper(shortName) {
		return "other_project"
	}
	switch a.Kind {
	case TrackerStage:
		if strings.TrimSpace(a.Stage) == "" {
			return "stage_required"
		}
		if len(a.Stage) > maxStateValue || OneLine(a.Stage) != a.Stage || strings.ContainsAny(a.Stage, "{}") ||
			strings.TrimSpace(a.Stage) != a.Stage {
			return "stage_format"
		}
	case TrackerClose, TrackerComment:
		if a.Stage != "" {
			return "unexpected_stage"
		}
	}
	switch {
	case a.Commit == "" && a.Kind != TrackerComment:
		return "commit_required"
	case a.Commit != "" && !commitRE.MatchString(a.Commit):
		return "commit_format"
	case a.Kind == TrackerComment && a.Text == "":
		return "text_required"
	case len(a.Text) > MaxTrackerText:
		return "text_too_long"
	}
	return ""
}

// TrackerTransition decides a close or stage action against the issue as YouTrack has it now: the target state, or
// why not. Only the states the project maps its task states to may be set (the Owner chose them for the platform);
// close is the COMPLETED one. A resolved issue is not reopened, and when the board's columns are known a move goes
// forward only. "unchanged": the issue is there already, nothing is written. A comment always passes.
func TrackerTransition(a TrackerAction, cur BoardIssue, m StateMap, s BoardSchema) (target, code string) {
	switch a.Kind {
	case TrackerComment:
		return "", ""
	case TrackerClose:
		if target = m["COMPLETED"]; target == "" {
			return "", "close_not_mapped"
		}
	case TrackerStage:
		for _, v := range m {
			if strings.EqualFold(v, a.Stage) {
				target = v
			}
		}
		if target == "" {
			return "", "stage_not_allowed"
		}
	default:
		return "", "kind"
	}
	if strings.EqualFold(cur.State, target) || a.Kind == TrackerClose && cur.Resolved {
		return "", "unchanged"
	}
	from, to := columnIndex(s, cur.State), columnIndex(s, target)
	if cur.Resolved && (to < 0 || !s.Columns[to].Resolved) {
		return "", "reopen_refused"
	}
	if from >= 0 && to >= 0 && to < from {
		return "", "backward_refused"
	}
	return target, ""
}

func columnIndex(s BoardSchema, state string) int {
	return slices.IndexFunc(s.Columns, func(c BoardColumn) bool {
		return slices.ContainsFunc(c.States, func(v string) bool { return strings.EqualFold(v, state) })
	})
}

// TrackerNote is the comment an applied action posts on its issue: who asked (the agent of the task), what was
// done, the evidence, and the agent's own words (untrusted text, already masked).
func TrackerNote(a TrackerAction, taskID, branch, target string) string {
	var b strings.Builder
	b.WriteString("Agent of task " + taskID + ": ")
	switch a.Kind {
	case TrackerClose:
		b.WriteString("closed (" + target + ")")
	case TrackerStage:
		b.WriteString("moved to " + target)
	default:
		b.WriteString("comment")
	}
	if a.Commit != "" {
		b.WriteString(". Evidence: commit " + a.Commit)
		if branch != "" {
			b.WriteString(" on " + branch)
		}
	}
	b.WriteString(".")
	if a.Text != "" {
		b.WriteString("\n\n" + a.Text)
	}
	return b.String()
}

// TrackerActionRecord is an action as the Control Plane keeps it: the run it came from (as the Control Plane knows it,
// never as the report says), the action and where it stands.
type TrackerActionRecord struct {
	Key        string
	TaskID     string
	StepID     string
	Fence      int64
	RunnerID   string
	ProjectID  string
	Repository string // "owner/name" of the step
	Action     TrackerAction
	Status     TrackerActionStatus
	Reason     string // why it was rejected, or "unchanged" for an applied action that changed nothing
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
