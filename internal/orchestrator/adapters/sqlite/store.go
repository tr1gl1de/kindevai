// Package sqlite stores the orchestrator's chats and action decisions.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

const tsFormat = time.RFC3339Nano

// Store is the orchestrator repository.
type Store struct{ db *sql.DB }

// New returns a store on d.
func New(d *sql.DB) *Store { return &Store{db: d} }

// SessionOf returns the project's session, creating it with newID on first use.
func (s *Store) SessionOf(ctx context.Context, projectID, newID string, at time.Time) (domain.Session, error) {
	c := db.Conn(ctx, s.db)
	if _, err := c.ExecContext(ctx,
		`INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES (?, ?, ?) ON CONFLICT(project_id) DO NOTHING`,
		newID, projectID, at.UTC().Format(tsFormat)); err != nil {
		return domain.Session{}, fmt.Errorf("creating orchestrator session: %w", err)
	}
	var out domain.Session
	var created string
	err := c.QueryRowContext(ctx, `SELECT id, project_id, created_at FROM orchestrator_sessions WHERE project_id = ?`, projectID).
		Scan(&out.ID, &out.ProjectID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Session{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Session{}, fmt.Errorf("reading orchestrator session: %w", err)
	}
	out.CreatedAt, _ = time.Parse(tsFormat, created)
	return out, nil
}

// AddMessage stores m and returns it with its seq.
func (s *Store) AddMessage(ctx context.Context, m domain.Message) (domain.Message, error) {
	var key any
	if m.Key != "" {
		key = m.Key
	}
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`INSERT INTO orchestrator_messages(id, session_id, project_id, role, author_id, text, idem_key, created_at) VALUES (?,?,?,?,?,?,?,?)
		 ON CONFLICT DO NOTHING`,
		m.ID, m.SessionID, m.ProjectID, string(m.Role), m.AuthorID, m.Text, key, m.CreatedAt.UTC().Format(tsFormat))
	if err != nil {
		return domain.Message{}, fmt.Errorf("adding orchestrator message: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.Message{}, domain.ErrDuplicate // the key was posted already
	}
	m.Seq, _ = res.LastInsertId()
	return m, nil
}

// Messages returns the project's messages newest first.
func (s *Store) Messages(ctx context.Context, projectID string, before int64, limit int) ([]domain.Message, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx,
		`SELECT seq, id, session_id, project_id, role, author_id, text, created_at FROM orchestrator_messages
		 WHERE project_id = ? AND (? = 0 OR seq < ?) ORDER BY seq DESC LIMIT ?`, projectID, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing orchestrator messages: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []domain.Message
	for rows.Next() {
		var m domain.Message
		var role, created string
		if err := rows.Scan(&m.Seq, &m.ID, &m.SessionID, &m.ProjectID, &role, &m.AuthorID, &m.Text, &created); err != nil {
			return nil, fmt.Errorf("reading orchestrator message: %w", err)
		}
		m.Role = domain.Role(role)
		m.CreatedAt, _ = time.Parse(tsFormat, created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddAction stores a decision and returns it with its seq.
func (s *Store) AddAction(ctx context.Context, a domain.ActionRecord) (domain.ActionRecord, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`INSERT INTO orchestrator_actions(id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		a.ID, a.SessionID, a.ProjectID, a.MessageID, a.Type, string(a.Status), a.Reason, a.PayloadHash, a.Payload, a.ActorID,
		a.CreatedAt.UTC().Format(tsFormat))
	if err != nil {
		return domain.ActionRecord{}, fmt.Errorf("adding orchestrator action: %w", err)
	}
	a.Seq, _ = res.LastInsertId()
	return a, nil
}

// SetActionStatus records the outcome of running an accepted action.
func (s *Store) SetActionStatus(ctx context.Context, id string, st domain.Status, reason string) error {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx, `UPDATE orchestrator_actions SET status = ?, reason = ? WHERE id = ?`, string(st), reason, id)
	if err != nil {
		return fmt.Errorf("updating orchestrator action: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// Actions returns the project's decisions newest first.
func (s *Store) Actions(ctx context.Context, projectID string, before int64, limit int) ([]domain.ActionRecord, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx,
		`SELECT seq, id, session_id, project_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at
		 FROM orchestrator_actions WHERE project_id = ? AND (? = 0 OR seq < ?) ORDER BY seq DESC LIMIT ?`, projectID, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing orchestrator actions: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []domain.ActionRecord
	for rows.Next() {
		var a domain.ActionRecord
		var st, created string
		if err := rows.Scan(&a.Seq, &a.ID, &a.SessionID, &a.ProjectID, &a.MessageID, &a.Type, &st, &a.Reason, &a.PayloadHash,
			&a.Payload, &a.ActorID, &created); err != nil {
			return nil, fmt.Errorf("reading orchestrator action: %w", err)
		}
		a.Status = domain.Status(st)
		a.CreatedAt, _ = time.Parse(tsFormat, created)
		out = append(out, a)
	}
	return out, rows.Err()
}
