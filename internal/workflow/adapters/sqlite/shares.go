package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Artifact share links (KIN-133): one row per external link; the token is stored as its SHA-256 only.

var _ app.ArtifactShareRepository = (*Repository)(nil)

const shareCols = `id, artifact_id, task_id, token_hash, created_by, created_by_login, one_time, created_at,
	expires_at, COALESCE(used_at, ''), uses`

func scanShare(row scanner) (domain.ArtifactShare, error) {
	var s domain.ArtifactShare
	var created, expires, used string
	if err := row.Scan(&s.ID, &s.ArtifactID, &s.TaskID, &s.TokenHash, &s.CreatedBy, &s.CreatedByLogin, &s.OneTime,
		&created, &expires, &used, &s.Uses); err != nil {
		return s, err
	}
	var err error
	if s.CreatedAt, err = parseTS(created); err != nil {
		return s, fmt.Errorf("share %s: %w", s.ID, err)
	}
	if s.ExpiresAt, err = parseTS(expires); err != nil {
		return s, fmt.Errorf("share %s: %w", s.ID, err)
	}
	if used != "" {
		if s.UsedAt, err = parseTS(used); err != nil {
			return s, fmt.Errorf("share %s: %w", s.ID, err)
		}
	}
	return s, nil
}

func (r *Repository) oneShare(ctx context.Context, where string, arg any) (domain.ArtifactShare, error) {
	s, err := scanShare(db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT `+shareCols+` FROM artifact_shares WHERE `+where, arg))
	if errors.Is(err, sql.ErrNoRows) {
		return s, domain.ErrNotFound
	}
	if err != nil {
		return s, fmt.Errorf("reading share: %w", err)
	}
	return s, nil
}

// CreateShare inserts a link: domain.ErrNotFound when its artifact or task is gone.
func (r *Repository) CreateShare(ctx context.Context, s *domain.ArtifactShare) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO artifact_shares(id, artifact_id, task_id, token_hash,
		created_by, created_by_login, one_time, created_at, expires_at, uses) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0)`,
		s.ID, s.ArtifactID, s.TaskID, s.TokenHash, s.CreatedBy, s.CreatedByLogin, s.OneTime, ts(s.CreatedAt),
		ts(s.ExpiresAt))
	switch {
	case db.IsForeignKeyViolation(err):
		return fmt.Errorf("artifact %s: %w", s.ArtifactID, domain.ErrNotFound)
	case err != nil:
		return fmt.Errorf("creating share: %w", err)
	}
	return nil
}

// ShareByHash returns the link stored with this token hash (domain.ErrNotFound).
func (r *Repository) ShareByHash(ctx context.Context, hash []byte) (domain.ArtifactShare, error) {
	return r.oneShare(ctx, `token_hash = ?`, hash)
}

// Share returns one link (domain.ErrNotFound).
func (r *Repository) Share(ctx context.Context, id string) (domain.ArtifactShare, error) {
	return r.oneShare(ctx, `id = ?`, id)
}

// ActiveShares returns the artifact's links still serving at now, newest first.
func (r *Repository) ActiveShares(ctx context.Context, artifactID string, now time.Time) ([]domain.ArtifactShare, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT `+shareCols+` FROM artifact_shares
		WHERE artifact_id = ? AND expires_at > ? AND (one_time = 0 OR uses = 0) ORDER BY created_at DESC, id DESC`,
		artifactID, ts(now))
	if err != nil {
		return nil, fmt.Errorf("reading shares: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.ArtifactShare
	for rows.Next() {
		s, err := scanShare(rows)
		if err != nil {
			return nil, fmt.Errorf("reading shares: %w", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ConsumeShare counts one use of the link at now, atomically: false when it is no longer active (expired, a
// one-time link already used, revoked or gone), so of two concurrent uses of a one-time link exactly one wins.
func (r *Repository) ConsumeShare(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE artifact_shares SET uses = uses + 1, used_at = ?
		WHERE id = ? AND expires_at > ? AND (one_time = 0 OR uses = 0)`, ts(now), id, ts(now))
	if err != nil {
		return false, fmt.Errorf("using share: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("using share: %w", err)
	}
	return n == 1, nil
}

// DeleteShare deletes a link (missing: nothing happens).
func (r *Repository) DeleteShare(ctx context.Context, id string) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM artifact_shares WHERE id = ?`, id); err != nil {
		return fmt.Errorf("deleting share: %w", err)
	}
	return nil
}

// DeleteDeadShares deletes the links that no longer serve at now (expired or consumed one-time links).
func (r *Repository) DeleteDeadShares(ctx context.Context, now time.Time) (int64, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `DELETE FROM artifact_shares
		WHERE expires_at <= ? OR (one_time = 1 AND uses > 0)`, ts(now))
	if err != nil {
		return 0, fmt.Errorf("deleting dead shares: %w", err)
	}
	return res.RowsAffected()
}
