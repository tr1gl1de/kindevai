package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// The rows of the chats' files (migration 0130); the files themselves are under <data>/artifacts/chat-attachments.

const attachmentCols = `a.id, a.session_id, COALESCE(s.project_id, 'user:' || s.user_id), COALESCE(a.message_id, ''), a.uploaded_by, a.name,
	a.size, a.content_type, a.kind, a.sha256, a.created_at`

const attachmentFrom = ` FROM orchestrator_attachments a JOIN orchestrator_sessions s ON s.id = a.session_id `

// maxIDsPerQuery keeps a statement's parameters well below SQLite's bound.
const maxIDsPerQuery = 500

func marks(n int) string { return "?" + strings.Repeat(", ?", n-1) }

func anys(ids []string) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// attachments reads the rows a condition selects; the condition is one of the texts below, never input.
func (s *Store) attachments(ctx context.Context, where string, args ...any) ([]domain.Attachment, error) {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx, `SELECT `+attachmentCols+attachmentFrom+where, args...) //nolint:gosec // see above
	if err != nil {
		return nil, fmt.Errorf("reading chat attachments: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	var out []domain.Attachment
	for rows.Next() {
		var a domain.Attachment
		var created string
		if err := rows.Scan(&a.ID, &a.SessionID, &a.Chat, &a.MessageID, &a.UploadedBy, &a.Name, &a.Size, &a.ContentType, &a.Kind, &a.SHA256,
			&created); err != nil {
			return nil, fmt.Errorf("reading a chat attachment: %w", err)
		}
		a.CreatedAt, _ = time.Parse(tsFormat, created)
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateAttachment stores a draft; domain.ErrNotFound when its chat is gone.
func (s *Store) CreateAttachment(ctx context.Context, a domain.Attachment) error {
	_, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`INSERT INTO orchestrator_attachments(id, session_id, uploaded_by, name, size, content_type, kind, sha256, created_at)
		 VALUES (?,?,?,?,?,?,?,?,?)`,
		a.ID, a.SessionID, a.UploadedBy, a.Name, a.Size, a.ContentType, a.Kind, a.SHA256, a.CreatedAt.UTC().Format(tsFormat))
	switch {
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("chat session %s: %w", a.SessionID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("storing a chat attachment: %w", err)
	}
	return nil
}

// Attachment returns one file; domain.ErrNotFound.
func (s *Store) Attachment(ctx context.Context, id string) (domain.Attachment, error) {
	out, err := s.attachments(ctx, `WHERE a.id = ?`, id)
	if err != nil {
		return domain.Attachment{}, err
	}
	if len(out) == 0 {
		return domain.Attachment{}, domain.ErrNotFound
	}
	return out[0], nil
}

// DraftAttachments returns the person's drafts of the chat's session, oldest first.
func (s *Store) DraftAttachments(ctx context.Context, sessionID, userID string) ([]domain.Attachment, error) {
	return s.attachments(ctx, `WHERE a.session_id = ? AND a.uploaded_by = ? AND a.message_id IS NULL ORDER BY a.created_at, a.rowid`, sessionID, userID)
}

// UserDraftBytes is the size of the person's drafts over all chats.
func (s *Store) UserDraftBytes(ctx context.Context, userID string) (int64, error) {
	var n int64
	if err := db.Conn(ctx, s.db).QueryRowContext(ctx,
		`SELECT COALESCE(SUM(size), 0) FROM orchestrator_attachments WHERE uploaded_by = ? AND message_id IS NULL`, userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("summing chat drafts: %w", err)
	}
	return n, nil
}

// BindAttachments makes the drafts the message's files; domain.ErrConflict when one of them is no longer a draft.
func (s *Store) BindAttachments(ctx context.Context, ids []string, messageID string) error {
	if len(ids) == 0 {
		return nil
	}
	res, err := db.Conn(ctx, s.db).ExecContext(ctx,
		`UPDATE orchestrator_attachments SET message_id = ? WHERE message_id IS NULL AND id IN (`+marks(len(ids))+`)`, //nolint:gosec // placeholders only
		append([]any{messageID}, anys(ids)...)...)
	if err != nil {
		return fmt.Errorf("binding chat attachments: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n != int64(len(ids)) {
		return fmt.Errorf("binding chat attachments: %w", domain.ErrConflict)
	}
	return nil
}

// DeleteDraft deletes the file's row only while it is a draft and reports whether it did.
func (s *Store) DeleteDraft(ctx context.Context, id string) (bool, error) {
	res, err := db.Conn(ctx, s.db).ExecContext(ctx, `DELETE FROM orchestrator_attachments WHERE id = ? AND message_id IS NULL`, id)
	if err != nil {
		return false, fmt.Errorf("deleting a chat draft: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// MessageAttachments returns the files of these messages by message id, each list oldest first.
func (s *Store) MessageAttachments(ctx context.Context, messageIDs []string) (map[string][]domain.Attachment, error) {
	out := map[string][]domain.Attachment{}
	for len(messageIDs) > 0 {
		n := min(len(messageIDs), maxIDsPerQuery)
		list, err := s.attachments(ctx, `WHERE a.message_id IN (`+marks(n)+`) ORDER BY a.created_at, a.rowid`, anys(messageIDs[:n])...)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			out[a.MessageID] = append(out[a.MessageID], a)
		}
		messageIDs = messageIDs[n:]
	}
	return out, nil
}

// StaleDrafts returns at most limit drafts uploaded before `before`, oldest first.
func (s *Store) StaleDrafts(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error) {
	return s.attachments(ctx, `WHERE a.message_id IS NULL AND a.created_at < ? ORDER BY a.created_at LIMIT ?`, before.UTC().Format(tsFormat), limit)
}

// AttachmentIDs reports which of ids have a row.
func (s *Store) AttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	for len(ids) > 0 {
		n := min(len(ids), maxIDsPerQuery)
		if err := s.knownAttachments(ctx, ids[:n], out); err != nil {
			return nil, err
		}
		ids = ids[n:]
	}
	return out, nil
}

func (s *Store) knownAttachments(ctx context.Context, ids []string, out map[string]bool) error {
	rows, err := db.Conn(ctx, s.db).QueryContext(ctx, `SELECT id FROM orchestrator_attachments WHERE id IN (`+marks(len(ids))+`)`, anys(ids)...) //nolint:gosec // placeholders only
	if err != nil {
		return fmt.Errorf("reading chat attachment ids: %w", err)
	}
	defer rows.Close() //nolint:errcheck // read-only
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("reading chat attachment ids: %w", err)
		}
		out[id] = true
	}
	return rows.Err()
}

// AttachmentBytes is the size of every stored file of the chats.
func (s *Store) AttachmentBytes(ctx context.Context) (int64, error) {
	var n int64
	if err := db.Conn(ctx, s.db).QueryRowContext(ctx, `SELECT COALESCE(SUM(size), 0) FROM orchestrator_attachments`).Scan(&n); err != nil {
		return 0, fmt.Errorf("summing chat attachments: %w", err)
	}
	return n, nil
}
