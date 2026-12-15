// Package workflow is the tracker's view of the workflow context (KIN-242): it starts a local card's task, reads
// the tasks of cards and the project's active tasks, and cancels a card's task, through the workflow's app API.
package workflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Service is the part of the workflow service the tracker uses.
type Service interface {
	StartForLocalIssue(ctx context.Context, r workflowapp.LocalIssueRun) (string, error)
	LocalIssueTasks(ctx context.Context, issueIDs []string) (map[string]workflowapp.LocalIssueTask, error)
	ActiveTasks(ctx context.Context, projectID string) ([]string, error)
	Task(ctx context.Context, id string) (workflow.Task, error)
}

// Adapter implements trackerapp.Workflow.
type Adapter struct {
	WF Service
	// Cancel cancels a task on behalf of the actor (the workflow's CancelTaskAs); nil: cancelling is not offered.
	Cancel func(ctx context.Context, p auth.Principal, taskID, reason string) error
}

var (
	_ trackerapp.Workflow   = Adapter{}
	_ trackerapp.TaskLookup = Adapter{}
)

func principal(a projects.Actor) auth.Principal {
	return auth.Principal{UserID: a.UserID, Login: a.Login, Owner: a.Owner}
}

// StartForIssue creates (or retries) the card's task and starts planning.
func (a Adapter) StartForIssue(ctx context.Context, r trackerapp.RunRequest) (string, error) {
	id, err := a.WF.StartForLocalIssue(ctx, workflowapp.LocalIssueRun{ProjectID: r.ProjectID, IssueID: r.IssueID,
		IssueKey: r.IssueKey, Title: r.Title, Repository: r.Repository, Principal: principal(r.Actor)})
	var ve *workflow.ValidationError
	var limit *workflow.LimitError
	switch {
	case errors.As(err, &limit):
		return "", &trackerapp.StartLimitError{Limit: limit.Limit, RetryAfter: limit.RetryAfter}
	case errors.Is(err, workflowapp.ErrForbidden):
		return "", fmt.Errorf("%w: %w", trackerapp.ErrRunForbidden, err)
	case errors.Is(err, workflowapp.ErrIssueTaskActive):
		return "", trackerapp.ErrRunActive
	case errors.Is(err, workflowapp.ErrPlannerUnavailable):
		return "", trackerapp.ErrAgentUnavailable
	case errors.Is(err, workflow.ErrNotFound):
		return "", fmt.Errorf("%w: %w", tracker.ErrNotFound, err)
	case errors.As(err, &ve):
		return "", &tracker.ValidationError{Field: ve.Field, Code: ve.Code}
	}
	return id, err
}

// Tasks returns the workflow task of each card that has one.
func (a Adapter) Tasks(ctx context.Context, issueIDs []string) (map[string]trackerapp.TaskSummary, error) {
	tasks, err := a.WF.LocalIssueTasks(ctx, issueIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]trackerapp.TaskSummary, len(tasks))
	for id, t := range tasks {
		out[id] = trackerapp.TaskSummary{TaskID: t.TaskID, State: string(t.State), BlockReason: string(t.BlockReason),
			BlockedAt: t.BlockedAt, UpdatedAt: t.UpdatedAt}
	}
	return out, nil
}

// TasksByID reads tasks by their own id (a card's previous runs, KIN-246); a task that is gone is left out.
func (a Adapter) TasksByID(ctx context.Context, taskIDs []string) (map[string]trackerapp.TaskSummary, error) {
	out := make(map[string]trackerapp.TaskSummary, len(taskIDs))
	for _, id := range taskIDs {
		t, err := a.WF.Task(ctx, id)
		if errors.Is(err, workflow.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = trackerapp.TaskSummary{TaskID: t.ID, State: string(t.State), BlockReason: string(t.BlockReason),
			BlockedAt: t.BlockedAt, UpdatedAt: t.UpdatedAt}
	}
	return out, nil
}

// ActiveTasks lists the project's tasks in a non-terminal state.
func (a Adapter) ActiveTasks(ctx context.Context, projectID string) ([]string, error) {
	return a.WF.ActiveTasks(ctx, projectID)
}

// CancelForIssue cancels the card's active task (a person moved the card to backlog, to do or done and confirmed
// the cancel, RFC §3.5). A card without an active task is left alone.
func (a Adapter) CancelForIssue(ctx context.Context, issueID string, actor projects.Actor) error {
	if a.Cancel == nil {
		return trackerapp.ErrAgentUnavailable
	}
	tasks, err := a.WF.LocalIssueTasks(ctx, []string{issueID})
	if err != nil {
		return err
	}
	t, ok := tasks[issueID]
	if !ok || t.State.Terminal() {
		return nil
	}
	err = a.Cancel(ctx, principal(actor), t.TaskID, "the card was moved out of the agent's columns")
	if errors.Is(err, workflowapp.ErrForbidden) { // a member stops only the tasks they created
		return fmt.Errorf("%w: %w", tracker.ErrForbidden, err)
	}
	return err
}

// Cards implements the workflow's TaskCards (KIN-296): a task created on the Tasks page gets its card.
type Cards struct{ Tracker *trackerapp.Service }

var _ workflowapp.TaskCards = Cards{}

// CardForTask adds the card; "" when the project's tasks come from another tracker.
func (c Cards) CardForTask(ctx context.Context, p auth.Principal, t workflowapp.ManualTask) (id, key string, err error) {
	id, key, err = c.Tracker.CardForTask(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner},
		t.ProjectID, tracker.IssueInput{Title: t.Title, Description: t.Description, Repository: t.Repository})
	return id, key, cardError(err)
}

// cardError translates the tracker's refusal of a task's card into the workflow's errors.
func cardError(err error) error {
	var ve *tracker.ValidationError
	switch {
	case errors.Is(err, tracker.ErrTooManyIssues):
		return fmt.Errorf("%w: %w", workflowapp.ErrBoardFull, err)
	case errors.Is(err, tracker.ErrNotFound):
		return fmt.Errorf("%w: %w", workflow.ErrNotFound, err)
	case errors.Is(err, tracker.ErrForbidden):
		return fmt.Errorf("%w: %w", workflowapp.ErrForbidden, err)
	case errors.As(err, &ve):
		return &workflow.ValidationError{Field: ve.Field, Code: ve.Code}
	}
	return err
}
