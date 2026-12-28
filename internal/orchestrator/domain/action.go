// Package domain is the project orchestrator's model (KIN-531): the closed set of actions a model may ask for, the
// project chat and the record of every action decision. No I/O. The model's output is untrusted data: it can name an
// action, never grant itself rights; who may do what is decided by the signed-in caller (app.Service).
package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
)

// ActionType is one entry of the closed allowlist. Anything else is rejected and never executed.
type ActionType string

// The allowlist.
const (
	ActionCreateTask    ActionType = "create_task"
	ActionCancelTask    ActionType = "cancel_task"
	ActionInterruptTask ActionType = "interrupt_task"
	ActionRevisePlan    ActionType = "revise_plan" // the plan's steps of a running task (KIN-534), destructive
	ActionNoteTask      ActionType = "note_task"   // a note the running task's agent reads at its next attempt
	ActionReorder       ActionType = "reorder"
	ActionPauseTask     ActionType = "pause_task"
	ActionResumeTask    ActionType = "resume_task"
	ActionAnswer        ActionType = "answer"
	// The tracker actions (KIN-650): a task of the project's tracker, named by its key.
	ActionStartTask    ActionType = "start_task"
	ActionCreateIssue  ActionType = "create_issue"
	ActionCommentIssue ActionType = "comment_issue"
	ActionSetStage     ActionType = "set_stage"
	// ActionCreateReport (KIN-704) asks for a long read-only study of the repository that ends in files; Text is its brief.
	ActionCreateReport ActionType = "create_report"
)

// ActionTypes is the allowlist in a stable order.
func ActionTypes() []ActionType {
	return []ActionType{ActionCreateTask, ActionCancelTask, ActionInterruptTask, ActionRevisePlan, ActionNoteTask, ActionReorder,
		ActionPauseTask, ActionResumeTask, ActionAnswer, ActionStartTask, ActionCreateIssue, ActionCommentIssue, ActionSetStage,
		ActionCreateReport}
}

// Tracker reports an action on the project's tracker: it may wait for the tracker, so it never runs inside a database
// transaction.
func (t ActionType) Tracker() bool {
	switch t {
	case ActionStartTask, ActionCreateIssue, ActionCommentIssue, ActionSetStage:
		return true
	}
	return false
}

// Repeatable reports whether an action that may have run already can run again, on the same id and within the request key's
// window, without doing harm. True only where the executor proves it:
//   - create_task and note_task are keyed by the action's id: the repeat finds the task or the note of the first try, and a
//     task is planned only while nobody planned it;
//   - answer does nothing;
//   - create_issue and comment_issue are keyed by the action's id in the tracker's own record of requests;
//   - create_report is keyed by the action's id for good: the repeat finds the report of the first try.
//
// The others act on whatever state the task is in when they run, so a repeat can undo what a person did since: pause a
// task they resumed, put back a plan or an order they replaced, stop an attempt or cancel a task they started again. An
// unknown type is not repeatable.
func (t ActionType) Repeatable() bool {
	switch t {
	case ActionCreateTask, ActionNoteTask, ActionAnswer, ActionCreateReport:
		return true
	case ActionCreateIssue, ActionCommentIssue: // the tracker keys the request by the action's id (KIN-649)
		return true
	}
	return false
}

// Limits of an action's fields.
const (
	MaxTitleLen   = 200
	MaxTextLen    = 8000
	MaxReorderIDs = 100
	MaxIDLen      = 128
	MaxPayload    = 32 << 10 // bytes of one raw action
	MaxSteps      = 50       // steps of one revise_plan
	MaxStepsBytes = 24 << 10
	MaxStageLen   = 100
)

// ErrInvalidAction is wrapped by every reason an action is refused as malformed or not allowed.
var ErrInvalidAction = errors.New("invalid action")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidAction, fmt.Sprintf(format, a...))
}

// Action is a validated action. Which fields are set depends on Type: TaskID for the actions on one task, Title and
// Text for create_task and create_report (its brief), Text for note_task and answer, Steps (a JSON array) for
// revise_plan, TaskIDs for reorder.
type Action struct {
	Type    ActionType
	TaskID  string
	TaskIDs []string
	Title   string
	Text    string
	// Plan is revise_plan's steps, decoded once and cleaned (KIN-582); Steps is its encoding, and what runs.
	Plan  []Step
	Steps json.RawMessage
	// BaseRevision (never the model's) is the plan revision the confirming person saw; 0: any.
	BaseRevision int
	// Key and Stage are a tracker action's; Start: create_issue starts the agent on the new task.
	Key, Stage string
	Start      bool
	// Choice: one of several tasks the person may have meant: held, and confirming one drops the others.
	Choice bool
}

// fields are the keys each type uses; any other key makes the action malformed: the schema has no place for a "role", a
// "projectId" or a "permissions" the model made up, so it can neither be read nor widen anything.
var fields = map[ActionType][]string{
	ActionCreateTask:    {"type", "title", "text", "choice"},
	ActionCancelTask:    {"type", "taskId"},
	ActionInterruptTask: {"type", "taskId"},
	ActionPauseTask:     {"type", "taskId"},
	ActionResumeTask:    {"type", "taskId"},
	ActionRevisePlan:    {"type", "taskId", "steps"},
	ActionNoteTask:      {"type", "taskId", "text"},
	ActionAnswer:        {"type", "taskId", "text"},
	ActionReorder:       {"type", "taskIds"},
	ActionStartTask:     {"type", "key", "choice"},
	ActionCreateIssue:   {"type", "title", "text", "start", "choice"},
	ActionCommentIssue:  {"type", "key", "text", "choice"},
	ActionSetStage:      {"type", "key", "stage", "choice"},
	ActionCreateReport:  {"type", "title", "brief", "choice"},
}

// decodeObject reads one JSON object into its raw members. Keys are matched exactly (encoding/json would fold case) and
// a repeated key is refused.
func decodeObject(payload []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(payload))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, invalid("not an action object")
	}
	m := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		if err != nil || !ok {
			return nil, invalid("not an action object")
		}
		if _, dup := m[key]; dup {
			return nil, invalid("repeated key")
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, invalid("not an action object")
		}
		m[key] = v
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, invalid("not an action object")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("trailing data")
	}
	return m, nil
}

func str(m map[string]json.RawMessage, k string) (string, error) {
	raw, ok := m[k]
	if !ok {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", invalid("%s must be a string", k)
	}
	return s, nil
}

// PayloadHash is the SHA-256 (hex) of the action exactly as received, valid or not: the audit trail can prove which
// bytes were decided on without keeping them in the log.
func PayloadHash(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// ParseAction validates one raw action (a JSON object). The result is a safe value or an error wrapping
// ErrInvalidAction.
func ParseAction(payload []byte) (Action, error) {
	if len(payload) > MaxPayload {
		return Action{}, invalid("payload too large")
	}
	m, err := decodeObject(payload)
	if err != nil {
		return Action{}, err
	}
	typ, err := str(m, "type")
	if err != nil {
		return Action{}, err
	}
	a := Action{Type: ActionType(typ)}
	if !allowed(a.Type) {
		return Action{}, invalid("unknown action type")
	}
	for k := range m {
		if !slices.Contains(fields[a.Type], k) {
			return Action{}, invalid("%s takes no %q", a.Type, k)
		}
	}
	var terr [3]error
	a.TaskID, terr[0] = str(m, "taskId")
	a.Title, terr[1] = str(m, "title")
	a.Text, terr[2] = str(m, textField(a.Type))
	if err := errors.Join(terr[:]...); err != nil {
		return Action{}, invalid("a field has the wrong type")
	}
	if raw, ok := m["taskIds"]; ok {
		if err := json.Unmarshal(raw, &a.TaskIDs); err != nil {
			return Action{}, invalid("taskIds must be a list of strings")
		}
	}
	for k, into := range map[string]*bool{"start": &a.Start, "choice": &a.Choice} {
		if raw, ok := m[k]; ok && json.Unmarshal(raw, into) != nil {
			return Action{}, invalid("%s must be true or false", k)
		}
	}
	key, kerr := str(m, "key")
	stage, serr := str(m, "stage")
	if errors.Join(kerr, serr) != nil {
		return Action{}, invalid("a field has the wrong type")
	}
	a.Stage = line(stage)
	if key != "" {
		if a.Key = strings.ToUpper(strings.TrimSpace(key)); !issueKey.MatchString(a.Key) {
			return Action{}, invalid("not a task key")
		}
	}
	// Titles and texts lose what a person cannot see (KIN-582): what is shown on a card is what runs.
	title, text := line(a.Title), clean(a.Text)
	if title == "" && a.Title != "" || text == "" && a.Text != "" {
		return Action{}, invalid("a title or a text has nothing to see")
	}
	a.TaskID, a.Title, a.Text = strings.TrimSpace(a.TaskID), title, text
	if len(a.TaskID) > MaxIDLen || len(a.Title) > MaxTitleLen || len(a.Text) > MaxTextLen {
		return Action{}, invalid("a field is too long")
	}
	switch a.Type {
	case ActionCreateTask:
		if a.Title == "" {
			return Action{}, invalid("create_task needs a title")
		}
	case ActionCreateReport:
		if a.Title == "" || a.Text == "" {
			return Action{}, invalid("create_report needs a title and a brief")
		}
	case ActionRevisePlan:
		if a.TaskID == "" {
			return Action{}, invalid("revise_plan needs a task id")
		}
		raw := bytes.TrimSpace(m["steps"])
		var steps []json.RawMessage
		if len(raw) > MaxStepsBytes || json.Unmarshal(raw, &steps) != nil || len(steps) == 0 || len(steps) > MaxSteps {
			return Action{}, invalid("revise_plan needs 1..%d steps as a JSON array", MaxSteps)
		}
		plan, err := parseSteps(steps)
		if err != nil {
			return Action{}, err
		}
		a.Plan = plan
		if a.Steps, err = json.Marshal(plan); err != nil {
			return Action{}, invalid("revise_plan steps cannot be encoded")
		}
	case ActionNoteTask, ActionAnswer:
		if a.TaskID == "" || a.Text == "" {
			return Action{}, invalid("%s needs a task id and a text", a.Type)
		}
	case ActionReorder:
		if len(a.TaskIDs) == 0 || len(a.TaskIDs) > MaxReorderIDs {
			return Action{}, invalid("reorder needs 1..%d task ids", MaxReorderIDs)
		}
		seen := map[string]bool{}
		for _, id := range a.TaskIDs {
			if id == "" || len(id) > MaxIDLen || seen[id] {
				return Action{}, invalid("reorder task ids must be non-empty and unique")
			}
			seen[id] = true
		}
	case ActionStartTask:
		if a.Key == "" {
			return Action{}, invalid("start_task needs a key")
		}
	case ActionCreateIssue:
		if a.Title == "" {
			return Action{}, invalid("create_issue needs a title")
		}
	case ActionCommentIssue:
		if a.Key == "" || a.Text == "" {
			return Action{}, invalid("comment_issue needs a key and a text")
		}
	case ActionSetStage:
		if a.Key == "" || a.Stage == "" || len(a.Stage) > MaxStageLen {
			return Action{}, invalid("set_stage needs a key and a stage")
		}
	default: // cancel, interrupt, pause, resume
		if a.TaskID == "" {
			return Action{}, invalid("%s needs a task id", a.Type)
		}
	}
	return a, nil
}

var issueKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}-[0-9]{1,9}$`)

// textField is the key of the action's text.
func textField(t ActionType) string {
	if t == ActionCreateReport {
		return "brief"
	}
	return "text"
}

// Encode is the action as a payload again, with what a rewrite of it may have changed (create_task, create_issue and
// create_report).
func (a Action) Encode() []byte {
	m := map[string]any{"type": string(a.Type), "title": a.Title, textField(a.Type): a.Text}
	if a.Start {
		m["start"] = true
	}
	b, _ := json.Marshal(m)
	return b
}

func allowed(t ActionType) bool {
	for _, k := range ActionTypes() {
		if k == t {
			return true
		}
	}
	return false
}

// Tasks are the task ids the action touches (what must belong to the project).
func (a Action) Tasks() []string {
	var ids []string
	if a.TaskID != "" {
		ids = append(ids, a.TaskID)
	}
	return append(ids, a.TaskIDs...)
}
