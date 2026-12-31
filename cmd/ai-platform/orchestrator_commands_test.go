package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeTaskList struct {
	list  workflowapp.TaskList
	err   error
	asked []workflowapp.TaskQuery
	as    []string
}

func (f *fakeTaskList) ListTasks(_ context.Context, p auth.Principal, q workflowapp.TaskQuery) (workflowapp.TaskList, error) {
	f.asked, f.as = append(f.asked, q), append(f.as, p.UserID)
	return f.list, f.err
}

// /tasks and /waiting read the panel's task list as the person who typed the command, for the chat's projects only.
func TestOrchestratorBoardListsTheChatsTasks(t *testing.T) {
	t.Parallel()
	item := func(id, project, issue, local string, g workflow.OwnerState) workflowapp.TaskListItem {
		return workflowapp.TaskListItem{Task: workflow.Task{ID: id, ProjectID: project, Title: "Title " + id, YouTrackIssue: issue, LocalIssueKey: local}, Group: g}
	}
	f := &fakeTaskList{list: workflowapp.TaskList{Tasks: []workflowapp.TaskListItem{
		item("t1", "p1", "KIN-7", "LOC-1", workflow.OwnerWaiting), item("t2", "p9", "", "", workflow.OwnerWorking), item("t3", "p2", "", "LOC-2", workflow.OwnerDone),
	}}}
	b := orchestratorBoard{f}
	p := auth.Principal{UserID: "u1"}
	got, more, err := b.Tasks(t.Context(), p, []string{"p1"}, false, 20)
	if err != nil || more || len(got) != 1 || fmt.Sprint(got[0]) != "{t1 KIN-7 Title t1 waiting p1}" {
		t.Fatalf("%v %v %v", got, more, err)
	}
	if q := f.asked[0]; q.ProjectID != "p1" || !q.Counts || q.Group != "" || f.as[0] != "u1" {
		t.Fatalf("asked %+v as %s", q, f.as[0])
	}
	// A main chat: every project of the chat, and none outside it.
	got, more, err = b.Tasks(t.Context(), p, []string{"p1", "p2"}, true, 20)
	if err != nil || more || len(got) != 2 || got[1].ID != "t3" || got[1].Key != "LOC-2" || got[1].ProjectID != "p2" {
		t.Fatalf("%v %v %v", got, more, err)
	}
	if q := f.asked[1]; q.ProjectID != "" || q.Group != workflow.OwnerWaiting {
		t.Fatalf("asked %+v", q)
	}
	if got, more, err = b.Tasks(t.Context(), p, []string{"p1", "p2"}, false, 1); err != nil || !more || len(got) != 1 {
		t.Fatalf("the limit: %v %v %v", got, more, err)
	}
	f.list.Truncated = true
	if _, more, _ = b.Tasks(t.Context(), p, []string{"p1"}, false, 20); !more {
		t.Fatal("a cut list does not say so")
	}
	if got, _, err := b.Tasks(t.Context(), p, nil, false, 20); err != nil || len(got) != 0 || len(f.asked) != 4 {
		t.Fatalf("no project: %v %v, asked %d times", got, err, len(f.asked))
	}
	f.err = errors.New("down")
	if _, _, err := b.Tasks(t.Context(), p, []string{"p1"}, false, 20); !errors.Is(err, f.err) {
		t.Fatalf("err %v", err)
	}
}
