package main

import (
	"cmp"
	"context"
	"slices"

	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The chat's commands /tasks and /waiting read the task list the panel shows (GET /api/tasks), as the person who typed
// the command: the same rights, the same groups of the owner's states.

// taskLister is the workflow's task list.
type taskLister interface {
	ListTasks(ctx context.Context, p auth.Principal, q workflowapp.TaskQuery) (workflowapp.TaskList, error)
}

// orchestratorBoard lists tasks for the commands of the orchestrator's chat.
type orchestratorBoard struct{ wf taskLister }

func (b orchestratorBoard) Tasks(ctx context.Context, p auth.Principal, projectIDs []string, waiting bool, limit int) ([]orchdomain.CommandTask, bool, error) {
	if len(projectIDs) == 0 {
		return nil, false, nil
	}
	q := workflowapp.TaskQuery{Counts: true} // with the groups, so each task says how it stands for the owner
	if waiting {
		q = workflowapp.TaskQuery{Group: workflow.OwnerWaiting}
	}
	if len(projectIDs) == 1 {
		q.ProjectID = projectIDs[0]
	}
	list, err := b.wf.ListTasks(ctx, p, q)
	if err != nil {
		return nil, false, err
	}
	var out []orchdomain.CommandTask
	more := list.Truncated
	for _, it := range list.Tasks {
		if !slices.Contains(projectIDs, it.Task.ProjectID) { // every visible project was listed: keep the chat's own
			continue
		}
		if len(out) == limit {
			more = true
			break
		}
		out = append(out, orchdomain.CommandTask{ID: it.Task.ID, Key: cmp.Or(it.Task.YouTrackIssue, it.Task.LocalIssueKey), Title: it.Task.Title,
			Group: string(it.Group), ProjectID: it.Task.ProjectID})
	}
	return out, more, nil
}
