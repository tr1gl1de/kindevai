package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-417: the task chat's questions, answers and turns.

var _ app.TaskChatRepository = (*Repository)(nil)

const chatMessageCols = `id, task_id, role, author, text, request_key, turn_id, reply_to, agent, model, usage_json, work_ms, created_at,
	fresh_session`

const chatTurnCols = `id, task_id, message_id, created_by, number, state, reason, runner_id, agent, fence, created_at, updated_at,
	started_at, ended_at, version`

// CreateChatMessage inserts a question or an answer; domain.ErrConflict for a request key the author used on the task
// or a second answer of a turn.
func (r *Repository) CreateChatMessage(ctx context.Context, m domain.ChatMessage) error {
	usage, err := json.Marshal(m.Usage)
	if err != nil {
		return fmt.Errorf("encoding the chat answer usage: %w", err)
	}
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO task_chat_messages(`+chatMessageCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, m.ID, m.TaskID, m.Role, m.Author, m.Text, nullStr(m.RequestKey), m.TurnID,
		m.ReplyTo, m.Agent, m.Model, string(usage), m.Work.Milliseconds(), ts(m.CreatedAt), m.FreshSession)
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", m.TaskID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating chat message: %w", err)
	}
	return nil
}

func scanChatMessage(s scanner) (domain.ChatMessage, error) {
	var m domain.ChatMessage
	var key sql.NullString
	var usage, created string
	var work int64
	err := s.Scan(&m.ID, &m.TaskID, &m.Role, &m.Author, &m.Text, &key, &m.TurnID, &m.ReplyTo, &m.Agent, &m.Model, &usage, &work, &created,
		&m.FreshSession)
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	if err != nil {
		return m, fmt.Errorf("reading chat message: %w", err)
	}
	m.RequestKey, m.Work = key.String, time.Duration(work)*time.Millisecond
	if err := json.Unmarshal([]byte(usage), &m.Usage); err != nil {
		return m, fmt.Errorf("reading chat message %s usage: %w", m.ID, err)
	}
	if m.CreatedAt, err = parseTS(created); err != nil {
		return m, fmt.Errorf("reading chat message %s: %w", m.ID, err)
	}
	return m, nil
}

// ChatMessage loads a message; domain.ErrNotFound.
func (r *Repository) ChatMessage(ctx context.Context, id string) (domain.ChatMessage, error) {
	return scanChatMessage(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+chatMessageCols+` FROM task_chat_messages WHERE id = ?`, id))
}

// ChatMessages returns the task's newest limit messages, oldest first.
func (r *Repository) ChatMessages(ctx context.Context, taskID, before string, limit int) ([]domain.ChatMessage, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+chatMessageCols+` FROM (SELECT rowid AS rid, * FROM task_chat_messages
		WHERE task_id = ? AND
		(? = '' OR (created_at, rowid) < (SELECT created_at, rowid FROM task_chat_messages WHERE id = ?)) ORDER BY created_at DESC, rowid DESC LIMIT ?) ORDER BY created_at, rid`, taskID, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing chat messages: %w", err)
	}
	defer rows.Close()
	out := []domain.ChatMessage{}
	for rows.Next() {
		m, err := scanChatMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ChatQuestionByRequestKey finds the author's question on the task that came with key; domain.ErrNotFound.
func (r *Repository) ChatQuestionByRequestKey(ctx context.Context, taskID, author, key string) (domain.ChatMessage, error) {
	return scanChatMessage(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+chatMessageCols+` FROM task_chat_messages
		WHERE task_id = ? AND author = ? AND request_key = ?`, taskID, author, key))
}

// ForgetChatRequestKey lets go of a question's request key (past its window).
func (r *Repository) ForgetChatRequestKey(ctx context.Context, messageID string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE task_chat_messages SET request_key = NULL WHERE id = ?`, messageID); err != nil {
		return fmt.Errorf("forgetting a chat request key: %w", err)
	}
	return nil
}

// SetChatQuestionTurn makes turnID the question's current turn.
func (r *Repository) SetChatQuestionTurn(ctx context.Context, messageID, turnID string) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE task_chat_messages SET turn_id = ? WHERE id = ? AND role = 'user'`,
		turnID, messageID)
	return oneRow(res, err, "setting the question's turn")
}

// CreateChatTurn inserts a turn at version 1; domain.ErrConflict when the task has an active turn already.
func (r *Repository) CreateChatTurn(ctx context.Context, c *domain.ChatTurn) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO task_chat_turns(`+chatTurnCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`, c.ID, c.TaskID, c.MessageID, c.CreatedBy, c.Number, c.State, c.Reason,
		c.RunnerID, c.Agent, c.Fence, ts(c.CreatedAt), ts(c.UpdatedAt), nullTS(c.StartedAt), nullTS(c.EndedAt))
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("chat question %s: %w", c.MessageID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating chat turn: %w", err)
	}
	c.Version = 1
	return nil
}

func scanChatTurn(s scanner) (domain.ChatTurn, error) {
	var c domain.ChatTurn
	var created, updated string
	var started, ended sql.NullString
	err := s.Scan(&c.ID, &c.TaskID, &c.MessageID, &c.CreatedBy, &c.Number, &c.State, &c.Reason, &c.RunnerID, &c.Agent, &c.Fence,
		&created, &updated, &started, &ended, &c.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("reading chat turn: %w", err)
	}
	if c.CreatedAt, err = parseTS(created); err == nil {
		if c.UpdatedAt, err = parseTS(updated); err == nil {
			if c.StartedAt, err = parseNullTS(started); err == nil {
				c.EndedAt, err = parseNullTS(ended)
			}
		}
	}
	if err != nil {
		return c, fmt.Errorf("reading chat turn %s: %w", c.ID, err)
	}
	return c, nil
}

// ChatTurn loads a turn; domain.ErrNotFound.
func (r *Repository) ChatTurn(ctx context.Context, id string) (domain.ChatTurn, error) {
	return scanChatTurn(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+chatTurnCols+` FROM task_chat_turns WHERE id = ?`, id))
}

// SaveChatTurn writes a turn's mutable fields if its version is unchanged and increments the version.
func (r *Repository) SaveChatTurn(ctx context.Context, c *domain.ChatTurn) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE task_chat_turns SET state = ?, reason = ?, runner_id = ?, agent = ?,
		fence = ?, updated_at = ?, started_at = ?, ended_at = ?, version = version + 1 WHERE id = ? AND version = ?`,
		c.State, c.Reason, c.RunnerID, c.Agent, c.Fence, ts(c.UpdatedAt), nullTS(c.StartedAt), nullTS(c.EndedAt), c.ID, c.Version)
	if err := oneRow(res, err, "saving chat turn"); err != nil {
		return err
	}
	c.Version++
	return nil
}

// ActiveChatTurn returns the task's QUEUED or RUNNING turn; domain.ErrNotFound when there is none.
func (r *Repository) ActiveChatTurn(ctx context.Context, taskID string) (domain.ChatTurn, error) {
	return scanChatTurn(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+chatTurnCols+` FROM task_chat_turns
		WHERE task_id = ? AND state IN ('QUEUED', 'RUNNING')`, taskID))
}

// ActiveChatTurns returns at most limit QUEUED or RUNNING turns of every task, oldest first (task_chat_turns_active).
func (r *Repository) ActiveChatTurns(ctx context.Context, limit int) ([]domain.ChatTurn, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+chatTurnCols+` FROM task_chat_turns
		WHERE state IN ('QUEUED', 'RUNNING') ORDER BY created_at, id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("listing active chat turns: %w", err)
	}
	defer rows.Close()
	var out []domain.ChatTurn
	for rows.Next() {
		c, err := scanChatTurn(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChatTurnsOf loads the turns with the given ids, by id (unknown ids are left out).
func (r *Repository) ChatTurnsOf(ctx context.Context, ids []string) (map[string]domain.ChatTurn, error) {
	out := make(map[string]domain.ChatTurn, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+chatTurnCols+` FROM task_chat_turns WHERE id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("listing chat turns: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanChatTurn(rows)
		if err != nil {
			return nil, err
		}
		out[c.ID] = c
	}
	return out, rows.Err()
}

// ChatTurnTimes returns when the user sent chat turns since `since` (every send, a send again included).
func (r *Repository) ChatTurnTimes(ctx context.Context, userID string, since time.Time) ([]time.Time, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT created_at FROM task_chat_turns WHERE created_by = ? AND created_at >= ?`,
		userID, ts(since))
	if err != nil {
		return nil, fmt.Errorf("listing the user's chat turns: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("reading a chat turn time: %w", err)
		}
		at, err := parseTS(s)
		if err != nil {
			return nil, fmt.Errorf("reading a chat turn time: %w", err)
		}
		out = append(out, at)
	}
	return out, rows.Err()
}
