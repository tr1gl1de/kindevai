package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
)

// KIN-651: operations of other contexts are admitted, recorded and guarded like the built-in ones.

func extended(ran *[]string) []app.Extension {
	ext := func(name string, action bool) app.Extension {
		gate := ""
		if action {
			gate = "set_stage"
		}
		return app.Extension{Operation: app.Operation{Name: name, Action: action, Right: app.RightView, GateAs: gate,
			InputSchema: json.RawMessage(`{"type":"object","properties":{"projectId":{"type":"string"},"key":{"type":"string"}},` +
				`"required":["projectId","key"]}`)},
			Do: func(_ context.Context, _ app.Subject, raw json.RawMessage, _ *app.Call) (any, error) {
				*ran = append(*ran, name+" "+string(raw))
				return map[string]any{}, nil
			}}
	}
	return []app.Extension{ext("x_read", false), ext("x_write", true)}
}

func TestExtensionsAreAdmittedAndGuarded(t *testing.T) {
	t.Parallel()
	var ran []string
	paused := false
	s := &app.Service{Panel: &panel{}, Audit: &audit{}, Extensions: extended(&ran), Paused: func() bool { return paused }}
	names := func(c app.Subject) []string {
		var out []string
		for _, o := range s.Operations(c) {
			out = append(out, o.Name)
		}
		return out
	}
	readOnly := app.Subject{ProjectIDs: []string{"p1"}}
	if got := names(readOnly); !slices.Contains(got, "x_read") || slices.Contains(got, "x_write") {
		t.Fatal(got)
	}
	if _, err := s.Run(t.Context(), readOnly, "x_write", nil); !errors.Is(err, app.ErrUnknownOperation) {
		t.Fatal(err)
	}
	for _, args := range []string{`{"projectId":"p2","key":"A-1"}`, `{"projectId":"p9","key":"A-1"}`} {
		if err := run(s, "x_read", args); !errors.Is(err, app.ErrNotFound) {
			t.Fatalf("%s: %v", args, err)
		}
	}
	for _, args := range []string{`{"key":"A-1"}`, `{"projectId":"p1","key":"A-1","other":1}`,
		`{"projectId":"p1","projectid":"p2","key":"A-1"}`, `[]`} {
		var refused *app.Refusal
		if err := run(s, "x_read", args); !errors.As(err, &refused) {
			t.Fatalf("%s: %v", args, err)
		}
	}
	paused = true
	var refused *app.Refusal
	if err := run(s, "x_write", `{"projectId":"p1","key":"A-1"}`); !errors.As(err, &refused) || len(ran) != 0 {
		t.Fatalf("maintenance: %v %v", err, ran)
	}
	paused = false
	if err := run(s, "x_write", `{"projectId":"p1","key":"A-1"}`); err != nil || len(ran) != 1 {
		t.Fatalf("%v %v", err, ran)
	}
}

func TestCallersGateStandsBeforeWrites(t *testing.T) {
	t.Parallel()
	var ran []string
	var asked []app.Pending
	p := &panel{}
	a := &audit{}
	s := &app.Service{Panel: p, Audit: a, Extensions: extended(&ran)}
	c := subject
	c.Gate = func(_ context.Context, op app.Pending) error {
		asked = append(asked, op)
		return app.Refuse("waiting for your confirmation")
	}
	call := func(name, args string) error {
		_, err := s.Run(t.Context(), c, name, json.RawMessage(args))
		return err
	}
	var refused *app.Refusal
	for name, args := range map[string]string{"x_write": `{"projectId":"p1","key":"A-1"}`,
		"create_task": `{"projectId":"p1","title":"x"}`} {
		if err := call(name, args); !errors.As(err, &refused) || refused.Message != "waiting for your confirmation" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(ran) != 0 || p.created != 0 || len(asked) != 2 || asked[0].ProjectID != "p1" || asked[0].Operation.GateAs == "" {
		t.Fatalf("%v %d %+v", ran, p.created, asked)
	}
	// Reads and what is outside the scope never reach the gate.
	if err := call("x_read", `{"projectId":"p1","key":"A-1"}`); err != nil {
		t.Fatal(err)
	}
	if err := call("x_write", `{"projectId":"p2","key":"A-1"}`); !errors.Is(err, app.ErrNotFound) || len(asked) != 2 {
		t.Fatalf("%v %d", err, len(asked))
	}
}

func TestListRunningAndWaitingStayInScope(t *testing.T) {
	t.Parallel()
	p := &panel{}
	s := &app.Service{Panel: p, Audit: &audit{}}
	for name, groups := range map[string][]string{"list_running": {"p1/" + app.GroupWorking, "p1/" + app.GroupPreparing},
		"list_waiting": {"p1/" + app.GroupWaiting}} {
		p.asked = nil
		if err := run(s, name, ""); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.asked, groups) {
			t.Fatalf("%s: %v", name, p.asked)
		}
		if err := run(s, name, `{"projectId":"p2"}`); !errors.Is(err, app.ErrNotFound) {
			t.Fatal(err)
		}
	}
}

// KIN-706: an extension whose arguments name no project names it itself; the scope holds all the same, also when a
// transport answers in the handler's place.
func TestExtensionsNameTheirProject(t *testing.T) {
	t.Parallel()
	ran := 0
	projects := map[string]string{"a": "p1", "b": "p2"}
	ext := app.Extension{Operation: app.Operation{Name: "x_file", InputSchema: json.RawMessage(
		`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`)},
		ProjectOf: func(_ context.Context, raw json.RawMessage) (string, error) {
			var in struct{ ID string }
			if err := json.Unmarshal(raw, &in); err != nil || projects[in.ID] == "" {
				return "", app.ErrNotFound
			}
			return projects[in.ID], nil
		},
		Do: func(context.Context, app.Subject, json.RawMessage, *app.Call) (any, error) { ran++; return "x", nil }}
	unnamed := ext
	unnamed.Name, unnamed.ProjectOf = "x_unnamed", nil
	log := &audit{}
	s := &app.Service{Panel: &panel{}, Audit: log, Extensions: append(extended(new([]string)), ext, unnamed)}
	c := app.Subject{ProjectIDs: []string{"p1"}, CanAct: true}
	sent := 0
	send := func(context.Context, app.Subject, *app.Call) (any, error) { sent++; return "sent", nil }
	for args, want := range map[string]error{`{"id":"a"}`: nil, `{"id":"b"}`: app.ErrNotFound, `{"id":"c"}`: app.ErrNotFound} {
		if _, err := s.Run(t.Context(), c, "x_file", json.RawMessage(args)); !errors.Is(err, want) {
			t.Errorf("run %s: %v", args, err)
		}
		if _, err := s.RunRead(t.Context(), c, "x_file", json.RawMessage(args), send); !errors.Is(err, want) {
			t.Errorf("read %s: %v", args, err)
		}
	}
	if ran != 1 || sent != 1 || !slices.Contains(log.outcomes, "x_file:ok") || !slices.Contains(log.outcomes, "x_file:refused") {
		t.Errorf("ran %d, sent %d, recorded %v", ran, sent, log.outcomes)
	}
	if _, err := s.Run(t.Context(), c, "x_unnamed", json.RawMessage(`{"id":"a"}`)); !errors.Is(err, app.ErrUnknownOperation) {
		t.Errorf("an operation without a project is offered: %v", err)
	}
	if _, err := s.RunRead(t.Context(), c, "x_write", json.RawMessage(`{"projectId":"p1","key":"A-1"}`), send); err == nil || sent != 1 {
		t.Errorf("an action run as a read: %v", err)
	}
}
