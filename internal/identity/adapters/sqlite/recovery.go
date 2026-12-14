package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// RecoveryRepository stores one-time Owner recovery links (KIN-149).
type RecoveryRepository struct{ db *sql.DB }

// NewRecoveryRepository returns a repository on d.
func NewRecoveryRepository(d *sql.DB) *RecoveryRepository { return &RecoveryRepository{db: d} }

// Create inserts a recovery token.
func (r *RecoveryRepository) Create(ctx context.Context, t domain.RecoveryToken) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO owner_recovery_tokens(id, token_hash, user_id, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?)`, t.ID, t.TokenHash, t.UserID, ts(t.CreatedAt), ts(t.ExpiresAt))
	if err != nil {
		return fmt.Errorf("creating recovery token: %w", err)
	}
	return nil
}

// RevokePending revokes the user's tokens that are neither used nor revoked (expired ones included).
func (r *RecoveryRepository) RevokePending(ctx context.Context, userID string, now time.Time) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE owner_recovery_tokens SET revoked_at = ?
		WHERE user_id = ? AND consumed_at IS NULL AND revoked_at IS NULL`, ts(now), userID)
	if err != nil {
		return fmt.Errorf("revoking recovery tokens: %w", err)
	}
	return nil
}

// ByTokenHash loads a token; domain.ErrNotFound if unknown.
func (r *RecoveryRepository) ByTokenHash(ctx context.Context, hash []byte) (domain.RecoveryToken, error) {
	var t domain.RecoveryToken
	var created, expires string
	var consumed, revoked sql.NullString
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT id, token_hash, user_id, created_at, expires_at, consumed_at, revoked_at
		FROM owner_recovery_tokens WHERE token_hash = ?`, hash).
		Scan(&t.ID, &t.TokenHash, &t.UserID, &created, &expires, &consumed, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.RecoveryToken{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.RecoveryToken{}, fmt.Errorf("reading recovery token: %w", err)
	}
	if t.CreatedAt, err = parseTS(created); err != nil {
		return domain.RecoveryToken{}, fmt.Errorf("reading recovery token: %w", err)
	}
	if t.ExpiresAt, err = parseTS(expires); err != nil {
		return domain.RecoveryToken{}, fmt.Errorf("reading recovery token: %w", err)
	}
	for _, f := range []struct {
		src sql.NullString
		dst **time.Time
	}{{consumed, &t.ConsumedAt}, {revoked, &t.RevokedAt}} {
		if f.src.Valid {
			v, err := parseTS(f.src.String)
			if err != nil {
				return domain.RecoveryToken{}, fmt.Errorf("reading recovery token: %w", err)
			}
			*f.dst = &v
		}
	}
	return t, nil
}

// Consume marks a pending, unexpired token used; false if it was used, revoked or expired meanwhile.
func (r *RecoveryRepository) Consume(ctx context.Context, id string, now time.Time) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE owner_recovery_tokens SET consumed_at = ?
		WHERE id = ? AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at > ?`, ts(now), id, ts(now))
	if err != nil {
		return false, fmt.Errorf("consuming recovery token: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// DeleteBefore purges tokens that expired before cutoff.
func (r *RecoveryRepository) DeleteBefore(ctx context.Context, cutoff time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM owner_recovery_tokens WHERE expires_at < ?", ts(cutoff)); err != nil {
		return fmt.Errorf("purging recovery tokens: %w", err)
	}
	return nil
}
