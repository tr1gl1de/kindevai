package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var _ app.SessionPurges = (*Repository)(nil)

// FinishedTasksWithSessions implements app.SessionPurges (KIN-239).
func (r *Repository) FinishedTasksWithSessions(ctx context.Context, states []domain.TaskState, before time.Time, limit int) ([]string, error) {
	if len(states) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(states)+2)
	for _, st := range states {
		args = append(args, string(st))
	}
	args = append(args, ts(before), limit)
	return r.ids(ctx, "listing finished tasks with sessions", `SELECT t.id FROM tasks t
		WHERE t.state IN (?`+strings.Repeat(", ?", len(states)-1)+`) AND t.updated_at < ?
			AND NOT EXISTS (SELECT 1 FROM task_session_purges p WHERE p.task_id = t.id AND p.task_version = t.version)
			AND (EXISTS (SELECT 1 FROM planning_runs r WHERE r.task_id = t.id AND r.fence > 0)
				OR EXISTS (SELECT 1 FROM executions e JOIN workflow_steps s ON s.execution_id = e.id
					JOIN step_attempts a ON a.step_id = s.id WHERE e.task_id = t.id))
		ORDER BY t.updated_at LIMIT ?`, args...)
}

// ForgetSessions implements app.SessionPurges (KIN-239).
func (r *Repository) ForgetSessions(ctx context.Context, t domain.Task, at time.Time) ([]string, error) {
	runners, err := r.ids(ctx, "listing the runners of task "+t.ID, `SELECT runner_id FROM planning_runs WHERE task_id = ?1 AND runner_id <> ''
		UNION SELECT session_runner FROM planning_runs WHERE task_id = ?1 AND session_runner <> ''
		UNION SELECT a.runner_id FROM executions e JOIN workflow_steps s ON s.execution_id = e.id
			JOIN step_attempts a ON a.step_id = s.id WHERE e.task_id = ?1 ORDER BY 1`, t.ID)
	if err != nil {
		return nil, err
	}
	c := db.Conn(ctx, r.db)
	if _, err := c.ExecContext(ctx, `UPDATE planning_runs SET session = '', session_runner = '', session_agent = '',
		version = version + 1 WHERE task_id = ? AND session <> ''`, t.ID); err != nil {
		return nil, fmt.Errorf("forgetting the sessions of task %s: %w", t.ID, err)
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO task_session_purges(task_id, task_version, purged_at) VALUES (?, ?, ?)
		ON CONFLICT(task_id) DO UPDATE SET task_version = excluded.task_version, purged_at = excluded.purged_at`,
		t.ID, t.Version, ts(at)); err != nil {
		return nil, fmt.Errorf("recording the session purge of task %s: %w", t.ID, err)
	}
	return runners, nil
}
