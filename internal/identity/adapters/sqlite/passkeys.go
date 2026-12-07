package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// PasskeyRepository stores WebAuthn user handles, credentials and challenges (KIN-147).
type PasskeyRepository struct{ db *sql.DB }

// NewPasskeyRepository returns a repository on d.
func NewPasskeyRepository(d *sql.DB) *PasskeyRepository { return &PasskeyRepository{db: d} }

// UserHandle returns the user's WebAuthn handle; domain.ErrNotFound when none was created yet.
func (r *PasskeyRepository) UserHandle(ctx context.Context, userID string) ([]byte, error) {
	var h []byte
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT handle FROM webauthn_user_handles WHERE user_id = ?", userID).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading user handle: %w", err)
	}
	return h, nil
}

// EnsureUserHandle stores handle for the user unless one exists, and returns the stored one.
func (r *PasskeyRepository) EnsureUserHandle(ctx context.Context, userID string, handle []byte) ([]byte, error) {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx,
		"INSERT INTO webauthn_user_handles(user_id, handle) VALUES (?, ?) ON CONFLICT(user_id) DO NOTHING", userID, handle); err != nil {
		return nil, fmt.Errorf("storing user handle: %w", err)
	}
	return r.UserHandle(ctx, userID)
}

//nolint:gosec // G101: column names, not a credential
const passkeyCols = `id, user_id, credential_id, public_key, attestation_type, sign_count, aaguid, transports, attachment,
	user_verified, backup_eligible, backup_state, name, created_at, last_used_at, suspected_clone_at`

func scanPasskey(row rowScanner) (domain.Passkey, error) {
	var p domain.Passkey
	var transports, name, created string
	var lastUsed, clone sql.NullString
	var signCount int64
	err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.PublicKey, &p.AttestationType, &signCount, &p.AAGUID,
		&transports, &p.Attachment, &p.UserVerified, &p.BackupEligible, &p.BackupState, &name, &created, &lastUsed, &clone)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Passkey{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Passkey{}, fmt.Errorf("reading passkey: %w", err)
	}
	p.SignCount, p.Name = uint32(signCount), domain.PasskeyName(name) //nolint:gosec // CHECK keeps it a uint32 written by Create
	if transports != "" {
		p.Transports = strings.Split(transports, ",")
	}
	if p.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return domain.Passkey{}, fmt.Errorf("reading passkey: %w", err)
	}
	if lastUsed.Valid {
		if p.LastUsedAt, err = time.Parse(time.RFC3339Nano, lastUsed.String); err != nil {
			return domain.Passkey{}, fmt.Errorf("reading passkey: %w", err)
		}
	}
	if clone.Valid {
		if p.SuspectedCloneAt, err = time.Parse(time.RFC3339Nano, clone.String); err != nil {
			return domain.Passkey{}, fmt.Errorf("reading passkey: %w", err)
		}
	}
	return p, nil
}

// Create stores a credential; a credential id registered before (by anyone) is domain.ErrPasskeyExists.
func (r *PasskeyRepository) Create(ctx context.Context, p domain.Passkey) error {
	aaguid := p.AAGUID
	if aaguid == nil {
		aaguid = []byte{}
	}
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO webauthn_credentials(id, user_id, credential_id, public_key,
		attestation_type, sign_count, aaguid, transports, attachment, user_verified, backup_eligible, backup_state, name, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.UserID, p.CredentialID, p.PublicKey, p.AttestationType, int64(p.SignCount), aaguid,
		strings.Join(p.Transports, ","), p.Attachment, p.UserVerified, p.BackupEligible, p.BackupState, string(p.Name),
		p.CreatedAt.UTC().Format(tsFormat))
	if db.IsUniqueViolation(err) {
		return domain.ErrPasskeyExists
	}
	if err != nil {
		return fmt.Errorf("storing passkey: %w", err)
	}
	return nil
}

// ListByUser returns the user's passkeys, oldest first.
func (r *PasskeyRepository) ListByUser(ctx context.Context, userID string) ([]domain.Passkey, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx,
		"SELECT "+passkeyCols+" FROM webauthn_credentials WHERE user_id = ? ORDER BY created_at, id", userID)
	if err != nil {
		return nil, fmt.Errorf("listing passkeys: %w", err)
	}
	defer rows.Close()
	var out []domain.Passkey
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountByUser counts the user's passkeys.
func (r *PasskeyRepository) CountByUser(ctx context.Context, userID string) (int, error) {
	var n int
	if err := db.Conn(ctx, r.db).QueryRowContext(ctx, "SELECT count(*) FROM webauthn_credentials WHERE user_id = ?", userID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting passkeys: %w", err)
	}
	return n, nil
}

// ByID loads one of the user's passkeys; another user's id is domain.ErrNotFound.
func (r *PasskeyRepository) ByID(ctx context.Context, userID, id string) (domain.Passkey, error) {
	return scanPasskey(db.Conn(ctx, r.db).QueryRowContext(ctx,
		"SELECT "+passkeyCols+" FROM webauthn_credentials WHERE id = ? AND user_id = ?", id, userID))
}

// ByCredentialID loads a passkey by its WebAuthn credential id (sign-in, KIN-150); domain.ErrNotFound if unknown.
func (r *PasskeyRepository) ByCredentialID(ctx context.Context, credentialID []byte) (domain.Passkey, error) {
	return scanPasskey(db.Conn(ctx, r.db).QueryRowContext(ctx,
		"SELECT "+passkeyCols+" FROM webauthn_credentials WHERE credential_id = ?", credentialID))
}

// RecordSignIn stores the new signature counter and last use unless the passkey is a suspected clone or its stored
// counter moved on concurrently so that signCount no longer advances it: then domain.ErrPasskeyCloneSuspected. A
// received 0 (synced passkey) never lowers a stored counter, so a clone reporting 0 cannot reset the clone check.
func (r *PasskeyRepository) RecordSignIn(ctx context.Context, id string, signCount uint32, at time.Time) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE webauthn_credentials SET sign_count = max(sign_count, ?1), last_used_at = ?2
		WHERE id = ?3 AND suspected_clone_at IS NULL AND (sign_count = 0 OR ?1 = 0 OR sign_count < ?1)`,
		int64(signCount), at.UTC().Format(tsFormat), id)
	if err != nil {
		return fmt.Errorf("recording passkey sign-in: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("recording passkey sign-in: %w", err)
	} else if n == 0 {
		return domain.ErrPasskeyCloneSuspected
	}
	return nil
}

// MarkSuspectedClone flags the passkey as a suspected clone; false when it already was (or is gone).
func (r *PasskeyRepository) MarkSuspectedClone(ctx context.Context, id string, at time.Time) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx,
		"UPDATE webauthn_credentials SET suspected_clone_at = ? WHERE id = ? AND suspected_clone_at IS NULL",
		at.UTC().Format(tsFormat), id)
	if err != nil {
		return false, fmt.Errorf("marking passkey as suspected clone: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("marking passkey as suspected clone: %w", err)
	}
	return n == 1, nil
}

func (r *PasskeyRepository) change(ctx context.Context, q string, args ...any) error {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("updating passkey: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// Rename renames one of the user's passkeys.
func (r *PasskeyRepository) Rename(ctx context.Context, userID, id string, name domain.PasskeyName) error {
	return r.change(ctx, "UPDATE webauthn_credentials SET name = ? WHERE id = ? AND user_id = ?", string(name), id, userID)
}

// Delete removes one of the user's passkeys.
func (r *PasskeyRepository) Delete(ctx context.Context, userID, id string) error {
	return r.change(ctx, "DELETE FROM webauthn_credentials WHERE id = ? AND user_id = ?", id, userID)
}

// DeleteByUser removes all of the user's passkeys (Owner recovery, KIN-149) and returns how many there were.
func (r *PasskeyRepository) DeleteByUser(ctx context.Context, userID string) (int, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, "DELETE FROM webauthn_credentials WHERE user_id = ?", userID)
	if err != nil {
		return 0, fmt.Errorf("revoking passkeys: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("revoking passkeys: %w", err)
	}
	return int(n), nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateChallenge stores an issued challenge.
func (r *PasskeyRepository) CreateChallenge(ctx context.Context, c domain.Challenge) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO webauthn_challenges(id_hash, user_id, session_hash, purpose,
		scope, challenge, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		c.IDHash, nullable(c.UserID), c.SessionHash, string(c.Purpose), c.Scope, c.Value,
		c.CreatedAt.UTC().Format(tsFormat), c.ExpiresAt.UTC().Format(tsFormat))
	if err != nil {
		return fmt.Errorf("storing challenge: %w", err)
	}
	return nil
}

// ConsumeChallenge marks the challenge used if it is unused, unexpired at now and issued to this user, session
// and purpose — one conditional UPDATE, so of two concurrent uses exactly one succeeds. Every mismatch is
// domain.ErrChallengeInvalid.
func (r *PasskeyRepository) ConsumeChallenge(ctx context.Context, idHash []byte, userID string, sessionHash []byte,
	purpose domain.ChallengePurpose, now time.Time) (domain.Challenge, error) {
	c := domain.Challenge{IDHash: idHash, UserID: userID, SessionHash: sessionHash, Purpose: purpose}
	var scope, created, expires string
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `UPDATE webauthn_challenges SET used_at = ?1
		WHERE id_hash = ?2 AND used_at IS NULL AND expires_at > ?1 AND purpose = ?3
		  AND user_id IS ?4 AND session_hash IS ?5
		RETURNING scope, challenge, created_at, expires_at`,
		now.UTC().Format(tsFormat), idHash, string(purpose), nullable(userID), sessionHash).
		Scan(&scope, &c.Value, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Challenge{}, domain.ErrChallengeInvalid
	}
	if err != nil {
		return domain.Challenge{}, fmt.Errorf("consuming challenge: %w", err)
	}
	c.Scope = scope
	if c.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return domain.Challenge{}, fmt.Errorf("reading challenge: %w", err)
	}
	if c.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires); err != nil {
		return domain.Challenge{}, fmt.Errorf("reading challenge: %w", err)
	}
	return c, nil
}

// DeleteExpiredChallenges removes challenges that expired by now or were used (they can never be used again).
func (r *PasskeyRepository) DeleteExpiredChallenges(ctx context.Context, now time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx,
		"DELETE FROM webauthn_challenges WHERE expires_at <= ? OR used_at IS NOT NULL", now.UTC().Format(tsFormat)); err != nil {
		return fmt.Errorf("purging challenges: %w", err)
	}
	return nil
}
