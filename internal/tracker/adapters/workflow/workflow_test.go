package workflow

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeWF struct {
	err   error
	runs  []workflowapp.LocalIssueRun
	tasks map[string]workflowapp.LocalIssueTask
}

func (f *fakeWF) StartForLocalIssue(_ context.Context, r workflowapp.LocalIssueRun) (string, error) {
	f.runs = append(f.runs, r)
	return "t1", f.err
}

func (f *fakeWF) LocalIssueTasks(context.Context, []string) (map[string]workflowapp.LocalIssueTask, error) {
	return f.tasks, nil
}

func (f *fakeWF) Task(_ context.Context, id string) (domain.Task, error) {
	if id == "broken" {
		return domain.Task{}, errors.New("disk")
	}
	if id != "t1" {
		return domain.Task{}, domain.ErrNotFound
	}
	return domain.Task{ID: id, State: domain.TaskCompleted}, nil
}

func (f *fakeWF) ActiveTasks(context.Context, string) ([]string, error) { return []string{"t1"}, nil }

func TestAdapterStartsAndTranslatesErrors(t *testing.T) {
	t.Parallel()
	wf := &fakeWF{}
	a := Adapter{WF: wf}
	id, err := a.StartForIssue(t.Context(), trackerapp.RunRequest{ProjectID: "p1", IssueID: "i1", IssueKey: "DEMO-1",
		Title: "Card", Actor: projects.Actor{UserID: "u1", Login: "max", Owner: true}})
	if err != nil || id != "t1" || wf.runs[0].Principal != (auth.Principal{UserID: "u1", Login: "max", Owner: true}) ||
		wf.runs[0].IssueKey != "DEMO-1" {
		t.Fatalf("start %s %v %+v", id, err, wf.runs)
	}
	for in, want := range map[error]error{workflowapp.ErrIssueTaskActive: trackerapp.ErrRunActive,
		workflowapp.ErrPlannerUnavailable: trackerapp.ErrAgentUnavailable, domain.ErrNotFound: tracker.ErrNotFound} {
		wf.err = in
		if _, err := a.StartForIssue(t.Context(), trackerapp.RunRequest{}); !errors.Is(err, want) {
			t.Errorf("%v -> %v, want %v", in, err, want)
		}
	}
	_, verr := domain.NewTask("t", "p1", "", "", "u1", time.Time{})
	wf.err = verr
	var ve *tracker.ValidationError
	if _, err := a.StartForIssue(t.Context(), trackerapp.RunRequest{}); !errors.As(err, &ve) || ve.Field != "title" {
		t.Errorf("validation -> %v", err)
	}
}

func TestAdapterCancelsOnlyAnActiveTask(t *testing.T) {
	t.Parallel()
	var cancelled []string
	wf := &fakeWF{tasks: map[string]workflowapp.LocalIssueTask{"i1": {TaskID: "t1", State: domain.TaskRunning}}}
	a := Adapter{WF: wf, Cancel: func(_ context.Context, p auth.Principal, taskID, _ string) error {
		cancelled = append(cancelled, p.UserID+":"+taskID)
		return nil
	}}
	if err := a.CancelForIssue(t.Context(), "i1", projects.Actor{UserID: "u1"}); err != nil || len(cancelled) != 1 || cancelled[0] != "u1:t1" {
		t.Fatalf("cancel %v %v", cancelled, err)
	}
	refused := Adapter{WF: wf, Cancel: func(context.Context, auth.Principal, string, string) error { return workflowapp.ErrForbidden }}
	if err := refused.CancelForIssue(t.Context(), "i1", projects.Actor{UserID: "u3"}); !errors.Is(err, tracker.ErrForbidden) {
		t.Fatalf("a member's cancel -> %v, want forbidden (403)", err)
	}
	wf.tasks["i1"] = workflowapp.LocalIssueTask{TaskID: "t1", State: domain.TaskCompleted}
	if err := a.CancelForIssue(t.Context(), "i1", projects.Actor{UserID: "u1"}); err != nil || len(cancelled) != 1 {
		t.Fatalf("a finished task was cancelled: %v %v", cancelled, err)
	}
	got, err := a.Tasks(t.Context(), []string{"i1"})
	if err != nil || got["i1"].State != "COMPLETED" {
		t.Fatalf("tasks %+v %v", got, err)
	}
}

// KIN-246: previous runs are read by task id; a deleted task is left out, a failed read is an error.
func TestAdapterReadsTasksByID(t *testing.T) {
	t.Parallel()
	a := Adapter{WF: &fakeWF{}}
	got, err := a.TasksByID(t.Context(), []string{"t1", "gone"})
	if err != nil || len(got) != 1 || got["t1"].State != "COMPLETED" {
		t.Fatalf("tasks = %+v %v", got, err)
	}
	if _, err := a.TasksByID(t.Context(), []string{"broken"}); err == nil {
		t.Fatal("a failed read was swallowed")
	}
}

// KIN-296: the workflow reads the tracker's refusals of a task's card as its own errors.
func TestCardErrorsAreTranslated(t *testing.T) {
	t.Parallel()
	for in, want := range map[error]error{tracker.ErrTooManyIssues: workflowapp.ErrBoardFull, tracker.ErrNotFound: domain.ErrNotFound,
		tracker.ErrForbidden: workflowapp.ErrForbidden} {
		if err := cardError(fmt.Errorf("adding: %w", in)); !errors.Is(err, want) {
			t.Errorf("%v -> %v, want %v", in, err, want)
		}
	}
	var ve *domain.ValidationError
	if err := cardError(&tracker.ValidationError{Field: "title", Code: "title_format"}); !errors.As(err, &ve) || ve.Field != "title" {
		t.Errorf("validation -> %v", err)
	}
	if err := cardError(nil); err != nil {
		t.Errorf("nil -> %v", err)
	}
}
