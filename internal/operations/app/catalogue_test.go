package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

type panel struct {
	app.Panel
	created int
	asked   []string
}

func (p *panel) Grouped(_ context.Context, _ auth.Principal, projectID, group string, _ int) ([]app.Task, bool, error) {
	p.asked = append(p.asked, projectID+"/"+group)
	return []app.Task{}, false, nil
}

func (p *panel) Projects(context.Context, auth.Principal) ([]app.Project, error) {
	return []app.Project{{ID: "p1"}, {ID: "p2"}}, nil
}

func (p *panel) CreateTask(context.Context, auth.Principal, app.NewTask) (app.Task, error) {
	p.created++
	return app.Task{ID: "t1"}, nil
}

type audit struct {
	outcomes []string
	failFrom int // the call number from which writing fails; 0: never
}

func (a *audit) RecordCall(_ context.Context, c app.Call) error {
	a.outcomes = append(a.outcomes, c.Operation+":"+c.Outcome)
	if a.failFrom != 0 && len(a.outcomes) >= a.failFrom {
		return errors.New("disk full")
	}
	return nil
}

var subject = app.Subject{CanAct: true, ProjectIDs: []string{"p1"}}

func run(s *app.Service, name, args string) error {
	_, err := s.Run(context.Background(), subject, name, json.RawMessage(args))
	return err
}

func TestScopeNarrowsProjects(t *testing.T) {
	t.Parallel()
	s := &app.Service{Panel: &panel{}, Audit: &audit{}}
	out, err := s.Run(t.Context(), subject, "list_projects", nil)
	if b, _ := json.Marshal(out); err != nil || string(b) != `{"projects":[{"id":"p1","name":""}]}` {
		t.Fatalf("%s %v", b, err)
	}
	if err := run(s, "create_task", `{"projectId":"p2","title":"x"}`); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("outside the scope: %v", err)
	}
}

func TestReadsAreThinnedAndNeverFailOnAudit(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	a := &audit{failFrom: 1}
	s := &app.Service{Panel: &panel{}, Audit: a, Now: func() time.Time { return now }}
	for range 50 {
		if err := run(s, "list_projects", ""); err != nil {
			t.Fatal(err)
		}
		_ = run(s, "no_such_tool", "")
	}
	if len(a.outcomes) != 2 {
		t.Fatalf("%d rows: %v", len(a.outcomes), a.outcomes)
	}
	now = now.Add(time.Minute)
	if err := run(s, "list_projects", ""); err != nil || len(a.outcomes) != 3 {
		t.Fatal(err, a.outcomes)
	}
}

func TestActionsAreRecordedBeforeTheyRun(t *testing.T) {
	t.Parallel()
	args := `{"projectId":"p1","title":"x"}`
	p := &panel{}
	if err := run(&app.Service{Panel: p, Audit: &audit{failFrom: 1}}, "create_task", args); err == nil || p.created != 0 {
		t.Fatalf("ran unaudited: %v, %d", err, p.created)
	}
	// Once done, the client is told so: an error would make it create the task again.
	a := &audit{failFrom: 2}
	if err := run(&app.Service{Panel: p, Audit: a}, "create_task", args); err != nil || p.created != 1 {
		t.Fatalf("%v, %d", err, p.created)
	}
	if len(a.outcomes) != 2 || a.outcomes[0] != "create_task:started" || a.outcomes[1] != "create_task:ok" {
		t.Fatal(a.outcomes)
	}
}
