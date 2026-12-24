package app

import (
	"context"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TaskFilter selects tasks in the repository: by project, state, id and local card (an empty list does not filter,
// but a query needs ProjectIDs, TaskIDs or LocalIssueIDs).
type TaskFilter struct {
	ProjectIDs    []string
	States        []domain.TaskState
	TaskIDs       []string
	LocalIssueIDs []string // tracker_issues.id (KIN-244)
	OfYouTrack    bool     // only tasks of a YouTrack issue (KIN-378)
	// Before keeps the tasks that come after it in the list's order, newest first (KIN-627). The list only: the sums
	// and counts of a filter do not take it.
	Before *TaskCursor
}

// ExecutionSpan is when a task's first execution was created and its last one finished (nil while one runs).
type ExecutionSpan struct {
	Start time.Time
	End   *time.Time
}

// TaskTime is a task's agent time (the sum of its attempts' work periods, KIN-25) and, separately, its calendar
// duration (from its first execution's start to its last one's end, or now while one runs): parallel agents make
// the agent time larger than the calendar time.
type TaskTime struct {
	Agent    domain.AgentTime
	Calendar time.Duration
	Running  bool // an execution runs: the calendar duration counts up to now
	Started  bool // the task has an execution
}

// taskTimes returns the time of the tasks ids and the agent time of every task f selects.
func (s *Service) taskTimes(ctx context.Context, f TaskFilter, ids []string) (map[string]TaskTime, domain.AgentTime, error) {
	now := s.now()
	agent, total, err := s.Repo.AgentTimes(ctx, f, ids, now)
	if err != nil {
		return nil, total, err
	}
	out := make(map[string]TaskTime, len(ids))
	for _, id := range ids {
		out[id] = TaskTime{Agent: agent[id]}
	}
	if len(ids) == 0 {
		return out, total, nil
	}
	spans, err := s.Repo.ExecutionSpans(ctx, ids)
	if err != nil {
		return nil, total, err
	}
	for id, sp := range spans {
		t, ok := out[id]
		if !ok {
			continue
		}
		end := now
		if sp.End != nil {
			end = *sp.End
		}
		t.Started, t.Running, t.Calendar = true, sp.End == nil, max(0, end.Sub(sp.Start))
		out[id] = t
	}
	return out, total, nil
}
