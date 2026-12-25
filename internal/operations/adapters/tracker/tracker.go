// Package tracker adds the tracker's operations (KIN-647, KIN-649) and the start of an agent on a tracker task
// (KIN-650) to the catalogue. The tracker's are called through Operation.Call with the subject's scope, never Handle.
package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

var rights = map[string]app.Right{
	integrationsapp.PermissionViewTracker: app.RightView,
	integrationsapp.PermissionEditTasks:   app.RightEdit,
}

// writes are the known changes: the argument marked with the origin, and the gate rule of the orchestrator. A change
// that is not listed here is not offered.
var writes = map[string]struct{ marked, gate string }{
	"tracker_create":    {"description", "create_issue"},
	"tracker_comment":   {"text", "comment_issue"},
	"tracker_set_stage": {"", "set_stage"},
}

// Extensions adapts the tracker's operations.
func Extensions(ops []integrationsapp.Operation) []app.Extension {
	var out []app.Extension
	for _, o := range ops {
		right, known := rights[o.Permission]
		w, listed := writes[o.Name]
		if !known || o.Action != listed {
			continue
		}
		out = append(out, app.Extension{
			Operation: app.Operation{Name: o.Name, Description: o.Description, InputSchema: o.Schema, Action: o.Action,
				Right: right, GateAs: w.gate},
			Do: func(ctx context.Context, c app.Subject, args json.RawMessage, _ *app.Call) (any, error) {
				if w.marked != "" {
					var err error
					if args, err = mark(args, w.marked, c.Origin); err != nil {
						return nil, err
					}
				}
				res, err := o.Call(ctx, c.Principal, c.Allows, args)
				if err != nil {
					return nil, refusal(err)
				}
				return res, nil
			}})
	}
	return out
}

// mark says in the written text where it came from. A comment with nothing to say is refused before it gets a mark.
func mark(args json.RawMessage, field string, o app.Origin) (json.RawMessage, error) {
	if o.Via == "" {
		return args, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(args, &m); err != nil {
		return nil, app.Refuse("arguments must be a JSON object")
	}
	var text string
	if raw, ok := m[field]; ok && json.Unmarshal(raw, &text) != nil {
		return nil, app.Refuse("an argument has the wrong type")
	}
	text = strings.TrimSpace(text)
	switch {
	case field == "description":
		text = strings.TrimSpace(text + "\n\n" + o.Mark())
	case text == "":
		return nil, app.Refuse(field + " is empty")
	default:
		text = o.Mark() + " " + text
	}
	b, err := json.Marshal(text)
	if err != nil {
		return nil, err
	}
	m[field] = b
	return json.Marshal(m)
}

// Started is what became of a start.
type Started struct {
	TaskID string `json:"taskId,omitempty"`
	Note   string `json:"note,omitempty"`
}

// Starter starts the agent on a task of the project's tracker under the actor's rights, as the card's button does. Its
// errors are *app.Refusal or the tracker's for what the caller may be told.
type Starter func(ctx context.Context, actor auth.Principal, projectID, key, requestKey string) (Started, error)

// StartExtension is start_task.
func StartExtension(start Starter) app.Extension {
	return app.Extension{
		Operation: app.Operation{Name: "start_task", Action: true, Right: app.RightStart, GateAs: "start_task",
			Description: "Start the agent on a task of the project's tracker, as the card's button does. A plan that needs " +
				"approval still waits for a person.",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
				`"projectId":{"type":"string","description":"the panel project's id"},` +
				`"key":{"type":"string","description":"the task key, e.g. SHOP-12"},` +
				`"requestKey":{"type":"string","description":"Optional idempotency key (a UUID)."}},` +
				`"required":["projectId","key"]}`)},
		Do: func(ctx context.Context, c app.Subject, args json.RawMessage, call *app.Call) (any, error) {
			var a struct{ ProjectID, Key, RequestKey string }
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, app.Refuse("an argument has the wrong type")
			}
			if !c.Allows(a.ProjectID) {
				return nil, app.ErrNotFound
			}
			out, err := start(ctx, c.Principal, a.ProjectID, a.Key, a.RequestKey)
			if err != nil {
				return nil, refusal(err)
			}
			call.TaskID = out.TaskID
			return out, nil
		}}
}

// refusal words the errors a caller may be told about; anything else stays internal.
func refusal(err error) error {
	var invalid *integrations.ValidationError
	var refused *app.Refusal
	switch {
	case errors.As(err, &refused):
		return refused
	case errors.As(err, &invalid):
		return app.Refuse("invalid " + invalid.Field + ": " + invalid.Code)
	case errors.Is(err, integrations.ErrNotFound):
		return app.ErrNotFound
	}
	for _, known := range []struct {
		is   error
		says string
	}{
		{integrations.ErrIssueNotFound, "the project's tracker has no such task or article"},
		{integrations.ErrOtherProject, "this is another tracker project's task or article"},
		{integrations.ErrForbidden, "you may not do this"},
		{integrations.ErrNotBound, "the project is not linked to YouTrack"},
		{integrations.ErrLocalTracker, "the project uses the built-in board, which has no such thing"},
		{integrations.ErrNotConfigured, "YouTrack is not connected"},
		{integrations.ErrSecretNotSet, "YouTrack is not connected"},
		{integrationsapp.ErrBoardClosed, "the owner has not opened the YouTrack tasks to the project's members"},
		{integrationsapp.ErrWritesOff, "writing to YouTrack is off"},
		{integrationsapp.ErrWritesLimited, "too many tracker writes, try again shortly"},
		{integrationsapp.ErrReadsLimited, "too many tracker reads, try again shortly"},
		{integrationsapp.ErrStartLimit, "too many starts, try again later"},
		{integrationsapp.ErrPlannerUnavailable, "agents cannot be started for this tracker right now"},
	} {
		if errors.Is(err, known.is) {
			return app.Refuse(known.says)
		}
	}
	return err
}
