package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// The Overview dashboard's reads of the workflow tables (KIN-158). All of them are bounded by the given projects
// (tasks_project / tasks_project_state indexes) and read only.

// MergedPR is a task's pull request merged into the integration branch; its artifact no longer changes after the
// merge, so the artifact's updated_at is the merge time.
type MergedPR struct {
	TaskID, TaskTitle, ProjectID string
	Repository, URL              string
	Number                       int
	TaskCreatedAt, MergedAt      time.Time
}

// SettledWork is a task's settled agent time with its last activity.
type SettledWork struct {
	At       time.Time
	Duration time.Duration
}

// FailedTask is a task that ended FAILED.
type FailedTask struct {
	TaskID, TaskTitle, ProjectID string
	At                           time.Time
}

// DeliverySince is what happened in the projects since the given time: completions, merges and settled agent time.
type DeliverySince struct {
	Completed []time.Time
	Merges    []MergedPR
	Work      []SettledWork
}

func inProjects(col string, ids []string) (string, []any) {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")", args
}

// each runs q and calls fn for every row; rows are closed and their error checked here.
func (r *Repository) each(ctx context.Context, q string, args []any, fn func(scanner) error) error {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Delivery reads the projects' delivery since the given time.
func (r *Repository) Delivery(ctx context.Context, projectIDs []string, since time.Time) (DeliverySince, error) {
	out := DeliverySince{Completed: []time.Time{}, Merges: []MergedPR{}, Work: []SettledWork{}}
	if len(projectIDs) == 0 {
		return out, nil
	}
	where, args := inProjects("t.project_id", projectIDs)
	args = append(args, ts(since))
	err := r.each(ctx, `SELECT t.updated_at FROM tasks t WHERE `+where+` AND t.state = 'COMPLETED' AND t.updated_at >= ?`, args,
		func(row scanner) error {
			var at string
			if err := row.Scan(&at); err != nil {
				return err
			}
			t, err := parseTS(at)
			out.Completed = append(out.Completed, t)
			return err
		})
	if err != nil {
		return out, fmt.Errorf("reading completed tasks: %w", err)
	}
	err = r.each(ctx, `SELECT t.id, t.title, t.project_id, a.repository, a.pr_url, a.pr_number, t.created_at, a.updated_at
		FROM tasks t JOIN change_set_artifacts a ON a.task_id = t.id
		WHERE `+where+` AND a.merge_state = 'merged' AND a.updated_at >= ?`, args,
		func(row scanner) error {
			var m MergedPR
			var created, merged string
			if err := row.Scan(&m.TaskID, &m.TaskTitle, &m.ProjectID, &m.Repository, &m.URL, &m.Number, &created, &merged); err != nil {
				return err
			}
			var err error
			if m.TaskCreatedAt, err = parseTS(created); err != nil {
				return err
			}
			m.MergedAt, err = parseTS(merged)
			out.Merges = append(out.Merges, m)
			return err
		})
	if err != nil {
		return out, fmt.Errorf("reading merged pull requests: %w", err)
	}
	err = r.each(ctx, `SELECT t.updated_at, w.settled_ns FROM tasks t JOIN task_agent_time w ON w.task_id = t.id
		WHERE `+where+` AND t.updated_at >= ? AND w.settled_ns > 0`, args,
		func(row scanner) error {
			var at string
			var ns int64
			if err := row.Scan(&at, &ns); err != nil {
				return err
			}
			t, err := parseTS(at)
			out.Work = append(out.Work, SettledWork{At: t, Duration: time.Duration(ns)})
			return err
		})
	if err != nil {
		return out, fmt.Errorf("reading agent time: %w", err)
	}
	return out, nil
}

// TasksByState counts the projects' tasks per state.
func (r *Repository) TasksByState(ctx context.Context, projectIDs []string) (map[string]int, error) {
	out := map[string]int{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	where, args := inProjects("project_id", projectIDs)
	err := r.each(ctx, `SELECT state, COUNT(*) FROM tasks WHERE `+where+` GROUP BY state`, args, func(row scanner) error {
		var st string
		var n int
		err := row.Scan(&st, &n)
		out[st] = n
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("counting tasks: %w", err)
	}
	return out, nil
}

// FailedSince lists the projects' tasks that failed since the given time, newest first, at most limit.
func (r *Repository) FailedSince(ctx context.Context, projectIDs []string, since time.Time, limit int) ([]FailedTask, error) {
	ts, err := r.EndedSince(ctx, projectIDs, "FAILED", since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]FailedTask, len(ts))
	for i, t := range ts {
		out[i] = FailedTask(t)
	}
	return out, nil
}

// EndedTask is a task in a final state with its last change.
type EndedTask struct {
	TaskID, TaskTitle, ProjectID string
	At                           time.Time
}

// EndedSince lists the projects' tasks in the state whose last change is not older than since, newest first, at most
// limit: a range of tasks_project_state_updated per project (KIN-584).
func (r *Repository) EndedSince(ctx context.Context, projectIDs []string, state string, since time.Time, limit int) ([]EndedTask, error) {
	out := []EndedTask{}
	if len(projectIDs) == 0 {
		return out, nil
	}
	where, args := inProjects("project_id", projectIDs)
	err := r.each(ctx, `SELECT id, title, project_id, updated_at FROM tasks WHERE `+where+
		` AND state = ? AND updated_at >= ? ORDER BY updated_at DESC, id LIMIT ?`, append(args, state, ts(since), limit),
		func(row scanner) error {
			var t EndedTask
			var at string
			if err := row.Scan(&t.TaskID, &t.TaskTitle, &t.ProjectID, &at); err != nil {
				return err
			}
			var err error
			t.At, err = parseTS(at)
			out = append(out, t)
			return err
		})
	if err != nil {
		return nil, fmt.Errorf("listing %s tasks: %w", strings.ToLower(state), err)
	}
	return out, nil
}

// AnyPullRequest reports whether any task got as far as a pull request (the setup guide is finished then, KIN-282).
func (r *Repository) AnyPullRequest(ctx context.Context) (bool, error) {
	var ok bool
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM change_set_artifacts WHERE state = 'open' AND pr_number > 0)").Scan(&ok); err != nil {
		return false, fmt.Errorf("looking for a pull request: %w", err)
	}
	return ok, nil
}
