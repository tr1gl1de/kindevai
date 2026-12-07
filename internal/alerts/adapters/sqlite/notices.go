package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// Task notices (KIN-144): Repository implements app.TaskNotices on table task_notices.

// AddTaskNotice inserts a pending notice; an existing key is a no-op.
func (r *Repository) AddTaskNotice(ctx context.Context, n domain.TaskNotice) error {
	ev, err := json.Marshal(n.Event)
	if err != nil {
		return err
	}
	_, err = r.conn(ctx).ExecContext(ctx, `INSERT INTO task_notices (key, user_id, task_id, project_id, title, event_json,
		state, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, 'pending', ?, ?) ON CONFLICT (key) DO NOTHING`,
		n.Key, n.UserID, n.TaskID, n.ProjectID, n.Title, string(ev), ts(n.CreatedAt), ts(n.CreatedAt))
	if err != nil {
		return fmt.Errorf("inserting task notice: %w", err)
	}
	return nil
}

// PendingTaskNotices returns up to limit pending notices in id order. An unreadable row is dropped, so it never
// blocks the flush.
func (r *Repository) PendingTaskNotices(ctx context.Context, limit int) ([]domain.TaskNotice, error) {
	return r.taskNotices(ctx, "pending", limit)
}

// FoldedTaskNotices returns the folded notices per user, in id order.
func (r *Repository) FoldedTaskNotices(ctx context.Context) (map[string][]domain.TaskNotice, error) {
	ns, err := r.taskNotices(ctx, "folded", -1)
	if err != nil {
		return nil, err
	}
	out := map[string][]domain.TaskNotice{}
	for _, n := range ns {
		out[n.UserID] = append(out[n.UserID], n)
	}
	return out, nil
}

func (r *Repository) taskNotices(ctx context.Context, state string, limit int) ([]domain.TaskNotice, error) {
	out, bad, err := r.readTaskNotices(ctx, state, limit)
	if err != nil {
		return nil, err
	}
	if err := r.MarkTaskNotices(ctx, bad, app.NoticeDropped, "", time.Now()); err != nil {
		return nil, err
	}
	return out, nil
}

// readTaskNotices reads the notices in state; bad lists the unreadable rows.
func (r *Repository) readTaskNotices(ctx context.Context, state string, limit int) (out []domain.TaskNotice, bad []int64, err error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT id, key, user_id, task_id, project_id, title, event_json, created_at
		FROM task_notices WHERE state = ? ORDER BY id LIMIT ?`, state, limit)
	if err != nil {
		return nil, nil, fmt.Errorf("listing task notices: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var n domain.TaskNotice
		var ev, at string
		if err := rows.Scan(&n.ID, &n.Key, &n.UserID, &n.TaskID, &n.ProjectID, &n.Title, &ev, &at); err != nil {
			return nil, nil, fmt.Errorf("reading task notice: %w", err)
		}
		perr := json.Unmarshal([]byte(ev), &n.Event)
		if perr == nil {
			n.CreatedAt, perr = parseTS(at)
		}
		if perr != nil {
			bad = append(bad, n.ID)
			continue
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("reading task notices: %w", err)
	}
	return out, bad, nil
}

// TaskMessagesSince counts the distinct messages sent to the user since `since`.
func (r *Repository) TaskMessagesSince(ctx context.Context, userID string, since time.Time) (int, error) {
	var n int
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT count(DISTINCT message_key) FROM task_notices
		WHERE state = 'sent' AND user_id = ? AND updated_at >= ?`, userID, ts(since)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting task messages: %w", err)
	}
	return n, nil
}

// MarkTaskNotices moves the notices to state, with the message key of a sent one.
func (r *Repository) MarkTaskNotices(ctx context.Context, ids []int64, state app.NoticeState, messageKey string, at time.Time) error {
	for len(ids) > 0 {
		chunk := ids[:min(len(ids), 500)]
		ids = ids[len(chunk):]
		args := []any{string(state), nullStr(messageKey), ts(at)}
		for _, id := range chunk {
			args = append(args, id)
		}
		q := `UPDATE task_notices SET state = ?, message_key = ?, updated_at = ? WHERE id IN (?` +
			strings.Repeat(", ?", len(chunk)-1) + `)`
		if _, err := r.conn(ctx).ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("updating task notices: %w", err)
		}
	}
	return nil
}

// DeleteTaskNotices deletes up to limit sent or dropped notices last changed before `before`.
func (r *Repository) DeleteTaskNotices(ctx context.Context, before time.Time, limit int) (int64, error) {
	res, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM task_notices WHERE id IN (SELECT id FROM task_notices
		WHERE state IN ('sent', 'dropped') AND updated_at < ? ORDER BY updated_at LIMIT ?)`, ts(before), limit)
	if err != nil {
		return 0, fmt.Errorf("deleting task notices: %w", err)
	}
	return res.RowsAffected()
}
