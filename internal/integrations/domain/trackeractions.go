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
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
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

// AwaitingMerge is the reason of a pending action whose evidence commit is not on the integration branch yet (the
// step's pull request is not merged): it is checked again until MaxEvidenceWait after it was asked for.
const AwaitingMerge = "awaiting_merge"

// Bounds of a report.
const (
	TrackerActionsVersion   = 1
	MaxTrackerActionsBytes  = 16 << 10
	MaxTrackerActions       = 10 // per report
	MaxTaskTrackerActions   = 50 // stored per task, rejected ones included, all reports together
	MaxTrackerCommitMessage = 4 << 10
	MaxEvidenceWait         = 7 * 24 * time.Hour
	TrackerRecheckEvery     = 10 * time.Minute
	MaxTrackerText          = 4 << 10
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
// well formed is a ValidationError (field trackerActions, code too_large | malformed | version | too_many); otherwise every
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
	if len(r.Actions) > MaxTrackerActions {
		return nil, invalid("trackerActions", "too_many")
	}
	out := make([]TrackerAction, 0, len(r.Actions))
	seen := map[string]bool{}
	for i, item := range r.Actions {
		a := parseTrackerAction(item, shortName)
		a.Index = i
		if k := a.Key(""); seen[k] {
			a.Rejected = "duplicate"
		} else {
			seen[k] = true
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
		Stage: it.Stage, Commit: strings.ToLower(strings.TrimSpace(it.Commit)), Text: strings.TrimSpace(plaintext.Clean(it.Text))}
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
// close is the COMPLETED one. A resolved issue is not reopened. A stage move fails closed: both states must be on the
// board's columns and the move must go forward; a resolved column other than the COMPLETED mapping is never a stage
// target. "unchanged": the issue is there already, nothing is written. A comment always passes.
func TrackerTransition(a TrackerAction, cur BoardIssue, m StateMap, s BoardSchema) (target, code string) {
	completed := m["COMPLETED"]
	switch a.Kind {
	case TrackerComment:
		return "", ""
	case TrackerClose:
		if target = completed; target == "" {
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
	if cur.Resolved {
		return "", "reopen_refused"
	}
	if a.Kind == TrackerClose {
		return target, ""
	}
	from, to := columnIndex(s, cur.State), columnIndex(s, target)
	switch {
	case from < 0 || to < 0:
		return "", "transition_unknown"
	case s.Columns[to].Resolved && !strings.EqualFold(target, completed):
		return "", "stage_not_allowed"
	case to < from:
		return "", "backward_refused"
	}
	return target, ""
}

func columnIndex(s BoardSchema, state string) int {
	return slices.IndexFunc(s.Columns, func(c BoardColumn) bool {
		return slices.ContainsFunc(c.States, func(v string) bool { return strings.EqualFold(v, state) })
	})
}

// TrackerNote is the comment an applied action posts on its issue: a fixed header written by the platform (who asked,
// what was done, the evidence; every value checked or the Control Plane's own) and the agent's words as literal text in
// a code block. The agent's text is untrusted: control characters and all that a person cannot see (plaintext) are dropped,
// backticks become ˋ so the block cannot be closed, and @ becomes ＠ so nobody is mentioned; inside the block no
// image, link, HTML or heading takes effect.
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
	if text := literalText(a.Text); text != "" {
		b.WriteString("\n```text\n" + text + "\n```")
	}
	return b.String()
}

func literalText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r == '`':
			return 'ˋ'
		case r == '@':
			return '＠'
		case unicode.IsControl(r) || r == utf8.RuneError:
			return -1
		}
		return r
	}, plaintext.Clean(s))
	return strings.Trim(s, "\n")
}

// CommitReferences reports whether a commit message names the issue by its exact id, as a token of its own
// ("KIN-12: …", "fixes KIN-12"): not inside a longer id ("KIN-123", "XKIN-12"). The id is case-sensitive.
func CommitReferences(message, issueID string) bool {
	for i := 0; ; {
		j := strings.Index(message[i:], issueID)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(issueID)
		before := start == 0 || !idRune(rune(message[start-1]))
		after := end == len(message) || message[end] < '0' || message[end] > '9'
		if before && after {
			return true
		}
		i = start + 1
	}
}

func idRune(r rune) bool {
	return r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z'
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
	OwnIssue   string // the task's own YouTrack issue ("" for none): the one issue an action may name without a commit that names it
	Action     TrackerAction
	Status     TrackerActionStatus
	// Reason is why it was rejected, "unchanged" for an applied action that changed nothing, or AwaitingMerge for a
	// pending one whose commit is not on the integration branch yet.
	Reason    string
	CreatedAt time.Time
	UpdatedAt time.Time
}
