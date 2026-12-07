package sqlite

import (
	"context"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// RecordUse stores a successful assertion's signature counter, backup state and time (KIN-152). The counter rule
// (domain.CheckSignCount) is re-checked in the UPDATE itself, so of two concurrent assertions with the same
// counter only one is recorded; the other is domain.ErrPasskeyCloned. A passkey marked as a suspected clone
// (KIN-150) is never used again: also domain.ErrPasskeyCloned. An unknown passkey is domain.ErrNotFound.
func (r *PasskeyRepository) RecordUse(ctx context.Context, userID, id string, signCount uint32, backupState bool, at time.Time) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE webauthn_credentials
		SET sign_count = ?1, backup_state = ?2, last_used_at = ?3
		WHERE id = ?4 AND user_id = ?5 AND suspected_clone_at IS NULL AND (sign_count < ?1 OR (sign_count = 0 AND ?1 = 0))`,
		int64(signCount), backupState, at.UTC().Format(tsFormat), id, userID)
	if err != nil {
		return fmt.Errorf("recording passkey use: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("recording passkey use: %w", err)
	} else if n == 1 {
		return nil
	}
	if _, err := r.ByID(ctx, userID, id); err != nil {
		return err
	}
	return domain.ErrPasskeyCloned
}
