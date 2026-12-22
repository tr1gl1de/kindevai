package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-398: while a task works its managers write to the agent; readers of the project see the notes; others get 404;
// a task that does not work takes none.
func TestAgentNotesAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Planning, svc.Discussion, svc.AgentNotes = repo, repo, repo
	svc.Access = access{"owner": {"p1": app.RoleOwner}, "viewer": {"p1": "viewer"}, "outsider": {"p2": app.RoleProjectAdmin}}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Notes", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: domain.RiskL1, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A", Repository: "acme/app"}}}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPlan(ctx, task.ID, plan, "owner"); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/notes"
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"early"}`, nil); code != http.StatusConflict {
		t.Fatalf("a READY task: %d", code)
	}
	if _, err := svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	var made AgentNoteView
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"Name it bills"}`, &made); code != http.StatusCreated || made.Text != "Name it bills" {
		t.Fatalf("owner writes: %d %+v", code, made)
	}
	if code := call(t, srv, "viewer", http.MethodPost, path, `{"text":"x"}`, nil); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Fatalf("viewer writes: %d", code)
	}
	// KIN-430: the same note sent again with its request key (a lost answer) is stored once.
	var keyed, again AgentNoteView
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"Use cents","requestKey":"note-0001"}`, &keyed); code != http.StatusCreated {
		t.Fatalf("keyed note: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"Use cents","requestKey":"note-0001"}`, &again); code != http.StatusOK || again.ID != keyed.ID {
		t.Fatalf("same key: %d %+v", code, again)
	}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"text":"x","requestKey":"bad key"}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("malformed key: %d", code)
	}
	// KIN-620: the author reads their key back, to tell that a message whose answer was lost arrived; nobody else does.
	var mine AgentNotesView
	if call(t, srv, "owner", http.MethodGet, path, "", &mine); len(mine.Notes) != 2 || mine.Notes[1].RequestKey != "note-0001" {
		t.Fatalf("the author's key: %+v", mine.Notes)
	}
	var seen AgentNotesView
	defer func() {
		if len(seen.Notes) != 2 || seen.Notes[1].RequestKey != "" {
			t.Errorf("a reader sees the key: %+v", seen.Notes)
		}
	}()
	if code := call(t, srv, "viewer", http.MethodGet, path, "", &seen); code != http.StatusOK || len(seen.Notes) != 2 || seen.CanWrite || seen.Notes[0].Read != nil ||
		seen.MaxMessageChars != domain.MaxAgentNoteChars {
		t.Fatalf("viewer reads: %d %+v", code, seen)
	}
	if code := call(t, srv, "outsider", http.MethodGet, path, "", nil); code != http.StatusNotFound {
		t.Fatalf("outsider: %d", code)
	}
}

// KIN-532: the interrupt endpoint is the notes' rights: a task that runs no agent answers 409 not_interruptible (nothing
// stored), a reader of the project may not interrupt, a stranger gets 404, a bad key 422.
func TestInterruptAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Planning, svc.Discussion, svc.AgentNotes = repo, repo, repo
	svc.Access = access{"owner": {"p1": app.RoleOwner}, "viewer": {"p1": "viewer"}, "outsider": {"p2": app.RoleProjectAdmin}}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Interrupt", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: domain.RiskL1, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A", Repository: "acme/app"}}}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPlan(ctx, task.ID, plan, "owner"); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/interrupt"
	svc.Dispatcher = noDispatch{}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"message":"stop"}`, nil); code != http.StatusConflict {
		t.Fatalf("a READY task: %d", code)
	}
	if _, err := svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if code := call(t, srv, "viewer", http.MethodPost, path, `{"message":"stop"}`, nil); code != http.StatusForbidden && code != http.StatusNotFound {
		t.Fatalf("viewer: %d", code)
	}
	if code := call(t, srv, "outsider", http.MethodPost, path, `{"message":"stop"}`, nil); code != http.StatusNotFound {
		t.Fatalf("outsider: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, path, `{"message":"stop","requestKey":"bad key"}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("malformed key: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPost, "/api/tasks/nope/interrupt", `{"message":"stop"}`, nil); code != http.StatusNotFound {
		t.Fatalf("unknown task: %d", code)
	}
	// no attempt runs yet: the message waits for the next one (202, queued)
	var queued InterruptView
	if code := call(t, srv, "owner", http.MethodPost, path, `{"message":"stop"}`, &queued); code != http.StatusAccepted || queued.Status != "queued" ||
		queued.Note.Text != "stop" || len(queued.Steps) != 0 {
		t.Fatalf("queued: %d %+v", code, queued)
	}
	var seen AgentNotesView
	if code := call(t, srv, "owner", http.MethodGet, "/api/tasks/"+task.ID+"/notes", "", &seen); code != http.StatusOK || len(seen.Notes) != 1 {
		t.Fatalf("only the accepted interrupt left a note: %d %+v", code, seen)
	}
}

// noDispatch is a dispatcher that sends nothing.
type noDispatch struct{}

func (noDispatch) Assign(context.Context, string, app.Assignment) error { return nil }

func (noDispatch) Cancel(context.Context, string, string, int64, string) error { return nil }

// KIN-532: the interrupt's marks are states in the attempt's view, not errors: the pending mark and the interrupted end
// show an empty error with a flag; a real error stays.
func TestAttemptViewShowsInterruptStatesNotErrors(t *testing.T) {
	t.Parallel()
	pending := domain.Attempt{State: domain.AttemptRunning, Error: domain.InterruptRequestedMark}
	ended := domain.Attempt{State: domain.AttemptCancelled, Error: domain.InterruptedReason}
	failed := domain.Attempt{State: domain.AttemptFailed, Error: "boom"}
	if attemptError(pending) != "" || !pending.InterruptPending() || attemptError(ended) != "" || !ended.Interrupted() ||
		attemptError(failed) != "boom" {
		t.Fatal("interrupt marks leak as errors")
	}
}
