package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// Decision messages (KIN-498): Repository implements app.DecisionMessages on table telegram_decision_messages.

const decisionMessageColumns = `message_key, decision_id, user_id, chat_id, lang, payload_json, message_id, created_at, closed_at`

func scanDecisionMessage(row rowScanner) (app.DecisionMessage, error) {
	var m app.DecisionMessage
	var lang, payload, created string
	var closed sql.NullString
	if err := row.Scan(&m.Key, &m.DecisionID, &m.UserID, &m.Chat, &lang, &payload, &m.MessageID, &created, &closed); err != nil {
		return m, err
	}
	m.Lang = domain.Language(lang)
	if err := json.Unmarshal([]byte(payload), &m.Payload); err != nil {
		return m, fmt.Errorf("decoding decision message %s: %w", m.Key, err)
	}
	var err error
	if m.CreatedAt, err = parseTS(created); err != nil {
		return m, err
	}
	m.ClosedAt, err = parseNullTS(closed)
	return m, err
}

// TrackDecisionMessage remembers a queued decision message; an existing key is a no-op.
func (r *Repository) TrackDecisionMessage(ctx context.Context, m app.DecisionMessage) error {
	b, err := json.Marshal(m.Payload)
	if err != nil {
		return err
	}
	if _, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO telegram_decision_messages (message_key, decision_id, user_id,
		chat_id, lang, payload_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (message_key) DO NOTHING`,
		m.Key, m.DecisionID, m.UserID, m.Chat, string(m.Lang), string(b), ts(m.CreatedAt)); err != nil {
		return fmt.Errorf("storing decision message: %w", err)
	}
	return nil
}

// OpenDecisionMessages returns the request's messages not yet edited for its closing, in key order.
func (r *Repository) OpenDecisionMessages(ctx context.Context, decisionID string) ([]app.DecisionMessage, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT `+decisionMessageColumns+` FROM telegram_decision_messages
		WHERE decision_id = ? AND closed_at IS NULL ORDER BY message_key`, decisionID)
	if err != nil {
		return nil, fmt.Errorf("listing decision messages: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []app.DecisionMessage
	for rows.Next() {
		m, err := scanDecisionMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CloseDecisionMessages marks the request's open messages edited at `at`.
func (r *Repository) CloseDecisionMessages(ctx context.Context, decisionID string, at time.Time) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE telegram_decision_messages SET closed_at = ?
		WHERE decision_id = ? AND closed_at IS NULL`, ts(at), decisionID); err != nil {
		return fmt.Errorf("closing decision messages: %w", err)
	}
	return nil
}

// DecisionMessage returns the message with the outbox key; domain.ErrNotFound.
func (r *Repository) DecisionMessage(ctx context.Context, key string) (app.DecisionMessage, error) {
	m, err := scanDecisionMessage(r.conn(ctx).QueryRowContext(ctx, `SELECT `+decisionMessageColumns+`
		FROM telegram_decision_messages WHERE message_key = ?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	return m, err
}

// DecisionMessageSent stores the Telegram message id of a delivered message (an unknown key is a no-op).
func (r *Repository) DecisionMessageSent(ctx context.Context, key string, messageID int64) error {
	if _, err := r.conn(ctx).ExecContext(ctx, `UPDATE telegram_decision_messages SET message_id = ? WHERE message_key = ?`,
		messageID, key); err != nil {
		return fmt.Errorf("storing the decision message id: %w", err)
	}
	return nil
}

// AnyOpenDecisionMessage reports whether a message created since `since` still waits for its request to close.
func (r *Repository) AnyOpenDecisionMessage(ctx context.Context, since time.Time) (bool, error) {
	var one int
	err := r.conn(ctx).QueryRowContext(ctx, `SELECT 1 FROM telegram_decision_messages WHERE closed_at IS NULL
		AND created_at >= ? LIMIT 1`, ts(since)).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking decision messages: %w", err)
	}
	return true, nil
}

// DeleteDecisionMessages deletes up to limit messages created before `before`.
func (r *Repository) DeleteDecisionMessages(ctx context.Context, before time.Time, limit int) (int64, error) {
	res, err := r.conn(ctx).ExecContext(ctx, `DELETE FROM telegram_decision_messages WHERE message_key IN (SELECT message_key
		FROM telegram_decision_messages WHERE created_at < ? ORDER BY created_at LIMIT ?)`, ts(before), limit)
	if err != nil {
		return 0, fmt.Errorf("deleting decision messages: %w", err)
	}
	return res.RowsAffected()
}
