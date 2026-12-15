package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type oneProject struct{}

func (oneProject) Repositories(_ context.Context, id string) ([]string, error) {
	if id != "p1" {
		return nil, workflow.ErrNotFound
	}
	return []string{"acme/app"}, nil
}

// ownerAccess: u1 is the platform Owner.
type ownerAccess struct{}

func (ownerAccess) Access(_ context.Context, a projects.Actor, _ string) (projects.Access, error) {
	return projects.NewAccess(a, "", false), nil
}

type nopAudit struct{}

func (nopAudit) Record(context.Context, auditapp.Entry) error { return nil }

// trackerWorkflowEnv wires a local project p1 (key DEMO, default columns, card DEMO-1) with the real tracker and
// workflow repositories, as main does.
func trackerWorkflowEnv(t *testing.T) (*sql.DB, *trackerapp.Runs, *workflowapp.Service) {
	t.Helper()
	d := dbtest.Open(t)
	ctx := t.Context()
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', 'x')",
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var n atomic.Int64
	newID := func() string { return fmt.Sprintf("id%d", n.Add(1)) }
	now := func() time.Time { return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC) }
	repo := trackerdb.New(d)
	st := tracker.Settings{ProjectID: "p1", Provider: tracker.ProviderLocal, Key: "DEMO", NextSeq: 2, UpdatedAt: now()}
	if err := repo.SaveSettings(ctx, &st); err != nil {
		t.Fatal(err)
	}
	cols := tracker.DefaultColumns("p1", newID, now())
	if err := repo.SaveColumns(ctx, "p1", cols); err != nil {
		t.Fatal(err)
	}
	card, err := tracker.NewIssue("card1", "p1", 1, cols[1].ID, "i", tracker.IssueInput{Title: "Fix the login form",
		Description: "The form accepts an empty e-mail.", Assignee: tracker.AssigneeAgent}, "u1", now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateIssue(ctx, &card); err != nil {
		t.Fatal(err)
	}
	wfRepo := workflowdb.New(d)
	wf := &workflowapp.Service{Repo: wfRepo, Planning: wfRepo, Tx: db.Transactor{DB: d}, Projects: oneProject{},
		Now: now, NewID: newID}
	trk := &trackerModule{Service: &trackerapp.Service{Repo: repo, Access: ownerAccess{}, Tx: db.Transactor{DB: d},
		Audit: nopAudit{}, Now: now, NewID: newID}}
	wireTrackerWorkflow(trk, wf, nil)
	return d, trk.Service.Runs.(*trackerapp.Runs), wf
}

func cardColumn(t *testing.T, d *sql.DB) string {
	t.Helper()
	var cat string
	if err := d.QueryRowContext(t.Context(), `SELECT c.category FROM tracker_issues i JOIN tracker_columns c
		ON c.id = i.column_id WHERE i.id = 'card1'`).Scan(&cat); err != nil {
		t.Fatal(err)
	}
	return cat
}

// KIN-242 (real SQLite, wired as in main): Run with agent creates the card's task with its key, planning starts
// with the card text, the card moves to In progress in the same transaction; concurrent runs make one task.
func TestRunWithAgentEndToEnd(t *testing.T) {
	t.Parallel()
	d, runs, wf := trackerWorkflowEnv(t)
	owner := projects.Actor{UserID: "u1", Login: "owner", Owner: true}
	var wg sync.WaitGroup
	results := make([]error, 4)
	ids := make([]string, 4)
	for i := range results {
		wg.Go(func() {
			r, err := runs.Run(context.Background(), owner, "DEMO-1", false, "")
			ids[i], results[i] = r.TaskID, err
		})
	}
	wg.Wait()
	var taskID string
	ok := 0
	for i, err := range results {
		switch {
		case err == nil:
			ok++
			taskID = ids[i]
		case !errors.Is(err, trackerapp.ErrRunActive) && !errors.Is(err, tracker.ErrConflict):
			t.Fatalf("run %d: %v", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d runs succeeded, want exactly 1 (%v)", ok, results)
	}
	task, err := wf.Task(t.Context(), taskID)
	if err != nil || task.Issue() != workflow.LocalRef("DEMO-1") || task.State != workflow.TaskAnalyzing ||
		task.Title != "Fix the login form" {
		t.Fatalf("task %+v %v", task, err)
	}
	tasks, err := workflowdb.New(d).ListTasks(t.Context(), workflowapp.TaskFilter{ProjectIDs: []string{"p1"}}, 10)
	if err != nil || len(tasks) != 1 || tasks[0].LocalIssueKey != "DEMO-1" {
		t.Fatalf("list %+v %v", tasks, err)
	}
	run, err := workflowdb.New(d).LatestPlanningRun(t.Context(), taskID)
	if err != nil || run.State != workflow.PlanningQueued || run.Context.IssueText != "The form accepts an empty e-mail." {
		t.Fatalf("planning run %+v %v", run, err)
	}
	if got := cardColumn(t, d); got != string(tracker.CategoryInProgress) {
		t.Fatalf("card in %s, want in_progress", got)
	}
	if _, err := wf.CancelTask(t.Context(), taskID, "stop"); err != nil {
		t.Fatal(err)
	}
	if got := cardColumn(t, d); got != string(tracker.CategoryInProgress) {
		t.Fatalf("a cancelled task moved its card to %s", got)
	}
}
