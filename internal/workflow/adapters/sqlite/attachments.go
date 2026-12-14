package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Plan chat attachments (KIN-123): rows of the files under <data>/artifacts/attachments.

var _ app.AttachmentRepository = (*Repository)(nil)

const attachmentCols = `id, task_id, COALESCE(message_id, ''), uploaded_by, name, size, content_type, kind, sha256, created_at,
	COALESCE(purged_at, ''), COALESCE(purge_reason, ''), COALESCE(keep_until, ''), task_file`

// draft is an attachment uploaded for a chat message that was not sent yet; stored one that belongs to its task for good
// (sent with a message, or a file of the task itself, KIN-368).
const (
	draft  = `(message_id IS NULL AND task_file = 0)`
	stored = `(message_id IS NOT NULL OR task_file = 1)`
)

func scanAttachment(row scanner) (domain.Attachment, error) {
	var a domain.Attachment
	var created, purged, keep string
	if err := row.Scan(&a.ID, &a.TaskID, &a.MessageID, &a.UploadedBy, &a.Name, &a.Size, &a.ContentType, &a.Kind, &a.SHA256,
		&created, &purged, &a.PurgeReason, &keep, &a.TaskFile); err != nil {
		return a, err
	}
	var err error
	if a.CreatedAt, err = parseTS(created); err != nil {
		return a, fmt.Errorf("attachment %s: %w", a.ID, err)
	}
	if purged != "" {
		if a.PurgedAt, err = parseTS(purged); err != nil {
			return a, fmt.Errorf("attachment %s: %w", a.ID, err)
		}
	}
	if keep != "" {
		if a.KeepUntil, err = parseTS(keep); err != nil {
			return a, fmt.Errorf("attachment %s: %w", a.ID, err)
		}
	}
	return a, nil
}

func (r *Repository) attachments(ctx context.Context, q string, args ...any) ([]domain.Attachment, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+attachmentCols+` FROM plan_discussion_attachments `+q, args...)
	if err != nil {
		return nil, fmt.Errorf("reading attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Attachment
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("reading attachments: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateAttachment inserts a draft (or bound) attachment; domain.ErrNotFound when its task is gone.
func (r *Repository) CreateAttachment(ctx context.Context, a *domain.Attachment) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO plan_discussion_attachments(id, task_id, message_id,
		uploaded_by, name, size, content_type, kind, sha256, created_at, task_file) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.TaskID, nullStr(a.MessageID), a.UploadedBy, a.Name, a.Size, a.ContentType, string(a.Kind), a.SHA256, ts(a.CreatedAt), a.TaskFile)
	switch {
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("task %s: %w", a.TaskID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating attachment: %w", err)
	}
	return nil
}

// Attachment returns one attachment (domain.ErrNotFound).
func (r *Repository) Attachment(ctx context.Context, id string) (domain.Attachment, error) {
	out, err := r.attachments(ctx, `WHERE id = ?`, id)
	if err != nil {
		return domain.Attachment{}, err
	}
	if len(out) == 0 {
		return domain.Attachment{}, domain.ErrNotFound
	}
	return out[0], nil
}

// DraftAttachments returns the user's drafts of the task, oldest first.
func (r *Repository) DraftAttachments(ctx context.Context, taskID, userID string) ([]domain.Attachment, error) {
	return r.attachments(ctx, `WHERE task_id = ? AND uploaded_by = ? AND `+draft+` AND purged_at IS NULL
		ORDER BY created_at, id`, taskID, userID)
}

// TaskFiles returns the files of the task itself, removed ones too, oldest first (KIN-368).
func (r *Repository) TaskFiles(ctx context.Context, taskID string) ([]domain.Attachment, error) {
	return r.attachments(ctx, `WHERE task_id = ? AND task_file = 1 ORDER BY created_at, id`, taskID)
}

// MessageAttachments returns the task's sent attachments by message, oldest first.
func (r *Repository) MessageAttachments(ctx context.Context, taskID string) (map[string][]domain.Attachment, error) {
	list, err := r.attachments(ctx, `WHERE task_id = ? AND message_id IS NOT NULL ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	out := map[string][]domain.Attachment{}
	for _, a := range list {
		out[a.MessageID] = append(out[a.MessageID], a)
	}
	return out, nil
}

// AttachmentsOf returns one message's attachments, oldest first.
func (r *Repository) AttachmentsOf(ctx context.Context, messageID string) ([]domain.Attachment, error) {
	return r.attachments(ctx, `WHERE message_id = ? ORDER BY created_at, id`, messageID)
}

// BindAttachments binds drafts to messageID; domain.ErrConflict when one of them is no longer a draft.
func (r *Repository) BindAttachments(ctx context.Context, ids []string, messageID string) error {
	if len(ids) == 0 {
		return nil
	}
	args := []any{messageID}
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE plan_discussion_attachments SET message_id = ?
		WHERE `+draft+` AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("binding attachments: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != int64(len(ids)) {
		return fmt.Errorf("binding attachments: %w", domain.ErrConflict)
	}
	return nil
}

// DeleteAttachment removes an attachment's row (none: nothing happens).
func (r *Repository) DeleteAttachment(ctx context.Context, id string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM plan_discussion_attachments WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting attachment: %w", err)
	}
	return nil
}

// DeleteDraft deletes the attachment only while it is a draft and reports whether it did.
func (r *Repository) DeleteDraft(ctx context.Context, id string) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM plan_discussion_attachments WHERE id = ? AND `+draft, id)
	if err != nil {
		return false, fmt.Errorf("deleting draft attachment: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// UserDraftBytes is the size of the user's drafts over all tasks.
func (r *Repository) UserDraftBytes(ctx context.Context, userID string) (int64, error) {
	var n int64
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM plan_discussion_attachments
		WHERE uploaded_by = ? AND `+draft+` AND purged_at IS NULL`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("summing drafts: %w", err)
	}
	return n, nil
}

// StaleDrafts returns at most limit drafts uploaded before `before`.
func (r *Repository) StaleDrafts(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error) {
	return r.attachments(ctx, `WHERE `+draft+` AND created_at < ? ORDER BY created_at LIMIT ?`, ts(before), limit)
}

// FinishedTasksWithFiles returns at most limit tasks in one of states, unchanged since before, that still have
// sent attachments with their files (KIN-229; KIN-256: FAILED tasks are asked for apart, with their own grace).
func (r *Repository) FinishedTasksWithFiles(ctx context.Context, states []domain.TaskState, before, now time.Time, limit int) ([]string, error) {
	if len(states) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(states)+3)
	for _, st := range states {
		args = append(args, string(st))
	}
	args = append(args, ts(before), ts(now), limit)
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT t.id FROM tasks t
		WHERE t.state IN (?`+strings.Repeat(", ?", len(states)-1)+`) AND t.updated_at < ? AND EXISTS (
			SELECT 1 FROM plan_discussion_attachments a
			WHERE a.task_id = t.id AND `+stored+` AND a.purged_at IS NULL
				AND (a.keep_until IS NULL OR a.keep_until <= ?))
		ORDER BY t.updated_at LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("reading finished tasks with attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading finished tasks with attachments: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ExpiredAttachments returns at most limit sent attachments with their files uploaded before `before` (KIN-229).
func (r *Repository) ExpiredAttachments(ctx context.Context, before, now time.Time, limit int) ([]domain.Attachment, error) {
	return r.attachments(ctx, `WHERE `+stored+` AND purged_at IS NULL AND created_at < ?
		AND (keep_until IS NULL OR keep_until <= ?) ORDER BY created_at, id LIMIT ?`, ts(before), ts(now), limit)
}

// KeptAttachments sums the files held at now in the projects (nil: all) and names at most limit of their tasks, the
// latest first (KIN-297).
func (r *Repository) KeptAttachments(ctx context.Context, projectIDs []string, now time.Time, limit int) (app.KeptAttachments, error) {
	var out app.KeptAttachments
	if projectIDs != nil && len(projectIDs) == 0 {
		return out, nil
	}
	args := []any{ts(now)}
	in := ""
	if projectIDs != nil {
		in = " AND t.project_id IN (?" + strings.Repeat(", ?", len(projectIDs)-1) + ")"
		for _, id := range projectIDs {
			args = append(args, id)
		}
	}
	from := ` FROM plan_discussion_attachments a JOIN tasks t ON t.id = a.task_id
		WHERE a.keep_until > ? AND a.purged_at IS NULL` + in
	var until string
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT count(*), COALESCE(SUM(a.size), 0), COALESCE(MIN(a.keep_until), '')`+from,
		args...).Scan(&out.Files, &out.Bytes, &until); err != nil {
		return out, fmt.Errorf("summing kept attachments: %w", err)
	}
	if out.Files == 0 {
		return out, nil
	}
	var err error
	if out.Until, err = parseTS(until); err != nil {
		return out, fmt.Errorf("kept attachments: %w", err)
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT t.id, t.title, count(*)`+from+`
		GROUP BY t.id ORDER BY t.updated_at DESC, t.id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return out, fmt.Errorf("reading tasks with kept attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var k app.KeptTask
		if err := rows.Scan(&k.ID, &k.Title, &k.Files); err != nil {
			return out, fmt.Errorf("reading tasks with kept attachments: %w", err)
		}
		out.Tasks = append(out.Tasks, k)
	}
	return out, rows.Err()
}

// PurgeAttachments marks the attachments among ids whose files are still stored as purged at `at` for reason and
// reports how many it marked (KIN-229).
func (r *Repository) PurgeAttachments(ctx context.Context, ids []string, reason domain.PurgeReason, at time.Time) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	args := []any{ts(at), string(reason)}
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE plan_discussion_attachments SET purged_at = ?, purge_reason = ?
		WHERE purged_at IS NULL AND id IN (?`+strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("purging attachments: %w", err)
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// AttachmentBytes is the size of every stored attachment (purged ones have no file).
func (r *Repository) AttachmentBytes(ctx context.Context) (int64, error) {
	var n int64
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM plan_discussion_attachments
		WHERE purged_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("summing attachments: %w", err)
	}
	return n, nil
}

// AttachmentIDs reports which of ids still have a row whose file is kept (not purged).
func (r *Repository) AttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for len(ids) > 0 {
		n := min(len(ids), 500)
		if err := r.knownIDs(ctx, ids[:n], out); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

func (r *Repository) knownIDs(ctx context.Context, ids []string, out map[string]bool) error {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT id FROM plan_discussion_attachments WHERE purged_at IS NULL AND id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return fmt.Errorf("reading attachment ids: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("reading attachment ids: %w", err)
		}
		out[id] = true
	}
	return rows.Err()
}
