package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Card attachments (KIN-250): tracker_attachments (0063) with their retention marks (0067).

var _ app.AttachmentRepository = (*Repository)(nil)

const attachmentCols = `id, issue_id, uploaded_by, name, size, content_type, kind, sha256, created_at,
	COALESCE(purged_at, ''), COALESCE(purge_reason, '')`

func scanAttachment(row scanner) (domain.Attachment, error) {
	var a domain.Attachment
	var created, purged, reason string
	if err := row.Scan(&a.ID, &a.IssueID, &a.UploadedBy, &a.Name, &a.Size, &a.ContentType, &a.Kind, &a.SHA256, &created,
		&purged, &reason); err != nil {
		return domain.Attachment{}, err
	}
	a.CreatedAt = parseTS(created)
	if purged != "" {
		a.PurgedAt, a.PurgeReason = parseTS(purged), domain.PurgeReason(reason)
	}
	return a, nil
}

func (r *Repository) attachments(ctx context.Context, query string, args ...any) ([]domain.Attachment, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, "SELECT "+attachmentCols+" FROM tracker_attachments "+query, args...)
	if err != nil {
		return nil, fmt.Errorf("loading attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.Attachment
	for rows.Next() {
		a, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("loading attachments: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateAttachment inserts a card's attachment.
func (r *Repository) CreateAttachment(ctx context.Context, a domain.Attachment) error {
	_, err := r.conn(ctx).ExecContext(ctx, `INSERT INTO tracker_attachments(id, issue_id, uploaded_by, name, size,
		content_type, kind, sha256, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.IssueID, a.UploadedBy, a.Name, a.Size, a.ContentType, a.Kind, a.SHA256, ts(a.CreatedAt))
	if err != nil {
		return fmt.Errorf("saving attachment: %w", err)
	}
	return nil
}

// Attachment loads one attachment (domain.ErrNotFound).
func (r *Repository) Attachment(ctx context.Context, id string) (domain.Attachment, error) {
	a, err := scanAttachment(r.conn(ctx).QueryRowContext(ctx, "SELECT "+attachmentCols+" FROM tracker_attachments WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Attachment{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Attachment{}, fmt.Errorf("loading attachment: %w", err)
	}
	return a, nil
}

// IssueAttachments lists a card's attachments (purged ones too), oldest first.
func (r *Repository) IssueAttachments(ctx context.Context, issueID string) ([]domain.Attachment, error) {
	return r.attachments(ctx, "WHERE issue_id = ? ORDER BY created_at, id", issueID)
}

// PurgeAttachments marks the stored ones of ids removed and reports how many it marked.
func (r *Repository) PurgeAttachments(ctx context.Context, ids []string, reason domain.PurgeReason, at time.Time) (int, error) {
	n := 0
	err := chunks(ids, func(part []string) error {
		res, err := r.conn(ctx).ExecContext(ctx, `UPDATE tracker_attachments SET purged_at = ?, purge_reason = ?
			WHERE purged_at IS NULL AND id IN (`+placeholders(len(part))+`)`, append([]any{ts(at), string(reason)}, anys(part)...)...)
		if err != nil {
			return fmt.Errorf("purging attachments: %w", err)
		}
		k, err := res.RowsAffected()
		n += int(k)
		return err
	})
	return n, err
}

// AttachmentBytes is the size of the stored (not purged) card files.
func (r *Repository) AttachmentBytes(ctx context.Context) (int64, error) {
	var n int64
	if err := r.conn(ctx).QueryRowContext(ctx, "SELECT COALESCE(SUM(size), 0) FROM tracker_attachments WHERE purged_at IS NULL").Scan(&n); err != nil {
		return 0, fmt.Errorf("summing attachments: %w", err)
	}
	return n, nil
}

// LiveAttachmentIDs reports which of ids name stored (not purged) files.
func (r *Repository) LiveAttachmentIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	err := chunks(ids, func(part []string) error {
		rows, err := r.conn(ctx).QueryContext(ctx, `SELECT id FROM tracker_attachments WHERE purged_at IS NULL AND id IN (`+
			placeholders(len(part))+`)`, anys(part)...)
		if err != nil {
			return fmt.Errorf("loading attachment ids: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return out, err
}

// CardsWithFiles lists cards that store files, by id after afterID: whether each sits in a done column and since its
// last move (or creation).
func (r *Repository) CardsWithFiles(ctx context.Context, afterID string, limit int) ([]app.FileCard, error) {
	rows, err := r.conn(ctx).QueryContext(ctx, `SELECT i.id, i.project_id, c.category = 'done',
		COALESCE((SELECT MAX(e.at) FROM tracker_issue_events e WHERE e.issue_id = i.id AND e.field = 'column'), i.created_at)
		FROM tracker_issues i JOIN tracker_columns c ON c.project_id = i.project_id AND c.id = i.column_id
		WHERE i.id > ? AND EXISTS (SELECT 1 FROM tracker_attachments a WHERE a.issue_id = i.id AND a.purged_at IS NULL)
		ORDER BY i.id LIMIT ?`, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("loading cards with files: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []app.FileCard
	for rows.Next() {
		var c app.FileCard
		var since string
		if err := rows.Scan(&c.IssueID, &c.ProjectID, &c.Done, &since); err != nil {
			return nil, fmt.Errorf("loading cards with files: %w", err)
		}
		c.DoneSince = parseTS(since)
		out = append(out, c)
	}
	return out, rows.Err()
}

// ExpiredAttachments lists stored files created before before, oldest first.
func (r *Repository) ExpiredAttachments(ctx context.Context, before time.Time, limit int) ([]domain.Attachment, error) {
	return r.attachments(ctx, "WHERE purged_at IS NULL AND created_at < ? ORDER BY created_at, id LIMIT ?", ts(before), limit)
}
