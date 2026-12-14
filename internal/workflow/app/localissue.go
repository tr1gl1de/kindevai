package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Local tracker cards (KIN-242, RFC KB KIN-A-34 §3.5): "Run with agent" on a card creates the card's workflow task
// (IssueRef local, tasks.local_issue_id) and starts planning. A card has at most one task: a failed one is retried,
// a cancelled or completed one lets go of the card and a new task takes it.

// ErrIssueTaskActive: the card's task is still running; a second run is refused (HTTP 409).
var ErrIssueTaskActive = errors.New("the card's task is still active")

// LocalIssueRun asks to start the agent for a local card. The tracker context authorised the request (the projects context's
// CanStartAgent) and checked its blocked-by gate; the workflow keeps its own planner checks.
type LocalIssueRun struct {
	ProjectID string
	IssueID   string // tracker_issues.id
	IssueKey  string // "<KEY>-<n>"
	Title     string // the card's title (untrusted: validated as a task title)
	// Repository is the one chosen on the card ("": the project's main one, KIN-325); one that left the project is ignored.
	Repository string
	Principal  auth.Principal
}

// StartForLocalIssue creates (or retries) the card's task and starts planning it, in the caller's transaction or
// its own. It returns the task's id. The card's title becomes the task's title (cut to the task limit).
func (s *Service) StartForLocalIssue(ctx context.Context, r LocalIssueRun) (string, error) {
	if s.Planning == nil && !s.DemoPlanner {
		return "", ErrPlannerUnavailable
	}
	ref := domain.LocalRef(r.IssueKey)
	if err := ref.Validate(); err != nil {
		return "", err
	}
	local := s.Repo
	var taskID string
	var retry bool
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := local.TaskByLocalIssue(ctx, r.IssueID)
		switch {
		case errors.Is(err, domain.ErrNotFound):
		case err != nil:
			return err
		case t.State == domain.TaskFailed && s.mayWork(ctx, r.Principal, t) == nil:
			taskID, retry = t.ID, true
			if t.Repository == r.Repository {
				return nil
			}
			_, err := s.updateTask(ctx, t.ID, func(_ context.Context, t *domain.Task, _ time.Time) error {
				t.Repository = r.Repository
				return nil
			})
			return err
		case !t.State.Terminal():
			return fmt.Errorf("task %s of card %s: %w", t.ID, r.IssueKey, ErrIssueTaskActive)
		default:
			if err := local.UnlinkLocalIssue(ctx, t.ID); err != nil {
				return err
			}
		}
		nt, err := domain.NewTask(s.NewID(), r.ProjectID, cutTitle(r.Title), "", r.Principal.UserID, s.now())
		if err != nil {
			return err
		}
		nt.LocalIssueID, nt.LocalIssueKey, nt.Repository = r.IssueID, ref.Key, r.Repository
		if _, err := s.Projects.Repositories(ctx, r.ProjectID); err != nil {
			return fmt.Errorf("project %s: %w", r.ProjectID, err)
		}
		if err := s.Repo.CreateTask(ctx, &nt); err != nil {
			if errors.Is(err, ErrDuplicateIssue) {
				return fmt.Errorf("card %s: %w", r.IssueKey, ErrIssueTaskActive)
			}
			return err
		}
		taskID = nt.ID
		if s.DemoPlanner {
			return nil
		}
		_, err = s.updateTask(ctx, nt.ID, func(ctx context.Context, t *domain.Task, now time.Time) error {
			if err := t.Transition(domain.TaskAnalyzing, domain.Reason{}, now); err != nil {
				return err
			}
			return s.createPlanningRun(ctx, t, r.Principal.UserID, domain.PlanningRun{}, now)
		})
		return err
	})
	if err != nil {
		return "", err
	}
	if retry || s.DemoPlanner {
		// A failed task's retry and the demo's scripted planner take the usual manual path (its own checks).
		if _, err := s.StartPlanning(ctx, r.Principal, taskID); err != nil {
			return "", err
		}
	}
	return taskID, nil
}

// cutTitle bounds a card title to the task title limit (a card allows the same 200 runes; this is a safety net).
func cutTitle(title string) string {
	if r := []rune(title); len(r) > domain.MaxTitleLen {
		return string(r[:domain.MaxTitleLen])
	}
	return title
}

// LocalIssueTask is what a card shows of its workflow task.
type LocalIssueTask struct {
	TaskID      string
	State       domain.TaskState
	BlockReason domain.WaitReason
	BlockedAt   time.Time
	UpdatedAt   time.Time
}

// localIssueBatch bounds the cards of one LocalIssueTasks query.
const localIssueBatch = 500

// LocalIssueTasks returns the workflow task of each of the cards that has one, keyed by card id (a board asks for
// every card it shows: one query per localIssueBatch cards).
func (s *Service) LocalIssueTasks(ctx context.Context, issueIDs []string) (map[string]LocalIssueTask, error) {
	out := make(map[string]LocalIssueTask, len(issueIDs))
	for part := range slices.Chunk(issueIDs, localIssueBatch) {
		tasks, err := s.Repo.ListTasks(ctx, TaskFilter{LocalIssueIDs: part}, len(part))
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			out[t.LocalIssueID] = LocalIssueTask{TaskID: t.ID, State: t.State, BlockReason: t.BlockReason,
				BlockedAt: t.BlockedAt, UpdatedAt: t.UpdatedAt}
		}
	}
	return out, nil
}

// maxIssueTasks bounds YouTrackIssueTasks: the newest tasks of a project.
const maxIssueTasks = 5000

// YouTrackIssueTasks returns the newest task of each of the project's YouTrack issues that has one, by issue id (KIN-378).
func (s *Service) YouTrackIssueTasks(ctx context.Context, projectID string) (map[string]LocalIssueTask, error) {
	tasks, err := s.Repo.ListTasks(ctx, TaskFilter{ProjectIDs: []string{projectID}, OfYouTrack: true}, maxIssueTasks)
	if err != nil {
		return nil, err
	}
	out := make(map[string]LocalIssueTask, len(tasks))
	for _, t := range tasks {
		if _, newer := out[t.YouTrackIssue]; !newer {
			out[t.YouTrackIssue] = LocalIssueTask{TaskID: t.ID, State: t.State, BlockReason: t.BlockReason, BlockedAt: t.BlockedAt, UpdatedAt: t.UpdatedAt}
		}
	}
	return out, nil
}

// maxActiveTasksListed bounds ActiveTasks: the provider switch only needs to know whether there are any.
const maxActiveTasksListed = 100

// ActiveTasks lists (up to maxActiveTasksListed of) the project's tasks in a non-terminal state (a tracker provider
// switch is refused while there are any, owner decision §12-3).
func (s *Service) ActiveTasks(ctx context.Context, projectID string) ([]string, error) {
	var states []domain.TaskState
	for _, st := range domain.AllTaskStates {
		if !st.Terminal() {
			states = append(states, st)
		}
	}
	tasks, err := s.Repo.ListTasks(ctx, TaskFilter{ProjectIDs: []string{projectID}, States: states}, maxActiveTasksListed)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	return ids, nil
}
