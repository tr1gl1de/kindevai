package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"time"
)

// Owner recovery errors (KIN-149). As with invitations, whoever presents the token already holds the link, so the
// specific state leaks nothing; an unknown token is ErrRecoveryInvalid.
var (
	ErrRecoveryInvalid = errors.New("invalid recovery link")
	ErrRecoveryUsed    = errors.New("recovery link already used")
	ErrRecoveryRevoked = errors.New("recovery link replaced by a newer one")
	ErrRecoveryExpired = errors.New("recovery link expired")
	// ErrRecoveryChoiceChanged: a passkey recovery finished with another keep-passkeys choice than the one its
	// challenge was issued for (KIN-443).
	ErrRecoveryChoiceChanged = errors.New("the recovery choices changed since the passkey registration started")
)

// RecoveryTTL is how long an Owner recovery link works.
const RecoveryTTL = 15 * time.Minute

// RecoveryToken is a one-time Owner recovery link issued from the host shell (`ai-platform recover-owner`).
// Only the SHA-256 of the 256-bit token is stored.
type RecoveryToken struct {
	ID         string
	TokenHash  []byte
	UserID     string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ConsumedAt *time.Time
	RevokedAt  *time.Time
}

// NewRecovery is a fresh recovery token for userID, valid for RecoveryTTL from now.
func NewRecovery(id string, hash []byte, userID string, now time.Time) RecoveryToken {
	return RecoveryToken{ID: id, TokenHash: hash, UserID: userID, CreatedAt: now, ExpiresAt: now.Add(RecoveryTTL)}
}

// NewRecoveryToken returns a random 256-bit token (plaintext, printed once) and its stored hash.
func NewRecoveryToken(rnd io.Reader) (string, []byte, error) {
	var b [32]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return "", nil, fmt.Errorf("generating recovery token: %w", err)
	}
	plain := base64.RawURLEncoding.EncodeToString(b[:])
	return plain, HashRecoveryToken(plain), nil
}

// HashRecoveryToken is the lookup key for a presented token.
func HashRecoveryToken(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// RecoveryChallengeBinding is what a passkey registration challenge issued on the recovery page is bound to in
// place of a session hash (KIN-443): only the holder of this link can finish it, and it can never pass as a
// session-bound challenge (a different hash input than any session token or the stored token hash).
func RecoveryChallengeBinding(plain string) []byte {
	h := sha256.Sum256([]byte("kindevai/owner-recovery/passkey\x00" + plain))
	return h[:]
}

// RecoveryChoiceTag is stored in the scope column of a recovery passkey challenge (it is not a step-up scope): the
// keep-passkeys choice made when the registration began, so the finish cannot change it (the creation options
// excluded the kept passkeys).
func RecoveryChoiceTag(keepPasskeys bool) string {
	if keepPasskeys {
		return "recovery-keep-passkeys"
	}
	return "recovery-revoke-passkeys"
}

// CheckRecoveryChoice returns ErrRecoveryChoiceChanged unless the challenge scope records keepPasskeys.
func CheckRecoveryChoice(challengeScope string, keepPasskeys bool) error {
	if challengeScope != RecoveryChoiceTag(keepPasskeys) {
		return ErrRecoveryChoiceChanged
	}
	return nil
}

// Usable returns nil while the token may be used at now. Used and revoked win over expired.
func (t RecoveryToken) Usable(now time.Time) error {
	switch {
	case t.ConsumedAt != nil:
		return ErrRecoveryUsed
	case t.RevokedAt != nil:
		return ErrRecoveryRevoked
	case !now.Before(t.ExpiresAt):
		return ErrRecoveryExpired
	}
	return nil
}
