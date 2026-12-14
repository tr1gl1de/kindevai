package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeTaskBlockers struct {
	list []workflowapp.TaskBlocker
	err  error
}

func (f fakeTaskBlockers) Blockers(context.Context, []string) ([]workflowapp.TaskBlocker, error) {
	return f.list, f.err
}

func TestWorkBlockers(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	got, err := Blockers{Tasks: fakeTaskBlockers{list: []workflowapp.TaskBlocker{
		{ID: "cli_limit/t1", Kind: workflowapp.BlockerCLILimit, Agent: "codex", Since: at, RetryAt: &at, NeedsOwner: true, Planned: true,
			StepKey: "api", Task: domain.Task{ID: "t1", ProjectID: "p1", Title: "One", State: domain.TaskBlocked, LocalIssueID: "c1",
				LocalIssueKey: "DEMO-1"}},
		{ID: "failed/t2", Kind: workflowapp.BlockerFailed, Task: domain.Task{ID: "t2", ProjectID: "p2", YouTrackIssue: "LEG-7"}},
	}}}.WorkBlockers(t.Context(), []string{"p1", "p2"})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if b := got[0]; b.Kind != "cli_limit" || b.CardID != "c1" || b.IssueKey != "DEMO-1" || b.IssueProvider != "local" ||
		b.TaskState != "BLOCKED" || !b.NeedsOwner || !b.Planned || b.RetryAt == nil || b.Agent != "codex" || b.StepKey != "api" {
		t.Errorf("local: %+v", b)
	}
	if b := got[1]; b.IssueProvider != "youtrack" || b.IssueKey != "LEG-7" || b.CardID != "" || b.TaskTitle != "" {
		t.Errorf("youtrack: %+v", b)
	}
	if _, err := (Blockers{Tasks: fakeTaskBlockers{err: errors.New("x")}}).WorkBlockers(t.Context(), nil); err == nil {
		t.Error("the error is lost")
	}
}

// The tracker knows who lifts every kind the workflow reports.
func TestEveryWorkflowBlockerKindHasARule(t *testing.T) {
	t.Parallel()
	for _, k := range workflowapp.AllBlockerKinds {
		if !trackerapp.KnownBlockerKind(trackerapp.BlockerKind(k)) {
			t.Errorf("%s has no rule", k)
		}
	}
}
