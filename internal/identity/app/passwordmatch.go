package app

import (
	"context"
	"fmt"
)

// PasswordMatcher tells whether a candidate is a user's own password (KIN-388, the integrations port). It only
// answers yes or no; the candidate is never stored or logged, and the Argon2id verification goes through the shared
// hasher, so its concurrency cap bounds the cost. The caller applies the sign-in rate limits.
type PasswordMatcher struct {
	Users     UserRepository
	Passwords PasswordVerifier
}

// Matches is false for an account without a password.
func (m PasswordMatcher) Matches(ctx context.Context, userID, candidate string) (bool, error) {
	u, err := m.Users.ByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("loading user: %w", err)
	}
	if !u.HasPassword() {
		return false, nil
	}
	ok, err := m.Passwords.Verify(ctx, u.PasswordHash, candidate)
	if err != nil {
		return false, fmt.Errorf("verifying password: %w", err)
	}
	return ok, nil
}
