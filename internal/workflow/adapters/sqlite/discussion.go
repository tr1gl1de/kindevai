package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var _ app.DiscussionRepository = (*Repository)(nil)

const messageCols = `id, task_id, role, author, plan_revision, text, status, reason, notice, revision, reply_to, run_id,
	agent, model, usage_json, work_ms, delivered_at, sent_at, created_at, updated_at, version, details_json`

func scanMessage(row scanner, more ...any) (domain.DiscussionMessage, error) {
	var m domain.DiscussionMessage
	var usage, created, updated, details string
	var workMs int64
	var delivered, sent sql.NullString
	err := row.Scan(append([]any{&m.ID, &m.TaskID, &m.Role, &m.Author, &m.PlanRevision, &m.Text, &m.Status, &m.Reason, &m.Notice,
		&m.Revision, &m.ReplyTo, &m.RunID, &m.Agent, &m.Model, &usage, &workMs, &delivered, &sent, &created, &updated, &m.Version,
		&details}, more...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return m, domain.ErrNotFound
	}
	if err != nil {
		return m, fmt.Errorf("reading discussion message: %w", err)
	}
	m.Work = time.Duration(workMs) * time.Millisecond
	if details != "{}" {
		if err := json.Unmarshal([]byte(details), &m.Details); err != nil {
			return m, fmt.Errorf("discussion message %s details: %w", m.ID, err)
		}
	}
	if err := json.Unmarshal([]byte(usage), &m.Usage); err != nil {
		return m, fmt.Errorf("discussion message %s usage: %w", m.ID, err)
	}
	var sentAt *time.Time
	if sentAt, err = parseNullTS(sent); err == nil && sentAt != nil {
		m.SentAt = *sentAt
	}
	if m.DeliveredAt, err = parseNullTS(delivered); err == nil {
		if m.CreatedAt, err = parseTS(created); err == nil {
			m.UpdatedAt, err = parseTS(updated)
		}
	}
	if err != nil {
		return m, fmt.Errorf("reading discussion message %s: %w", m.ID, err)
	}
	return m, nil
}

// CreateMessage inserts a message at version 1; domain.ErrConflict when its turn already has an answer.
func (r *Repository) CreateMessage(ctx context.Context, m *domain.DiscussionMessage) error {
	usage, err := json.Marshal(m.Usage)
	if err != nil {
		return fmt.Errorf("encoding the message usage: %w", err)
	}
	details := []byte("{}")
	if len(m.Details) > 0 {
		if details, err = json.Marshal(m.Details); err != nil {
			return fmt.Errorf("encoding the message details: %w", err)
		}
	}
	_, err = db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO plan_discussion_messages(`+messageCols+`, request_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		m.ID, m.TaskID, m.Role, m.Author, m.PlanRevision, m.Text, m.Status, m.Reason, m.Notice, m.Revision, m.ReplyTo,
		m.RunID, m.Agent, m.Model, string(usage), m.Work.Milliseconds(), nullTS(m.DeliveredAt), sentTS(m), ts(m.CreatedAt), ts(m.UpdatedAt),
		string(details), nullStr(m.RequestKey))
	switch {
	case db.IsUniqueViolation(err):
		return domain.ErrConflict
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", m.TaskID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating discussion message: %w", err)
	}
	if m.Role == domain.RoleAssistant { // an answer's CLI time is the task's agent time (KIN-75 aggregate)
		if err := refreshAgentTime(ctx, db.Conn(ctx, r.db), m.TaskID); err != nil {
			return err
		}
	}
	m.Version = 1
	return nil
}

// sentTS is a user message's last send time (NULL for answers and notices).
func sentTS(m *domain.DiscussionMessage) any {
	if m.SentAt.IsZero() {
		return nil
	}
	return ts(m.SentAt)
}

// MessageByRequestKey finds the author's message on the task that came with key (KIN-430); domain.ErrNotFound.
func (r *Repository) MessageByRequestKey(ctx context.Context, taskID, author, key string) (domain.DiscussionMessage, error) {
	return scanMessage(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+messageCols+` FROM plan_discussion_messages
		WHERE task_id = ? AND author = ? AND request_key = ?`, taskID, author, key))
}

// ForgetMessageRequestKey lets go of a message's request key (past its window).
func (r *Repository) ForgetMessageRequestKey(ctx context.Context, messageID string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE plan_discussion_messages SET request_key = NULL WHERE id = ?`, messageID); err != nil {
		return fmt.Errorf("forgetting a message's request key: %w", err)
	}
	return nil
}

// Message loads a message.
func (r *Repository) Message(ctx context.Context, id string) (domain.DiscussionMessage, error) {
	return scanMessage(db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT "+messageCols+" FROM plan_discussion_messages WHERE id = ?", id))
}

// SaveMessage writes a message's mutable fields if its version is unchanged and increments the version.
func (r *Repository) SaveMessage(ctx context.Context, m *domain.DiscussionMessage) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE plan_discussion_messages SET status = ?, reason = ?, run_id = ?,
		delivered_at = ?, sent_at = ?, updated_at = ?, version = version + 1 WHERE id = ? AND version = ?`,
		m.Status, m.Reason, m.RunID, nullTS(m.DeliveredAt), sentTS(m), ts(m.UpdatedAt), m.ID, m.Version)
	if err := oneRow(res, err, "saving discussion message"); err != nil {
		return err
	}
	m.Version++
	return nil
}

// Messages returns the task's newest limit messages, oldest first.
func (r *Repository) Messages(ctx context.Context, taskID, before string, limit int) ([]domain.DiscussionMessage, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+messageCols+`, COALESCE(request_key, '') FROM (SELECT rowid AS rid, * FROM
		plan_discussion_messages WHERE task_id = ? AND
		(? = '' OR (created_at, rowid) < (SELECT created_at, rowid FROM plan_discussion_messages WHERE id = ?)) ORDER BY created_at DESC, rowid DESC LIMIT ?) ORDER BY created_at, rid`,
		taskID, before, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing discussion messages: %w", err)
	}
	defer rows.Close()
	out := []domain.DiscussionMessage{}
	for rows.Next() {
		var key string
		m, err := scanMessage(rows, &key)
		if err != nil {
			return nil, err
		}
		m.RequestKey = key
		out = append(out, m)
	}
	return out, rows.Err()
}

// CountUserMessages counts the task's user messages.
func (r *Repository) CountUserMessages(ctx context.Context, taskID string) (int, error) {
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM plan_discussion_messages WHERE task_id = ?
		AND role = 'user'`, taskID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting discussion messages: %w", err)
	}
	return n, nil
}

// UserTurnTimes returns when the user's chat turns started since `since`: one discussion run per send, a send again
// included (a message's sent_at moves with each send again, so it would count them once, KIN-385).
func (r *Repository) UserTurnTimes(ctx context.Context, userID string, since time.Time) ([]time.Time, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT created_at FROM planning_runs WHERE kind = 'discussion'
		AND created_by = ? AND created_at >= ? ORDER BY created_at`, userID, ts(since))
	if err != nil {
		return nil, fmt.Errorf("listing the user's discussion messages: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("reading a message time: %w", err)
		}
		at, err := parseTS(s)
		if err != nil {
			return nil, err
		}
		out = append(out, at)
	}
	return out, rows.Err()
}

// DiscussionLimits returns the limits the Owner set, or the defaults.
func (r *Repository) DiscussionLimits(ctx context.Context) (domain.DiscussionLimits, error) {
	var l domain.DiscussionLimits
	var secs, chatSecs, queueSecs, reportSecs int64
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT max_message_chars, max_messages_per_plan, max_messages_per_hour,
		answer_timeout_seconds, chat_answer_timeout_seconds, chat_answer_tokens, chat_queue_timeout_seconds,
		report_timeout_seconds, report_tokens FROM plan_discussion_settings WHERE id = 1`).Scan(
		&l.MaxMessageChars, &l.MaxMessagesPerPlan, &l.MaxMessagesPerHour, &secs, &chatSecs, &l.ChatAnswerTokens, &queueSecs,
		&reportSecs, &l.ReportTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DefaultDiscussionLimits(), nil
	}
	if err != nil {
		return l, fmt.Errorf("reading discussion limits: %w", err)
	}
	l.AnswerTimeout = time.Duration(secs) * time.Second
	l.ChatAnswerTimeout = time.Duration(chatSecs) * time.Second
	l.ChatQueueTimeout = time.Duration(queueSecs) * time.Second
	l.ReportTimeout = time.Duration(reportSecs) * time.Second
	return l, nil
}

// SetDiscussionLimits stores the limits.
func (r *Repository) SetDiscussionLimits(ctx context.Context, l domain.DiscussionLimits, by string, now time.Time) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO plan_discussion_settings(id, max_message_chars,
		max_messages_per_plan, max_messages_per_hour, answer_timeout_seconds, chat_answer_timeout_seconds, chat_answer_tokens,
		chat_queue_timeout_seconds, report_timeout_seconds, report_tokens, updated_by, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET max_message_chars = excluded.max_message_chars,
		max_messages_per_plan = excluded.max_messages_per_plan, max_messages_per_hour = excluded.max_messages_per_hour,
		answer_timeout_seconds = excluded.answer_timeout_seconds,
		chat_answer_timeout_seconds = excluded.chat_answer_timeout_seconds, chat_answer_tokens = excluded.chat_answer_tokens,
		chat_queue_timeout_seconds = excluded.chat_queue_timeout_seconds,
		report_timeout_seconds = excluded.report_timeout_seconds, report_tokens = excluded.report_tokens, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		l.MaxMessageChars, l.MaxMessagesPerPlan, l.MaxMessagesPerHour, int64(l.AnswerTimeout/time.Second),
		int64(l.ChatAnswerTimeout/time.Second), l.ChatAnswerTokens, int64(l.ChatQueueTimeout/time.Second),
		int64(l.ReportTimeout/time.Second), l.ReportTokens, by, ts(now))
	if err != nil {
		return fmt.Errorf("saving discussion limits: %w", err)
	}
	return nil
}
