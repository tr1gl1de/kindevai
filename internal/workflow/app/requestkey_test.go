package app

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

const formKey = "0b6c7d1e-2f3a-4b5c-8d9e-0a1b2c3d4e5f"

// KIN-397 AC (new task form): a retry of the form's submission whose answer was lost gets the task the first try
// created, not a second one. The key is the creator's and the project's, and counts for 24 hours.
func TestCreateTaskWithTheSameRequestKeyGivesTheSameTask(t *testing.T) {
	t.Parallel()
	e := accessEnv()
	ctx := t.Context()
	create := func(p auth.Principal, project, title string) domain.Task {
		t.Helper()
		task, err := e.svc.CreateTaskAs(ctx, p, ManualTask{ProjectID: project, Title: title, RequestKey: formKey})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	first := create(admin, "p1", "Login page")
	if again := create(admin, "p1", "Login page"); again.ID != first.ID {
		t.Fatalf("a retry made a second task: %s, %s", first.ID, again.ID)
	}
	if n := len(e.repo.tasks); n != 1 {
		t.Fatalf("%d tasks", n)
	}
	if other := create(owner, "p1", "Login page"); other.ID == first.ID {
		t.Fatal("another person's key took the task")
	}
	if elsewhere := create(owner, "p2", "Login page"); elsewhere.ID == first.ID {
		t.Fatal("the key of another project took the task")
	}
	e.clock.Add(24*time.Hour + time.Second)
	if later := create(admin, "p1", "Login page"); later.ID == first.ID {
		t.Fatal("a key past its window still stands for the task")
	}
	if old, _ := e.repo.Task(ctx, first.ID); old.RequestKey != "" {
		t.Fatalf("the old task kept the key: %q", old.RequestKey)
	}
	// Without a key every try creates, as before; a malformed key is refused.
	a, _ := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "No key"})
	b, _ := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "No key"})
	if a.ID == b.ID {
		t.Fatal("tasks without a key are one")
	}
	var ve *domain.ValidationError
	if _, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "x", RequestKey: "bad key"}); !errors.As(err, &ve) || ve.Field != "requestKey" {
		t.Fatalf("malformed key: %v", err)
	}
}

// KIN-397 AC (YouTrack "Run with agent"): a retry of the run gets the task the first try created, also when that task
// has ended meanwhile (a run without the key would start a new one).
func TestYouTrackRunWithTheSameRequestKeyGivesTheSameTask(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	run := func() YouTrackIssueStart {
		t.Helper()
		out, err := e.svc.StartForYouTrackIssue(t.Context(), YouTrackIssueRun{ProjectID: "p1", IssueID: "SHOP-1", Title: "SHOP-1: Pay",
			Plan: true, Principal: admin, RequestKey: formKey})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := run()
	if !first.Created || first.Again {
		t.Fatalf("first run: %+v", first)
	}
	e.finish(t, first.TaskID, domain.TaskCompleted)
	again := run()
	if again != (YouTrackIssueStart{TaskID: first.TaskID, Created: true, Planned: true, Again: true}) {
		t.Fatalf("the retry: %+v", again)
	}
	// The same key for another issue is no retry of this run: refused, nothing started.
	var ve *domain.ValidationError
	if _, err := e.svc.StartForYouTrackIssue(t.Context(), YouTrackIssueRun{ProjectID: "p1", IssueID: "SHOP-2", Title: "SHOP-2: Refund",
		Plan: true, Principal: admin, RequestKey: formKey}); !errors.As(err, &ve) || ve.Code != "reused" {
		t.Fatalf("another issue with the key: %v", err)
	}
}
