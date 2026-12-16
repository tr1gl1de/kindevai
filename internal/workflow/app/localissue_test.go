package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// finish forces the card task into a terminal state and ends its planning runs (as a failed or cancelled run
// would).
func (e plannerEnv) finish(t *testing.T, taskID string, st domain.TaskState) {
	t.Helper()
	e.repo.mu.Lock()
	tk := e.repo.tasks[taskID]
	tk.State, tk.Version = st, tk.Version+1
	e.repo.tasks[taskID] = tk
	e.repo.mu.Unlock()
	e.plans.mu.Lock()
	for id, r := range e.plans.runs {
		if r.TaskID == taskID && r.State.Active() {
			r.State = domain.PlanningFailed
			e.plans.runs[id] = r
		}
	}
	e.plans.mu.Unlock()
}

func (r *memRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.tasks)
}

// runCard starts the agent for card i1 (key DEMO-3) of project p1 as the project admin.
func runCard(t *testing.T, s *Service) (string, error) {
	t.Helper()
	return s.StartForLocalIssue(t.Context(), LocalIssueRun{ProjectID: "p1", IssueID: "i1", IssueKey: "DEMO-3",
		Title: "Fix the login form", Principal: admin})
}

// KIN-242 AC: "Run with agent" creates exactly one task per card and starts planning; the card's text is read in
// the same transaction (no outbox) and reaches the planner fenced as tracker-issue.
func TestRunWithAgentCreatesOneTaskPerCard(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	ob := &alertOutbox{}
	src := &fakeIssueContext{ctx: domain.PlanningContext{IssueText: "The form accepts an empty e-mail."}}
	e.svc.Outbox, e.svc.IssueContext = ob, src
	id, err := runCard(t, e.svc)
	if err != nil {
		t.Fatal(err)
	}
	task, _ := e.repo.Task(t.Context(), id)
	if task.State != domain.TaskAnalyzing || task.LocalIssueID != "i1" || task.Issue() != domain.LocalRef("DEMO-3") {
		t.Fatalf("task %+v", task)
	}
	if r := e.run(t, id); r.State != domain.PlanningQueued || r.Context.IssueText == "" {
		t.Fatalf("run %+v: the card's context is read at once", r)
	}
	if len(ob.msgs) != 0 {
		t.Fatalf("a local card needs no outbox message: %+v", ob.msgs)
	}
	if len(src.calls) != 1 || src.calls[0] != "p1 DEMO-3" {
		t.Fatalf("context calls %v", src.calls)
	}
	a := e.assigned(t)
	if !strings.Contains(a.Prompt, `<untrusted source="tracker-issue" id="DEMO-3">`+"\nThe form accepts an empty e-mail.\n</untrusted>") ||
		!strings.Contains(a.Prompt, "Tracker issue: DEMO-3") {
		t.Fatalf("prompt:\n%s", a.Prompt)
	}

	// A second run while the task is active is refused; the card keeps its one task.
	if _, err := runCard(t, e.svc); !errors.Is(err, ErrIssueTaskActive) {
		t.Fatalf("second run = %v, want ErrIssueTaskActive", err)
	}
	if got := e.repo.count(); got != 1 {
		t.Fatalf("%d tasks, want 1", got)
	}
}

// A failed card task is retried by the next run (same task); a cancelled or completed one is replaced by a new
// task, and the old one lets go of the card.
func TestRunWithAgentRetriesOrReplacesAFinishedTask(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	id, err := runCard(t, e.svc)
	if err != nil {
		t.Fatal(err)
	}
	e.finish(t, id, domain.TaskFailed)
	again, err := runCard(t, e.svc)
	if err != nil || again != id {
		t.Fatalf("retry = %s, %v; want the same task %s", again, err, id)
	}
	if tk, _ := e.repo.Task(t.Context(), id); tk.State != domain.TaskAnalyzing {
		t.Fatalf("retried task %s", tk.State)
	}
	// KIN-325: the card names another repository meanwhile: the retry starts there.
	e.finish(t, id, domain.TaskFailed)
	if same, err := e.svc.StartForLocalIssue(t.Context(), LocalIssueRun{ProjectID: "p1", IssueID: "i1", IssueKey: "DEMO-3", Title: "Fix the login form",
		Repository: "acme/web", Principal: admin}); err != nil || same != id {
		t.Fatalf("retry elsewhere = %s, %v", same, err)
	}
	if tk, _ := e.repo.Task(t.Context(), id); tk.Repository != "acme/web" {
		t.Fatalf("the retried task starts in %q", tk.Repository)
	}
	e.finish(t, id, domain.TaskCancelled)
	next, err := runCard(t, e.svc)
	if err != nil || next == id {
		t.Fatalf("after cancel = %s, %v; want a new task", next, err)
	}
	if old, _ := e.repo.Task(t.Context(), id); old.LocalIssueID != "" {
		t.Fatalf("the cancelled task still holds the card: %+v", old)
	}
	if tk, _ := e.repo.Task(t.Context(), next); tk.LocalIssueID != "i1" || tk.State != domain.TaskAnalyzing {
		t.Fatalf("new task %+v", tk)
	}
}

func TestRunWithAgentNeedsThePlanner(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	e.svc.Planning = nil
	if _, err := runCard(t, e.svc); !errors.Is(err, ErrPlannerUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if e.repo.count() != 0 {
		t.Fatal("no task without a planner")
	}
}

// KIN-242: a local card's task writes back to the card (routed by IssueRef), names the card in its pull request
// and has no YouTrack publication.
func TestLocalCardTaskWritesBackThroughTheIssueRef(t *testing.T) {
	t.Parallel()
	e, s, _ := newSyncEnv()
	task, err := e.svc.CreateTask(t.Context(), "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	e.repo.mu.Lock()
	tk := e.repo.tasks[task.ID]
	tk.LocalIssueID, tk.LocalIssueKey = "i1", "DEMO-3"
	e.repo.tasks[task.ID] = tk
	e.repo.mu.Unlock()
	if _, err := e.svc.StartAnalysis(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	refs := append([]domain.IssueRef(nil), s.refs...)
	s.mu.Unlock()
	if len(refs) == 0 || refs[len(refs)-1] != domain.LocalRef("DEMO-3") {
		t.Fatalf("write-back refs %v", refs)
	}
	tk, _ = e.repo.Task(t.Context(), task.ID)
	if pr := pullRequestFor(tk, nil, domain.GitArtifact{}); !strings.HasPrefix(pr.Title, "DEMO-3: Login") {
		t.Fatalf("PR title %q", pr.Title)
	}
	s.pub = Publication{Pending: 1}
	d, err := e.svc.TaskDetail(t.Context(), auth.Principal{UserID: "u1"}, task.ID)
	if err != nil || d.Publication != nil {
		t.Fatalf("a local card has no YouTrack publication: %+v %v", d.Publication, err)
	}
}
