package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Owner's settings (the settings table) of the history retention (KIN-553).
const (
	SettingKeepMessages   = "orchestrator.keep_messages"
	SettingKeepActionDays = "orchestrator.keep_action_days"
)

func (s *Store) warn(ctx context.Context, msg string, args ...any) {
	l := s.Logger
	if l == nil {
		l = slog.Default()
	}
	l.WarnContext(ctx, msg, args...)
}

func (s *Store) intSetting(ctx context.Context, key string, lo, hi int) (int, error) {
	var raw []byte
	err := db.Conn(ctx, s.db).QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading setting %s: %w", key, err)
	}
	n, perr := strconv.Atoi(string(raw))
	if perr != nil || n < lo || n > hi {
		s.warn(ctx, "orchestrator retention setting ignored (unparseable or out of range), the default applies", "key", key, "value", string(raw), "min", lo, "max", hi)
		return 0, nil
	}
	return n, nil
}

// Policy reads the owner's retention setting.
func (s *Store) Policy(ctx context.Context) (app.RetentionPolicy, error) {
	m, err := s.intSetting(ctx, SettingKeepMessages, app.MinKeepMessages, app.MaxKeepMessages)
	if err != nil {
		return app.RetentionPolicy{}, err
	}
	d, err := s.intSetting(ctx, SettingKeepActionDays, app.MinKeepActionDays, app.MaxKeepActionDays)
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

// StaleHeld lists up to limit held actions created before `before`, oldest first.
func (s *Store) StaleHeld(ctx context.Context, before time.Time, limit int) ([]domain.ActionRecord, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx,
		`SELECT `+actionCols+` FROM orchestrator_actions WHERE status = 'pending_confirmation' AND created_at < ? ORDER BY created_at LIMIT ?`,
		before.UTC().Format(tsFormat), limit)
	if err != nil {
		return nil, fmt.Errorf("listing stale held actions: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []domain.ActionRecord
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, fmt.Errorf("reading orchestrator action: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ExpireHeld dismisses a held action as expired only if it still waits: against a person's confirm or dismiss, one wins.
func (s *Store) ExpireHeld(ctx context.Context, id string) (bool, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`UPDATE orchestrator_actions SET status = 'dismissed', reason = 'expired' WHERE id = ? AND status = 'pending_confirmation'`, id)
	if err != nil {
		return false, fmt.Errorf("expiring a held action: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
