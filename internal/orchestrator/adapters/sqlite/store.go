// Package sqlite stores the orchestrator's chats and action decisions.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

const tsFormat = time.RFC3339Nano

// Store is the orchestrator repository.
type Store struct {
	db *sql.DB
	// Logger receives warnings (a bad retention setting); nil: the default logger.
	Logger *slog.Logger
}

// New returns a store on d.
func New(d *sql.DB) *Store { return &Store{db: d} }

// NewLogging returns a store that reports a bad retention setting to l.
func NewLogging(d *sql.DB, l *slog.Logger) *Store { return &Store{db: d, Logger: l} }

// SessionOf returns the chat's session, creating it with newID on first use. chat is a project's id or
// domain.MainChat of a person.
func (s *Store) SessionOf(ctx context.Context, chat, newID string, at time.Time) (domain.Session, error) {
	c := db.Conn(ctx, s.db)
	column, owner, id := "project_id", "", chat
	if user, ok := domain.MainOwner(chat); ok {
		column, owner, id = "user_id", user, user
	}
	// column is one of the two names above, never input.
	if _, err := c.ExecContext(ctx,
		`INSERT INTO orchestrator_sessions(id, `+column+`, created_at) VALUES (?, ?, ?) ON CONFLICT(`+column+`) DO NOTHING`, //nolint:gosec // see above
		newID, id, at.UTC().Format(tsFormat)); err != nil {
		return domain.Session{}, fmt.Errorf("creating orchestrator session: %w", err)
	}
	out := domain.Session{OwnerID: owner}
	if owner == "" {
		out.ProjectID = chat
	}
	var created string
	err := c.QueryRowContext(ctx, `SELECT id, created_at FROM orchestrator_sessions WHERE `+column+` = ?`, id). //nolint:gosec // see above
															Scan(&out.ID, &created)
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
	var requestKey any
	if m.RequestKey != "" {
		requestKey = m.RequestKey
	}
	code, params, err := m.Notice.Encode()
	if err != nil {
		return domain.Message{}, err
	}
	projects := ""
	if len(m.Projects) > 0 {
		b, err := json.Marshal(m.Projects)
		if err != nil {
			return domain.Message{}, fmt.Errorf("encoding the message's projects: %w", err)
		}
		projects = string(b)
	}
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`INSERT INTO orchestrator_messages(id, session_id, project_id, owner_id, role, author_id, text, idem_key, created_at, answers_up_to, code, params, request_key, projects, origin, command)
		 VALUES (?,?,NULLIF(?, ''),NULLIF(?, ''),?,?,?,?,?,?,?,?,?,?,?,?)
		 ON CONFLICT DO NOTHING`,
		m.ID, m.SessionID, m.ProjectID, m.OwnerID, string(m.Role), m.AuthorID, m.Text, key, m.CreatedAt.UTC().Format(tsFormat), m.AnswersUpTo, code, params, requestKey, projects, string(m.Origin), m.Command)
	if err != nil {
		return domain.Message{}, fmt.Errorf("adding orchestrator message: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return domain.Message{}, domain.ErrDuplicate // the key was posted already
	}
	m.Seq, _ = res.LastInsertId()
	return m, nil
}

// MessageByRequestKey finds the author's message of the chat that came with key.
func (s *Store) MessageByRequestKey(ctx context.Context, chat, authorID, key string) (domain.Message, error) {
	m := domain.Message{AuthorID: authorID, RequestKey: key, Role: domain.RoleUser}
	if owner, ok := domain.MainOwner(chat); ok {
		m.OwnerID = owner
	} else {
		m.ProjectID = chat
	}
	var created string
	err := db.Conn(ctx, s.db).QueryRowContext(ctx,
		`SELECT seq, id, session_id, text, created_at, origin, command FROM orchestrator_messages WHERE chat = ? AND author_id = ? AND request_key = ?`,
		chat, authorID, key).Scan(&m.Seq, &m.ID, &m.SessionID, &m.Text, &created, &m.Origin, &m.Command)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Message{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Message{}, fmt.Errorf("reading orchestrator message by request key: %w", err)
	}
	m.CreatedAt, _ = time.Parse(tsFormat, created)
	return m, nil
}

// ForgetRequestKey lets go of a message's request key.
func (s *Store) ForgetRequestKey(ctx context.Context, messageID string) error {
	if _, err := db.Conn(ctx, s.db).ExecContext(ctx, `UPDATE orchestrator_messages SET request_key = NULL WHERE id = ?`, messageID); err != nil {
		return fmt.Errorf("forgetting orchestrator request key: %w", err)
	}
	return nil
}

// Messages returns the chat's messages newest first.
func (s *Store) Messages(ctx context.Context, chat string, before int64, limit int) ([]domain.Message, error) {
	return s.messages(ctx, `chat = ? AND (? = 0 OR seq < ?) ORDER BY seq DESC LIMIT ?`, chat, before, before, limit)
}

// MessagesAfter returns the chat's messages past a position, oldest first.
func (s *Store) MessagesAfter(ctx context.Context, chat string, after int64, limit int) ([]domain.Message, error) {
	return s.messages(ctx, `chat = ? AND seq > ? ORDER BY seq LIMIT ?`, chat, after, limit)
}

// messages reads the messages a condition selects; the condition is one of the texts above, never input.
func (s *Store) messages(ctx context.Context, where string, args ...any) ([]domain.Message, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx,
		`SELECT seq, id, session_id, COALESCE(project_id, ''), COALESCE(owner_id, ''), role, author_id, text, created_at, answers_up_to, code, params,
		        COALESCE(request_key, ''), projects, origin, command FROM orchestrator_messages WHERE `+where, args...) //nolint:gosec // see above
	if err != nil {
		return nil, fmt.Errorf("listing orchestrator messages: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []domain.Message
	for rows.Next() {
		var m domain.Message
		var role, created, code, params, projects string
		if err := rows.Scan(&m.Seq, &m.ID, &m.SessionID, &m.ProjectID, &m.OwnerID, &role, &m.AuthorID, &m.Text, &created, &m.AnswersUpTo,
			&code, &params, &m.RequestKey, &projects, &m.Origin, &m.Command); err != nil {
			return nil, fmt.Errorf("reading orchestrator message: %w", err)
		}
		m.Role, m.Notice = domain.Role(role), domain.DecodeNotice(code, params)
		m.CreatedAt, _ = time.Parse(tsFormat, created)
		if projects != "" {
			if err := json.Unmarshal([]byte(projects), &m.Projects); err != nil {
				return nil, fmt.Errorf("reading the projects of message %s: %w", m.ID, err)
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddAction stores a decision and returns it with its seq.
func (s *Store) AddAction(ctx context.Context, a domain.ActionRecord) (domain.ActionRecord, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`INSERT INTO orchestrator_actions(id, session_id, project_id, owner_id, message_id, type, status, reason, payload_hash, payload, actor_id, created_at, result)
		 VALUES (?,?,NULLIF(?, ''),NULLIF(?, ''),?,?,?,?,?,?,?,?,?)`,
		a.ID, a.SessionID, a.ProjectID, a.OwnerID, a.MessageID, a.Type, string(a.Status), a.Reason, a.PayloadHash, a.Payload, a.ActorID,
		a.CreatedAt.UTC().Format(tsFormat), a.Result)
	if err != nil {
		return domain.ActionRecord{}, fmt.Errorf("adding orchestrator action: %w", err)
	}
	a.Seq, _ = res.LastInsertId()
	return a, nil
}

// SetActionOutcome records the outcome of an accepted action; one that has an outcome keeps it.
func (s *Store) SetActionOutcome(ctx context.Context, id string, st domain.Status, reason string, o domain.Outcome) error {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx, `UPDATE orchestrator_actions SET status = ?, reason = ?, result = ?, task_id = ? WHERE id = ? AND status = ?`,
		string(st), reason, o.Text, o.TaskID, id, string(domain.StatusAccepted))
	if err != nil {
		return fmt.Errorf("updating orchestrator action: %w", err)
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return nil
	}
	if _, err := s.Action(ctx, id); err != nil {
		return err
	}
	return domain.ErrConflict
}

// ConfirmAction accepts a held action and records who confirmed it and when, in one statement: of two taps, one wins.
func (s *Store) ConfirmAction(ctx context.Context, id, userID string, at time.Time) (bool, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx, `UPDATE orchestrator_actions SET status = ?, confirmed_by = ?, confirmed_at = ? WHERE id = ? AND status = ?`,
		string(domain.StatusAccepted), userID, at.UTC().Format(tsFormat), id, string(domain.StatusPending))
	if err != nil {
		return false, fmt.Errorf("confirming orchestrator action: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// ClaimAction moves an action between statuses only if it still has the first one: of two taps, one wins.
func (s *Store) ClaimAction(ctx context.Context, id string, from, to domain.Status) (bool, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx, `UPDATE orchestrator_actions SET status = ? WHERE id = ? AND status = ?`, string(to), id, string(from))
	if err != nil {
		return false, fmt.Errorf("claiming orchestrator action: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

const actionCols = `seq, id, session_id, COALESCE(project_id, ''), COALESCE(owner_id, ''), message_id, type, status, reason, payload_hash, payload, actor_id, created_at, result, task_id, confirmed_by, confirmed_at`

func scanAction(sc interface{ Scan(...any) error }) (domain.ActionRecord, error) {
	var a domain.ActionRecord
	var st, created, confirmed string
	if err := sc.Scan(&a.Seq, &a.ID, &a.SessionID, &a.ProjectID, &a.OwnerID, &a.MessageID, &a.Type, &st, &a.Reason, &a.PayloadHash, &a.Payload,
		&a.ActorID, &created, &a.Result, &a.TaskID, &a.ConfirmedBy, &confirmed); err != nil {
		return domain.ActionRecord{}, err
	}
	a.Status = domain.Status(st)
	a.ConfirmedAt, _ = time.Parse(tsFormat, confirmed)
	a.CreatedAt, _ = time.Parse(tsFormat, created)
	return a, nil
}

// Action returns one action record.
func (s *Store) Action(ctx context.Context, id string) (domain.ActionRecord, error) {
	a, err := scanAction(db.Conn(ctx, s.db).QueryRowContext(ctx, `SELECT `+actionCols+` FROM orchestrator_actions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ActionRecord{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.ActionRecord{}, fmt.Errorf("reading orchestrator action: %w", err)
	}
	return a, nil
}

// AnsweredUpTo is the newest position any reply of the chat answered.
func (s *Store) AnsweredUpTo(ctx context.Context, chat string) (int64, error) {
	var n int64
	err := db.Conn(ctx, s.db).QueryRowContext(ctx,
		`SELECT COALESCE(MAX(answers_up_to), 0) FROM orchestrator_messages WHERE chat = ? AND role = 'assistant'`, chat).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("reading the answered position: %w", err)
	}
	return n, nil
}

// ProjectsWithUnanswered lists the chats with user messages past their answered position. A command is answered by the
// platform when it is posted, so it never counts.
func (s *Store) ProjectsWithUnanswered(ctx context.Context) ([]string, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx,
		`SELECT DISTINCT u.chat FROM orchestrator_messages u WHERE u.role = 'user' AND u.command = '' AND u.seq >
		   COALESCE((SELECT MAX(a.answers_up_to) FROM orchestrator_messages a WHERE a.chat = u.chat AND a.role = 'assistant'), 0)`)
	if err != nil {
		return nil, fmt.Errorf("listing projects with unanswered messages: %w", err)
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

// Actions returns the chat's decisions newest first.
func (s *Store) Actions(ctx context.Context, chat string, before int64, limit int) ([]domain.ActionRecord, error) {
	return s.actions(ctx, `WHERE chat = ? AND (? = 0 OR seq < ?) ORDER BY seq DESC LIMIT ?`, chat, before, before, limit)
}

// AcceptedActions lists the accepted actions of every project after a position, oldest first.
func (s *Store) AcceptedActions(ctx context.Context, after int64, limit int) ([]domain.ActionRecord, error) {
	return s.actions(ctx, `WHERE status = 'accepted' AND seq > ? ORDER BY seq LIMIT ?`, after, limit)
}

func (s *Store) actions(ctx context.Context, where string, args ...any) ([]domain.ActionRecord, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx, `SELECT `+actionCols+` FROM orchestrator_actions `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("listing orchestrator actions: %w", err)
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
