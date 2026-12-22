package sqlite_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The blockers' inputs (KIN-244): waiting steps with their last attempt only, the failed step of a failed run, active
// planner runs, the unmerged pull requests of the current run, and failures that aged out only without a card.
func TestBlockerState(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, func() time.Time { return t0 })
	repo := sqlite.New(d)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO projects(id, slug, name, created_at) VALUES ('p2', 'beta', 'Beta', 'x')")

	started := func(title string) (domain.Task, domain.Execution) {
		t.Helper()
		task, err := svc.CreateTask(ctx, "p1", title, "", "u1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SubmitPlan(ctx, task.ID, plan(), "planner"); err != nil {
			t.Fatal(err)
		}
		e, err := svc.StartExecution(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return task, e
	}
	waiting, e := started("waiting")
	st := e.StepByKey("backend")
	later := t0.Add(time.Minute)
	st.State, st.WaitReason = domain.StepWaiting, domain.WaitDecision
	st.Attempts = []domain.Attempt{{Number: 1, RunnerID: "r1", Fence: 1, State: domain.AttemptFailed, StartedAt: t0, FinishedAt: &t0},
		{Number: 2, RunnerID: "r1", Fence: 2, State: domain.AttemptCancelled, StartedAt: t0, FinishedAt: &later}}
	st.Fence = 2
	if err := repo.SaveExecution(ctx, &e); err != nil {
		t.Fatal(err)
	}

	verifying, e2 := started("verifying")
	for _, a := range []domain.GitArtifact{{Repository: "api", State: domain.ArtifactOpen},
		{Repository: "web", State: domain.ArtifactOpen, Merge: domain.MergeMerged}} {
		a.ExecutionID, a.TaskID, a.StepID, a.Branch, a.HeadSHA = e2.ID, verifying.ID, e2.Steps[0].ID, "feature/x", "h"
		a.CreatedAt, a.UpdatedAt = t0, t0
		if err := repo.SaveArtifact(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE executions SET state = 'SUCCEEDED', finished_at = 'x' WHERE id = ?", e2.ID)
	exec("UPDATE tasks SET state = 'VERIFYING' WHERE id = ?", verifying.ID)

	fail := func(id string, at time.Time) {
		exec("UPDATE executions SET state = 'FAILED', finished_at = 'x' WHERE task_id = ?", id)
		exec("UPDATE workflow_steps SET state = 'FAILED' WHERE step_key = 'lint' AND execution_id IN (SELECT id FROM executions WHERE task_id = ?)", id)
		exec("UPDATE tasks SET state = 'FAILED', reason = 'x', updated_at = ? WHERE id = ?", at.Format("2006-01-02T15:04:05.000000000Z07:00"), id)
	}
	failed, _ := started("failed")
	fail(failed.ID, t0)
	old, _ := started("failed long ago")
	fail(old.ID, t0.Add(-60*24*time.Hour))

	// Failures of cards: one still open (however old), one whose card someone closed.
	exec(`INSERT INTO tracker_columns(id, project_id, name, position, category, created_at)
		VALUES ('todo', 'p1', 'To do', 0, 'todo', 'x'), ('done', 'p1', 'Done', 1, 'done', 'x')`)
	for i, col := range []string{"todo", "done"} {
		exec(`INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at)
			VALUES (?, 'p1', ?, ?, 'a', 'Card', 'x', 'x')`, col+"-card", i+1, col)
		x, _ := started("failed in " + col)
		fail(x.ID, t0.Add(-60*24*time.Hour))
		exec("UPDATE tasks SET local_issue_id = ? WHERE id = ?", col+"-card", x.ID)
	}

	planned, err := svc.CreateTask(ctx, "p1", "planned", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartAnalysis(ctx, planned.ID); err != nil {
		t.Fatal(err)
	}
	run := domain.NewPlanningRun("run1", planned.ID, "u1", false, t0)
	retry := t0.Add(time.Minute)
	run.Agent, run.WaitReason, run.WaitDetail, run.NotBefore = "claude", domain.WaitRunner, "no runner", &retry
	run.Context, run.Result = domain.PlanningContext{IssueText: "the card's text"}, "an answer"
	if err := repo.CreatePlanningRun(ctx, &run); err != nil {
		t.Fatal(err)
	}

	// KIN-568: the open questions of the projects' steps; a closed one and another project's are left out.
	for i, q := range [][3]string{{"p1", st.ID, "open"}, {"p1", "old-step", "cancelled"}, {"p2", "p2-step", "open"}} {
		exec("PRAGMA foreign_keys = OFF")
		exec(`INSERT INTO decision_requests(id, task_id, project_id, execution_id, step_id, step_key, fence, runner_id, agent,
			session, kind, question, options, recommended, state, answer, answered_by, reason, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, 'backend', ? + 1, 'r1', 'claude', '', 'choice', 'Which one?', '[]', '', ?, '', '', '', 'x', 'x')`,
			i, waiting.ID, q[0], e.ID, q[1], i, q[2])
		exec("PRAGMA foreign_keys = ON")
	}

	got, err := repo.BlockerState(ctx, []string{"p1"}, t0.Add(-domain.FailedBlockerAge))
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]bool{}
	for _, x := range got.Tasks {
		titles[x.Title] = true
	}
	if len(titles) != 5 || titles["failed long ago"] || titles["failed in done"] || !titles["failed in todo"] || !titles["planned"] {
		t.Errorf("tasks %v", titles)
	}
	if len(got.Steps) != 3 {
		t.Fatalf("steps %+v", got.Steps)
	}
	steps := map[string]app.BlockedStep{} // by task: the executions start at the same time, so their order is the ids'
	for _, x := range got.Steps {
		steps[x.TaskID] = x
	}
	if s := steps[waiting.ID]; s.Step.Key != "backend" || len(s.Step.Attempts) != 1 ||
		s.Step.Attempts[0].Number != 2 || !s.Step.Attempts[0].FinishedAt.Equal(later) || !s.Started.Equal(t0) {
		t.Errorf("waiting step %+v", s)
	}
	if s := steps[failed.ID]; s.Step.Key != "lint" {
		t.Errorf("failed step %+v", s)
	}
	if len(got.Planning) != 1 || got.Planning[0].ID != "run1" {
		t.Errorf("planning %+v", got.Planning)
	}
	// Every poll of an unchanged board reads the runs: without the card's text and the answer (KIN-253).
	if p := got.Planning[0]; p.TaskID != planned.ID || p.Kind != domain.PlanningKindPlan || p.State != domain.PlanningQueued ||
		p.Agent != "claude" || p.WaitReason != domain.WaitRunner || p.WaitDetail != "no runner" || !p.CreatedAt.Equal(t0) ||
		p.NotBefore == nil || !p.NotBefore.Equal(retry) || !reflect.DeepEqual(p.Context, domain.PlanningContext{}) || p.Result != "" {
		t.Errorf("planning run %+v", p)
	}
	if !reflect.DeepEqual(got.Questions, map[string]string{st.ID: "Which one?"}) {
		t.Errorf("questions %v", got.Questions)
	}
	if len(got.Artifacts) != 1 || got.Artifacts[0].Repository != "api" {
		t.Errorf("artifacts %+v", got.Artifacts)
	}
	for _, ids := range [][]string{{"p2"}, nil} {
		if s, err := repo.BlockerState(ctx, ids, t0); err != nil || len(s.Tasks)+len(s.Steps)+len(s.Planning)+len(s.Artifacts) != 0 {
			t.Errorf("projects %v: %+v %v", ids, s, err)
		}
	}
}

// A board's cards read their tasks in one query, whatever their number.
func TestTasksOfLocalCards(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	for _, q := range []string{
		"INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES ('col', 'p1', 'To do', 0, 'todo', 'x')",
		`INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at)
			VALUES ('c1', 'p1', 1, 'col', 'a', 'One', 'x', 'x'), ('c2', 'p1', 2, 'col', 'b', 'Two', 'x', 'x')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	task, err := svc.CreateTask(ctx, "p1", "One", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, "UPDATE tasks SET local_issue_id = 'c1' WHERE id = ?", task.ID); err != nil {
		t.Fatal(err)
	}
	got, err := svc.LocalIssueTasks(ctx, []string{"c1", "c2"})
	if err != nil || len(got) != 1 || got["c1"].TaskID != task.ID || got["c1"].State != domain.TaskCreated {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := svc.LocalIssueTasks(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no cards: %+v %v", got, err)
	}
	if ts, err := sqlite.New(d).ListTasks(ctx, app.TaskFilter{}, 10); err != nil || ts != nil {
		t.Fatalf("an empty filter selects nothing: %+v %v", ts, err)
	}
}
