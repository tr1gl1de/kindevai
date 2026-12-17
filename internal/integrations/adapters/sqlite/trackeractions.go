package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// This file implements app.TrackerActionStore (KIN-477).

const trackerColumns = `key, task_id, step_id, fence, runner_id, project_id, repository, own_issue, kind, position, issue_id, stage,
	commit_sha, text, status, reason, created_at, updated_at`

// SaveTrackerAction stores an action and reports whether it is new to be checked: a key that is pending or applied is
// kept as it is (false); a rejected one is replaced, so an action asked for again is checked again.
func (r *Repository) SaveTrackerAction(ctx context.Context, rec domain.TrackerActionRecord) (bool, error) {
	a := rec.Action
	res, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_actions(`+trackerColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET step_id = excluded.step_id, fence = excluded.fence, runner_id = excluded.runner_id,
			position = excluded.position, status = excluded.status, reason = excluded.reason, updated_at = excluded.updated_at
		WHERE tracker_actions.status = 'rejected'`,
		rec.Key, rec.TaskID, rec.StepID, rec.Fence, rec.RunnerID, rec.ProjectID, rec.Repository, rec.OwnIssue, string(a.Kind), a.Index, a.Issue,
		a.Stage, a.Commit, a.Text, string(rec.Status), rec.Reason, ts(rec.CreatedAt), ts(rec.UpdatedAt))
	if err != nil {
		return false, fmt.Errorf("saving tracker action: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("saving tracker action: %w", err)
	}
	return n > 0, nil
}

// TrackerAction reads one action; domain.ErrNotFound for an unknown key.
func (r *Repository) TrackerAction(ctx context.Context, key string) (domain.TrackerActionRecord, error) {
	rec, err := scanTracker(r.conn(ctx).QueryRowContext(ctx, `SELECT `+trackerColumns+` FROM tracker_actions WHERE key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return rec, domain.ErrNotFound
	}
	return rec, err
}

// MarkTrackerAction records an action's outcome; domain.ErrNotFound for an unknown key.
func (r *Repository) MarkTrackerAction(ctx context.Context, key string, s domain.TrackerActionStatus, reason string, at time.Time) error {
	res, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_actions SET status = ?, reason = ?, updated_at = ? WHERE key = ?`,
		string(s), reason, ts(at), key)
	return affected(res, err, "saving tracker action")
}

// CountTaskTrackerActions counts the task's stored actions, rejected ones included (the per-task bound).
func (r *Repository) CountTaskTrackerActions(ctx context.Context, taskID string) (int, error) {
	var n int
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT count(*) FROM tracker_actions WHERE task_id = ?`,
		taskID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting tracker actions: %w", err)
	}
	return n, nil
}

// WaitingTrackerActions lists pending actions awaiting a merge that were last looked at before the time, oldest first.
func (r *Repository) WaitingTrackerActions(ctx context.Context, before time.Time, limit int) ([]domain.TrackerActionRecord, error) {
	return r.trackerList(ctx, `SELECT `+trackerColumns+` FROM tracker_actions WHERE status = 'pending' AND reason = ?
		AND updated_at < ? ORDER BY updated_at, key LIMIT ?`, domain.AwaitingMerge, ts(before), limit)
}

// TaskTrackerActions lists the task's actions, oldest first.
func (r *Repository) TaskTrackerActions(ctx context.Context, taskID string) ([]domain.TrackerActionRecord, error) {
	return r.trackerList(ctx, `SELECT `+trackerColumns+` FROM tracker_actions WHERE task_id = ?
		ORDER BY created_at, position, key LIMIT 500`, taskID)
}

func (r *Repository) trackerList(ctx context.Context, q string, args ...any) ([]domain.TrackerActionRecord, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("listing tracker actions: %w", err)
	}
	defer rows.Close()
	var out []domain.TrackerActionRecord
	for rows.Next() {
		rec, err := scanTracker(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func scanTracker(s interface{ Scan(...any) error }) (domain.TrackerActionRecord, error) {
	var rec domain.TrackerActionRecord
	var kind, status, created, updated string
	a := &rec.Action
	err := s.Scan(&rec.Key, &rec.TaskID, &rec.StepID, &rec.Fence, &rec.RunnerID, &rec.ProjectID, &rec.Repository, &rec.OwnIssue, &kind, &a.Index,
		&a.Issue, &a.Stage, &a.Commit, &a.Text, &status, &rec.Reason, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, err
	}
	if err != nil {
		return rec, fmt.Errorf("reading tracker action: %w", err)
	}
	a.Kind, rec.Status = domain.TrackerActionKind(kind), domain.TrackerActionStatus(status)
	if rec.CreatedAt, err = parseTS(created); err != nil {
		return rec, fmt.Errorf("reading tracker action: %w", err)
	}
	if rec.UpdatedAt, err = parseTS(updated); err != nil {
		return rec, fmt.Errorf("reading tracker action: %w", err)
	}
	return rec, nil
}
