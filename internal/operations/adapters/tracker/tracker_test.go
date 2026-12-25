package tracker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/tracker"
	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KIN-651: the tracker's operations are called within the caller's scope alone, marked with their origin, and their
// refusals say nothing of the inside.

func op(name, permission string, action bool, got *string, fail error) integrationsapp.Operation {
	return integrationsapp.Operation{Name: name, Permission: permission, Action: action,
		Schema: json.RawMessage(`{"type":"object","properties":{"projectId":{"type":"string"}},"required":["projectId"]}`),
		Handle: func(_ context.Context, _ auth.Principal, args json.RawMessage) (any, error) {
			*got = string(args)
			return integrationsapp.TaskBrief{Restricted: true}, fail
		}}
}

var caller = app.Subject{CanAct: true, ProjectIDs: []string{"p1"}, Origin: app.Origin{Via: "MCP", Name: "laptop"}}

func TestCallsAreScopedAndMarked(t *testing.T) {
	t.Parallel()
	var got string
	ext := tracker.Extensions([]integrationsapp.Operation{
		op("tracker_task", integrationsapp.PermissionViewTracker, false, &got, nil),
		op("tracker_comment", integrationsapp.PermissionEditTasks, true, &got, nil),
		op("tracker_create", integrationsapp.PermissionEditTasks, true, &got, nil),
		op("tracker_new_write", integrationsapp.PermissionEditTasks, true, &got, nil),
		op("tracker_odd", "secrets.read", false, &got, nil),
	})
	if len(ext) != 3 || ext[0].Right != app.RightView || ext[1].Right != app.RightEdit || ext[1].GateAs != "comment_issue" {
		t.Fatalf("an unknown right or a write without a gate rule must not be offered: %+v", ext)
	}
	out, err := ext[0].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1"}`), &app.Call{})
	if b, _ := json.Marshal(out); err != nil || !strings.Contains(string(b), `"restricted":true`) {
		t.Fatalf("%s %v", b, err)
	}
	got = ""
	if _, err := ext[0].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p2"}`), &app.Call{}); !errors.Is(err, app.ErrNotFound) || got != "" {
		t.Fatalf("outside the scope: %v %q", err, got)
	}
	for i, field := range map[int]string{1: "text", 2: "description"} {
		if _, err := ext[i].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1","`+field+`":"Hello"}`), &app.Call{}); err != nil {
			t.Fatal(err)
		}
		var a map[string]string
		if json.Unmarshal([]byte(got), &a) != nil || !strings.Contains(a[field], "[via MCP: laptop]") || !strings.Contains(a[field], "Hello") {
			t.Fatalf("%s is not marked: %s", field, got)
		}
	}
	var refused *app.Refusal
	got = ""
	if _, err := ext[1].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1","text":"  "}`), &app.Call{}); !errors.As(err, &refused) || got != "" {
		t.Fatalf("an empty comment: %v %q", err, got)
	}
}

func TestErrorsAreWordedWithoutInternals(t *testing.T) {
	t.Parallel()
	wrap := func(err error) error { return fmt.Errorf("sql: table secret_things: %w", err) }
	for _, known := range []error{&integrations.ValidationError{Field: "stage", Code: "closes_task"}, integrations.ErrNotFound,
		integrations.ErrIssueNotFound, integrations.ErrOtherProject, integrations.ErrForbidden, integrations.ErrNotBound,
		integrations.ErrLocalTracker, integrations.ErrNotConfigured, integrations.ErrSecretNotSet, integrationsapp.ErrBoardClosed,
		integrationsapp.ErrWritesOff, integrationsapp.ErrWritesLimited, integrationsapp.ErrReadsLimited} {
		var got string
		ext := tracker.Extensions([]integrationsapp.Operation{op("tracker_task", integrationsapp.PermissionViewTracker, false, &got, wrap(known))})
		_, err := ext[0].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1"}`), &app.Call{})
		var refused *app.Refusal
		if !errors.As(err, &refused) || strings.Contains(refused.Message, "sql") {
			t.Fatalf("%v: %v", known, err)
		}
	}
	var got string
	boom := errors.New("disk full")
	ext := tracker.Extensions([]integrationsapp.Operation{op("tracker_task", integrationsapp.PermissionViewTracker, false, &got, boom)})
	_, err := ext[0].Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1"}`), &app.Call{})
	var refused *app.Refusal
	if errors.As(err, &refused) || !errors.Is(err, boom) {
		t.Fatalf("an internal error stays internal: %v", err)
	}
}

func TestStartNamesTheTask(t *testing.T) {
	t.Parallel()
	var asked string
	x := tracker.StartExtension(func(_ context.Context, _ auth.Principal, projectID, key, requestKey string) (tracker.Started, error) {
		asked = projectID + "/" + key + "/" + requestKey
		return tracker.Started{TaskID: "t1"}, nil
	})
	call := &app.Call{}
	out, err := x.Do(t.Context(), caller, json.RawMessage(`{"projectId":"p1","key":"A-1","requestKey":"k"}`), call)
	if b, _ := json.Marshal(out); err != nil || string(b) != `{"taskId":"t1"}` || asked != "p1/A-1/k" || call.TaskID != "t1" {
		t.Fatalf("%s %v %q %+v", b, err, asked, call)
	}
	if x.GateAs != "start_task" || !x.Action || x.Right != app.RightStart {
		t.Fatalf("%+v", x.Operation)
	}
}
