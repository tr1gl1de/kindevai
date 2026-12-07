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
