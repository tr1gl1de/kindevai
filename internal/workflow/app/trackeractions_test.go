package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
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

var rejectedOutcome = []domain.TrackerOutcome{{Key: "tracker/t/k1", Kind: "close", Issue: "KIN-77", Status: "rejected",
	Reason: "commit_not_referencing_issue", CreatedAt: t0}}

// Review KIN-487: a step outside the review loop carries the block too.
func TestPlainStepPromptCarriesRejectedTrackerActions(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep())
	e.svc.TrackerOutcomes = func(context.Context, string) ([]domain.TrackerOutcome, error) { return rejectedOutcome, nil }
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].TaskID != task.ID || !strings.Contains(a[0].Prompt, "KIN-77") {
		t.Fatalf("assignment %+v", a)
	}
}

// Review KIN-487: a failed read is logged (task id and error, never the agent's text) and the assignment still goes out.
func TestFailedTrackerReadStillAssignsAndIsLogged(t *testing.T) {
	t.Parallel()
	e := newSchedEnv()
	task := e.task(t, onlyStep())
	var buf bytes.Buffer
	e.svc.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	e.svc.TrackerOutcomes = func(context.Context, string) ([]domain.TrackerOutcome, error) { return nil, errors.New("db is down") }
	e.pool.set("p1", Candidate{ID: "r1", DiskHeavyAllowed: true})
	e.schedule(t)
	if a := e.disp.takeAssigned(); len(a) != 1 || strings.Contains(a[0].Prompt, "tracker actions") {
		t.Fatalf("assignment %+v", a)
	}
	if got := buf.String(); !strings.Contains(got, task.ID) || !strings.Contains(got, "db is down") || !strings.Contains(got, "level=WARN") {
		t.Fatalf("log %q", got)
	}
}

// Review KIN-487: only an implementer's claim reads the outcomes; the reviewer's and the publisher's do not.
func TestOnlyTheImplementerClaimReadsTrackerOutcomes(t *testing.T) {
	t.Parallel()
	e := newPublishEnv()
	var reads atomic.Int32
	e.svc.TrackerOutcomes = func(context.Context, string) ([]domain.TrackerOutcome, error) {
		reads.Add(1)
		return rejectedOutcome, nil
	}
	e.reviewed(t, onlyStep()) // implement, review, publish claims
	if n := reads.Load(); n != 1 {
		t.Fatalf("outcomes read %d times, want 1", n)
	}
}
