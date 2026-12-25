package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
)

// KIN-654: a caller may offer only some operations, refuse a call before it starts and shape what a read answers.
func TestCallersNarrowingAdmissionAndShape(t *testing.T) {
	t.Parallel()
	p := &panel{}
	s := &app.Service{Panel: p, Audit: &audit{}}
	c := subject
	c.Only = func(name string) bool { return name == "list_projects" || name == "create_task" }
	var names []string
	for _, o := range s.Operations(c) {
		names = append(names, o.Name)
	}
	if !slices.Equal(names, []string{"list_projects", "create_task"}) {
		t.Fatalf("offered %v", names)
	}
	if _, err := s.Run(t.Context(), c, "stop_task", nil); !errors.Is(err, app.ErrUnknownOperation) {
		t.Fatalf("an operation that is not offered: %v", err)
	}
	c.Admit = func(context.Context) error { return app.Refuse("too many calls") }
	var refused *app.Refusal
	if _, err := s.Run(t.Context(), c, "create_task", json.RawMessage(`{"projectId":"p1","title":"x"}`)); !errors.As(err, &refused) || p.created != 0 {
		t.Fatalf("%v, created %d", err, p.created)
	}
	c.Admit = nil
	c.Shape = func(o app.Operation, _ any) (any, error) { return "shaped " + o.Name, nil }
	if out, err := s.Run(t.Context(), c, "list_projects", nil); err != nil || out != "shaped list_projects" {
		t.Fatalf("%v %v", out, err)
	}
}

// KIN-654: a gate that carried the write out itself answers in the handler's place.
func TestGateThatDidTheWriteItself(t *testing.T) {
	t.Parallel()
	p, a := &panel{}, &audit{}
	s := &app.Service{Panel: p, Audit: a}
	c := subject
	c.Gate = func(_ context.Context, w app.Pending) error { return &app.Handled{Result: "done " + w.Operation.Name} }
	out, err := s.Run(t.Context(), c, "create_task", json.RawMessage(`{"projectId":"p1","title":"x"}`))
	if err != nil || out != "done create_task" || p.created != 0 || a.outcomes[1] != "create_task:ok" {
		t.Fatalf("%v %v, created %d, %v", out, err, p.created, a.outcomes)
	}
}
