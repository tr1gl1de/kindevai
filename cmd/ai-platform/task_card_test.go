package main

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-296: a task created on the Tasks page of a project on the built-in board is on the board at once, as one card
// that follows the task.
func TestTaskFromTheTasksPageIsOnTheBoard(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	ctx := t.Context()
	var board trackerhttp.BoardView
	for i, title := range []string{"Show a receipt link", "Show a receipt link"} { // the same title is another task
		task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: title})
		if err != nil {
			t.Fatal(err)
		}
		e.call(t, ownerP, "GET", "/api/projects/p1/board", nil, 200, &board)
		if len(board.Issues) != i+1 {
			t.Fatalf("%d cards after %d tasks", len(board.Issues), i+1)
		}
		var card trackerhttp.IssueView
		e.call(t, ownerP, "GET", "/api/issues/"+task.Issue().Key, nil, 200, &card)
		if card.Title != title || card.Task == nil || card.Task.ID != task.ID || card.ColumnID != e.column(t, "todo") ||
			card.Assignee != "agent" {
			t.Fatalf("card of the task: %+v", card)
		}
	}
	if n := e.auditCount(t, trackerapp.KindIssueCreated); n != 2 {
		t.Errorf("%d cards audited, want 2", n)
	}

	// Plan with AI on the task's page moves the card, as a run from the card does.
	task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.cp.wf.StartPlanning(ctx, ownerP, task.ID); err != nil {
		t.Fatal(err)
	}
	var card trackerhttp.IssueView
	e.call(t, ownerP, "GET", "/api/issues/"+task.Issue().Key, nil, 200, &card)
	if card.ColumnID != e.column(t, "in_progress") || card.Task.State != string(workflow.TaskAnalyzing) {
		t.Fatalf("card of a task being planned: %+v", card)
	}
}

// A project with tasks from YouTrack keeps its manual tasks without a card, and a refused task leaves no card.
func TestTaskFromTheTasksPageWithoutACard(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	ctx := t.Context()
	cards := func() (n int) {
		t.Helper()
		if err := e.cp.inst.DB.QueryRowContext(ctx, "SELECT count(*) FROM tracker_issues").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "two\nlines"}); err == nil {
		t.Fatal("a task with a broken title was created")
	}
	if _, err := e.cp.wf.CreateTaskAs(ctx, auth.Principal{UserID: "nobody", Login: "nobody"}, workflowapp.ManualTask{ProjectID: "p1", Title: "Not mine"}); err == nil {
		t.Fatal("a stranger created a task")
	}
	e.column(t, "todo") // the board exists
	if _, err := e.cp.inst.DB.ExecContext(ctx, "UPDATE tracker_settings SET provider = 'youtrack' WHERE project_id = 'p1'"); err != nil {
		t.Fatal(err)
	}
	task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Ad hoc"})
	if err != nil || !task.Issue().IsZero() {
		t.Fatalf("task %+v (%v), want one without a card", task, err)
	}
	if n := cards(); n != 0 {
		t.Fatalf("%d cards, want none", n)
	}
}

// KIN-325: the repository chosen for a task or a card is kept on both, must belong to the project, and is where the
// planner starts; members see what there is to choose.
func TestTaskAndCardNameARepository(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	ctx := t.Context()
	choices, err := e.cp.wf.ProjectRepositories(ctx, ownerP, "p1")
	if err != nil || len(choices) == 0 {
		t.Fatalf("repositories to choose from: %v %v", choices, err)
	}
	repo := choices[0].Name
	task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint", Repository: repo})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := e.cp.wf.Task(ctx, task.ID); err != nil || got.Repository != repo {
		t.Fatalf("stored task: %+v %v", got, err)
	}
	var card trackerhttp.IssueView
	e.call(t, ownerP, "GET", "/api/issues/"+task.Issue().Key, nil, 200, &card)
	if card.Repository != repo {
		t.Fatalf("card of the task: %+v", card)
	}
	none, version := "", card.Version
	card = trackerhttp.IssueView{}
	e.call(t, ownerP, "PATCH", "/api/issues/"+task.Issue().Key, trackerhttp.PatchIssueRequest{Version: version, Repository: &none}, 200, &card)
	if card.Repository != "" {
		t.Fatalf("cleared: %+v", card)
	}
	foreign := "other/repo"
	e.call(t, ownerP, "PATCH", "/api/issues/"+card.Key, trackerhttp.PatchIssueRequest{Version: card.Version, Repository: &foreign}, 422, nil)
	e.call(t, ownerP, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "Elsewhere", Repository: foreign}, 422, nil)

	e.call(t, ownerP, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "From the board", Repository: repo, Assignee: "agent"}, 201, &card)
	var run struct{ TaskID string }
	e.call(t, ownerP, "POST", "/api/issues/"+card.Key+"/run", trackerhttp.RunIssueRequest{}, 200, &run)
	if got, err := e.cp.wf.Task(ctx, run.TaskID); err != nil || got.Repository != repo {
		t.Fatalf("task of the card: %+v %v", got, err)
	}
}

// KIN-369: what a person writes for a new task is the card's description, and the task shows it before there is a plan.
func TestTaskFromTheTasksPageKeepsItsTextOnTheCard(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	ctx := t.Context()
	task, err := e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Show a receipt link", Description: wanted})
	if err != nil {
		t.Fatal(err)
	}
	var card trackerhttp.IssueView
	e.call(t, ownerP, "GET", "/api/issues/"+task.Issue().Key, nil, 200, &card)
	if d := e.cp.detail(t, task.ID); card.Description != wanted || d.Description != wanted || d.Task.State != workflow.TaskCreated || d.CanAddFiles {
		t.Fatalf("card %q, task %q in %s", card.Description, d.Description, d.Task.State)
	}
}
