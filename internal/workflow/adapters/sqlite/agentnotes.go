package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-398: the person's messages to the agent while a task works.

// CreateAgentNote inserts a note.
func (r *Repository) CreateAgentNote(ctx context.Context, n domain.AgentNote) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO agent_notes(id, task_id, author, text, created_at, request_key)
		VALUES (?, ?, ?, ?, ?, ?)`, n.ID, n.TaskID, n.Author, n.Text, ts(n.CreatedAt), nullStr(n.RequestKey))
	switch {
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", n.TaskID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating agent note: %w", err)
	}
	return nil
}

// AgentNoteByRequestKey finds the author's note on the task that came with key (KIN-430); domain.ErrNotFound.
func (r *Repository) AgentNoteByRequestKey(ctx context.Context, taskID, author, key string) (domain.AgentNote, error) {
	var n domain.AgentNote
	var created string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT id, task_id, author, text, created_at FROM agent_notes
		WHERE task_id = ? AND author = ? AND request_key = ?`, taskID, author, key).Scan(&n.ID, &n.TaskID, &n.Author, &n.Text, &created)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return n, domain.ErrNotFound
	case err != nil:
		return n, fmt.Errorf("reading agent note by request key: %w", err)
	}
	if n.CreatedAt, err = parseTS(created); err != nil {
		return n, fmt.Errorf("reading agent note %s: %w", n.ID, err)
	}
	n.RequestKey = key
	return n, nil
}

// ForgetAgentNoteRequestKey lets go of a note's request key (past its window).
func (r *Repository) ForgetAgentNoteRequestKey(ctx context.Context, id string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE agent_notes SET request_key = NULL WHERE id = ?`, id); err != nil {
		return fmt.Errorf("forgetting a note's request key: %w", err)
	}
	return nil
}

// AgentNotes returns the task's newest limit notes, oldest first.
func (r *Repository) AgentNotes(ctx context.Context, taskID string, limit int) ([]domain.AgentNote, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT id, task_id, author, text, created_at, read_step_id, read_fence,
		read_at, COALESCE(request_key, '') FROM (SELECT rowid AS rid, * FROM agent_notes WHERE task_id = ? ORDER BY created_at DESC, rowid DESC LIMIT ?)
		ORDER BY created_at, rid`, taskID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing agent notes: %w", err)
	}
	defer rows.Close()
	out := []domain.AgentNote{}
	for rows.Next() {
		var n domain.AgentNote
		var created string
		var read sql.NullString
		if err := rows.Scan(&n.ID, &n.TaskID, &n.Author, &n.Text, &created, &n.ReadStepID, &n.ReadFence, &read, &n.RequestKey); err != nil {
			return nil, fmt.Errorf("reading agent note: %w", err)
		}
		if n.CreatedAt, err = parseTS(created); err == nil {
			n.ReadAt, err = parseNullTS(read)
		}
		if err != nil {
			return nil, fmt.Errorf("reading agent note %s: %w", n.ID, err)
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AgentNoteTimes returns when the author wrote notes since `since`.
func (r *Repository) AgentNoteTimes(ctx context.Context, author string, since time.Time) ([]time.Time, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT created_at FROM agent_notes WHERE author = ? AND created_at >= ?`,
		author, ts(since))
	if err != nil {
		return nil, fmt.Errorf("listing agent note times: %w", err)
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("reading agent note time: %w", err)
		}
		at, err := parseTS(s)
		if err != nil {
			return nil, fmt.Errorf("reading agent note time: %w", err)
		}
		out = append(out, at)
	}
	return out, rows.Err()
}

// MarkAgentNotesRead records the assignment that carried the notes (the workflow decides which: domain.NoteToMark).
func (r *Repository) MarkAgentNotesRead(ctx context.Context, ids []string, stepID string, fence int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	args := []any{stepID, fence, ts(at)}
	for _, id := range ids {
		args = append(args, id)
	}
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE agent_notes SET read_step_id = ?, read_fence = ?, read_at = ?
		WHERE id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("marking agent notes read: %w", err)
	}
	return nil
}
