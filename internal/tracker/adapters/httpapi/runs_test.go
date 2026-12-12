package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// KIN-246 AC: a card keeps its previous runs reachable after a re-run took the card over: every task the agent ran
// for it, newest first, with its state now; also the runs older than the run events (known from agent comments).
func TestIssueRunsKeepPreviousTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if _, err := e.db.ExecContext(t.Context(), `INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version)
		VALUES ('t-old', 'p1', 'A', 'CANCELLED', 'x', 'x', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Repo.SaveComment(t.Context(), domain.Comment{ID: "m1", IssueID: v.ID, AuthorKind: domain.AuthorAgent,
		TaskID: "t-old", Body: "Plan accepted", CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	ev := func(task string, at time.Time, actor string) domain.IssueEvent {
		return domain.IssueEvent{IssueID: v.ID, At: at, Actor: actor, Field: domain.EventRun, New: task}
	}
	if err := e.svc.Repo.AppendEvents(t.Context(), []domain.IssueEvent{
		ev("t-done", base.Add(time.Hour), "user:u-admin"),
		ev("t-gone", base.Add(2*time.Hour), "user:u-admin"),
		ev("t-now", base.Add(3*time.Hour), "user:u-owner"),
		ev("t-now", base.Add(4*time.Hour), "user:u-admin"), // the retry of the same task is the same run
	}); err != nil {
		t.Fatal(err)
	}
	e.wf.tasks[v.ID] = app.TaskSummary{TaskID: "t-now", State: "BLOCKED", BlockReason: "runner"}
	e.wf.byID = map[string]app.TaskSummary{"t-old": {TaskID: "t-old", State: "CANCELLED"},
		"t-done": {TaskID: "t-done", State: "COMPLETED"}, "t-now": e.wf.tasks[v.ID]}

	var runs []IssueRunView
	e.ok(e.do("bob", "GET", "/api/issues/demo-1/runs", nil), http.StatusOK, &runs)
	if len(runs) != 3 {
		t.Fatalf("runs = %+v, want t-now, t-done, t-old (a deleted task is left out)", runs)
	}
	if r := runs[0]; r.TaskID != "t-now" || !r.Current || r.State != "BLOCKED" || r.BlockReason != "runner" ||
		r.StartedByName != "owner" || !r.StartedAt.Equal(base.Add(3*time.Hour)) {
		t.Errorf("current run = %+v", r)
	}
	if r := runs[1]; r.TaskID != "t-done" || r.Current || r.State != "COMPLETED" || r.StartedByName != "admin" {
		t.Errorf("previous run = %+v", r)
	}
	if r := runs[2]; r.TaskID != "t-old" || r.StartedByName != "" || !r.StartedAt.Equal(base) {
		t.Errorf("run known from a comment = %+v", r)
	}
	if w := e.do("eve", "GET", "/api/issues/DEMO-1/runs", nil); w.Code != http.StatusNotFound {
		t.Errorf("outsider = %d", w.Code)
	}
	if w := e.do("bob", "GET", "/api/issues/DEMO-9/runs", nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown card = %d", w.Code)
	}
}

// A card whose task started before its runs were recorded still lists that task; a card never run lists nothing.
func TestIssueRunsOfAnUnrecordedTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	w := e.do("alice", "GET", "/api/issues/DEMO-1/runs", nil)
	if w.Code != http.StatusOK || w.Body.String() != "[]\n" {
		t.Fatalf("no runs = %d %q", w.Code, w.Body)
	}
	e.wf.tasks[v.ID] = app.TaskSummary{TaskID: "t1", State: "RUNNING"}
	e.wf.byID = map[string]app.TaskSummary{"t1": e.wf.tasks[v.ID]}
	var runs []IssueRunView
	e.ok(e.do("alice", "GET", "/api/issues/DEMO-1/runs", nil), http.StatusOK, &runs)
	if len(runs) != 1 || runs[0].TaskID != "t1" || !runs[0].Current || runs[0].StartedAt != nil {
		t.Fatalf("runs = %+v", runs)
	}
}

// KIN-246 AC: the history reads without ids — who did it, the assignee's login, label and column names (the agent
// writes column ids, people's moves names).
func TestHistoryNamesPeopleLabelsAndColumns(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var l LabelView
	e.ok(e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "ui", Color: "#3366ff"}), http.StatusCreated, &l)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	assignee, labels := "user:u-bob", []string{l.ID}
	e.ok(e.do("alice", "PATCH", "/api/issues/DEMO-1", PatchIssueRequest{Version: v.Version, Assignee: &assignee,
		LabelIDs: &labels}), http.StatusOK, nil)
	todo, doing := e.column("p1", domain.CategoryTodo), e.column("p1", domain.CategoryInProgress)
	if err := e.svc.Repo.AppendEvents(t.Context(), []domain.IssueEvent{{IssueID: v.ID, At: time.Now(),
		Actor: app.ActorAgent, Field: "column", Old: todo, New: doing}, {IssueID: v.ID, At: time.Now(),
		Actor: app.ActorAgent, Field: "column", Old: doing, New: "id-gone"}}); err != nil {
		t.Fatal(err)
	}
	got := map[string]IssueEventView{}
	for _, ev := range e.history("DEMO-1") {
		got[ev.Field] = ev
	}
	if ev := got["assignee"]; ev.ActorName != "alice" || ev.NewText != "bob" || ev.New != "user:u-bob" {
		t.Errorf("assignee event = %+v", ev)
	}
	if ev := got["labels"]; ev.NewText != "ui" || ev.OldText != "" {
		t.Errorf("labels event = %+v", ev)
	}
	h := e.history("DEMO-1")
	if ev := h[len(h)-2]; ev.Actor != "agent" || ev.ActorName != "" || ev.OldText != "To do" || ev.NewText != "In progress" {
		t.Errorf("column event = %+v", ev)
	}
	if ev := got["column"]; ev.OldText != "In progress" || ev.NewText != "" { // a deleted column: no raw id as its name
		t.Errorf("move to a deleted column = %+v", ev)
	}
}
