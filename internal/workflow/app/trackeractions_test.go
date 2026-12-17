package app

import (
	"context"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-487): the next attempt of the step carries the task's rejected tracker actions with their reason codes; an
// applied one is not repeated to it.
func TestNextAttemptGetsRejectedTrackerActions(t *testing.T) {
	t.Parallel()
	e, _, _, task := decisionEnv(t)
	ctx := t.Context()
	st := ask(t, e, task.ID, askChoice)
	got, err := e.svc.TaskDecisions(ctx, decider, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.AnswerDecisionAs(ctx, decider, task.ID, got.Decisions[0].ID, "files"); err != nil {
		t.Fatal(err)
	}
	_ = st
	e.svc.TrackerOutcomes = func(_ context.Context, taskID string) ([]domain.TrackerOutcome, error) {
		if taskID != task.ID {
			t.Errorf("task %q", taskID)
		}
		return []domain.TrackerOutcome{
			{Kind: "close", Issue: "KIN-77", Status: "rejected", Reason: "commit_not_referencing_issue", CreatedAt: t0},
			{Kind: "comment", Issue: "KIN-78", Status: "applied", CreatedAt: t0},
		}, nil
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || !strings.Contains(a[0].Prompt, "KIN-77") || !strings.Contains(a[0].Prompt, "commit_not_referencing_issue") ||
		strings.Contains(a[0].Prompt, "KIN-78") {
		t.Fatalf("assignment %+v", a)
	}
}
