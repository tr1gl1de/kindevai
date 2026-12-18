package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Owner's settings (the settings table) of the history retention (KIN-553).
const (
	SettingKeepMessages   = "orchestrator.keep_messages"
	SettingKeepActionDays = "orchestrator.keep_action_days"
)

func (s *Store) intSetting(ctx context.Context, key string) (int, error) {
	var raw []byte
	err := db.Conn(ctx, s.db).QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading setting %s: %w", key, err)
	}
	n, _ := strconv.Atoi(string(raw)) // garbage reads as unset
	return n, nil
}

// Policy reads the owner's retention setting.
func (s *Store) Policy(ctx context.Context) (app.RetentionPolicy, error) {
	m, err := s.intSetting(ctx, SettingKeepMessages)
	if err != nil {
		return app.RetentionPolicy{}, err
	}
	d, err := s.intSetting(ctx, SettingKeepActionDays)
	if err != nil {
		return app.RetentionPolicy{}, err
	}
	return app.RetentionPolicy{KeepMessages: m, KeepActionDays: d}, nil
}

// ProjectIDs lists the projects with a chat.
func (s *Store) ProjectIDs(ctx context.Context) ([]string, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx, `SELECT project_id FROM orchestrator_sessions`)
	if err != nil {
		return nil, fmt.Errorf("listing orchestrator projects: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PruneMessages deletes up to limit messages older than the newest keep of the project. An unanswered user message (past
// the answered position) and the newest reply (the answered position is read from it) stay.
func (s *Store) PruneMessages(ctx context.Context, projectID string, keep, limit int) (int64, error) {
	c := db.Conn(ctx, s.db)
	var edge int64 // the oldest kept seq
	err := c.QueryRowContext(ctx,
		`SELECT seq FROM orchestrator_messages WHERE project_id = ? ORDER BY seq DESC LIMIT 1 OFFSET ?`, projectID, keep-1).Scan(&edge)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil // fewer than keep messages
	}
	if err != nil {
		return 0, fmt.Errorf("finding the retention edge: %w", err)
	}
	res, err := c.ExecContext(ctx,
		`DELETE FROM orchestrator_messages WHERE seq IN (
		   SELECT m.seq FROM orchestrator_messages m
		   WHERE m.project_id = ?1 AND m.seq < ?2
		     AND NOT (m.role = 'user' AND m.seq > COALESCE((SELECT MAX(a.answers_up_to) FROM orchestrator_messages a WHERE a.project_id = ?1 AND a.role = 'assistant'), 0))
		     AND NOT (m.role = 'assistant' AND m.seq = (SELECT MAX(a.seq) FROM orchestrator_messages a WHERE a.project_id = ?1 AND a.role = 'assistant'))
		   ORDER BY m.seq LIMIT ?3)`, projectID, edge, limit)
	if err != nil {
		return 0, fmt.Errorf("pruning orchestrator messages: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// PruneActions deletes up to limit decided actions older than `before` that no chat message refers to any more.
func (s *Store) PruneActions(ctx context.Context, projectID string, before time.Time, limit int) (int64, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`DELETE FROM orchestrator_actions WHERE seq IN (
		   SELECT a.seq FROM orchestrator_actions a
		   WHERE a.project_id = ? AND a.status <> 'pending_confirmation' AND a.created_at < ?
		     AND (a.message_id = '' OR NOT EXISTS (SELECT 1 FROM orchestrator_messages m WHERE m.id = a.message_id))
		   ORDER BY a.seq LIMIT ?)`, projectID, before.UTC().Format(tsFormat), limit)
	if err != nil {
		return 0, fmt.Errorf("pruning orchestrator actions: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// MaxDismissedPayload is what stays of a dismissed held action's payload, in characters (the hash identifies all of it).
const MaxDismissedPayload = 2 << 10

// DismissHeld dismisses up to limit held actions created before `before` and cuts their payload.
func (s *Store) DismissHeld(ctx context.Context, before time.Time, limit int) (int64, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`UPDATE orchestrator_actions SET status = 'dismissed', reason = 'expired', payload = substr(payload, 1, ?)
		 WHERE seq IN (SELECT seq FROM orchestrator_actions WHERE status = 'pending_confirmation' AND created_at < ? ORDER BY seq LIMIT ?)`,
		MaxDismissedPayload, before.UTC().Format(tsFormat), limit)
	if err != nil {
		return 0, fmt.Errorf("dismissing stale held actions: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}
