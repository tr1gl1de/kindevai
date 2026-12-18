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
	"strings"
)

// ActionType is one entry of the closed allowlist. Anything else is rejected and never executed.
type ActionType string

// The allowlist.
const (
	ActionCreateTask    ActionType = "create_task"
	ActionCancelTask    ActionType = "cancel_task"
	ActionInterruptTask ActionType = "interrupt_task"
	ActionRevisePlan    ActionType = "revise_plan"
	ActionReorder       ActionType = "reorder"
	ActionPauseTask     ActionType = "pause_task"
	ActionResumeTask    ActionType = "resume_task"
	ActionAnswer        ActionType = "answer"
)

// ActionTypes is the allowlist in a stable order.
func ActionTypes() []ActionType {
	return []ActionType{ActionCreateTask, ActionCancelTask, ActionInterruptTask, ActionRevisePlan, ActionReorder,
		ActionPauseTask, ActionResumeTask, ActionAnswer}
}

// Limits of an action's fields.
const (
	MaxTitleLen   = 200
	MaxTextLen    = 8000
	MaxReorderIDs = 100
	MaxIDLen      = 128
	MaxPayload    = 32 << 10 // bytes of one raw action
)

// ErrInvalidAction is wrapped by every reason an action is refused as malformed or not allowed.
var ErrInvalidAction = errors.New("invalid action")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidAction, fmt.Sprintf(format, a...))
}

// Action is a validated action. Which fields are set depends on Type: TaskID for the actions on one task, Title and
// Text for create_task, Text for revise_plan and answer, TaskIDs for reorder.
type Action struct {
	Type    ActionType
	TaskID  string
	TaskIDs []string
	Title   string
	Text    string
}

// rawAction is the wire form. Unknown fields (a "role", a "projectId", a "permissions" the model made up) make the
// action malformed: the schema has no place for them, so they can neither be read nor widen anything.
type rawAction struct {
	Type    string   `json:"type"`
	TaskID  string   `json:"taskId"`
	TaskIDs []string `json:"taskIds"`
	Title   string   `json:"title"`
	Text    string   `json:"text"`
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
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	var r rawAction
	if err := dec.Decode(&r); err != nil {
		return Action{}, invalid("not a valid action object")
	}
	if dec.More() {
		return Action{}, invalid("trailing data")
	}
	a := Action{Type: ActionType(r.Type), TaskID: strings.TrimSpace(r.TaskID), TaskIDs: r.TaskIDs,
		Title: strings.TrimSpace(r.Title), Text: strings.TrimSpace(r.Text)}
	if !allowed(a.Type) {
		return Action{}, invalid("unknown action type")
	}
	if len(a.TaskID) > MaxIDLen || len(a.Title) > MaxTitleLen || len(a.Text) > MaxTextLen {
		return Action{}, invalid("a field is too long")
	}
	switch a.Type {
	case ActionCreateTask:
		if a.Title == "" {
			return Action{}, invalid("create_task needs a title")
		}
		if a.TaskID != "" || len(a.TaskIDs) > 0 {
			return Action{}, invalid("create_task takes no task id")
		}
	case ActionRevisePlan, ActionAnswer:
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
	default: // cancel, interrupt, pause, resume
		if a.TaskID == "" {
			return Action{}, invalid("%s needs a task id", a.Type)
		}
	}
	return a, nil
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
