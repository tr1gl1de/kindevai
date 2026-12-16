package domain

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func TestRecoveryTokenIsRandomAndHashed(t *testing.T) {
	t.Parallel()
	plain, hash, err := NewRecoveryToken(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 43 || len(hash) != 32 || !bytes.Equal(hash, HashRecoveryToken(plain)) {
		t.Fatalf("token %q (%d bytes hash) is not a 256-bit token with its SHA-256", plain, len(hash))
	}
	other, _, _ := NewRecoveryToken(rand.Reader)
	if other == plain {
		t.Fatal("tokens repeat")
	}
}

func TestRecoveryTokenStates(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tok := NewRecovery("r1", HashRecoveryToken("x"), "u1", now)
	if !tok.ExpiresAt.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("TTL: expires %v", tok.ExpiresAt)
	}
	if err := tok.Usable(now.Add(14 * time.Minute)); err != nil {
		t.Fatalf("fresh token: %v", err)
	}
	if err := tok.Usable(now.Add(15 * time.Minute)); !errors.Is(err, ErrRecoveryExpired) {
		t.Fatalf("expired token: %v", err)
	}
	used, revoked := tok, tok
	used.ConsumedAt, revoked.RevokedAt = &now, &now
	if err := used.Usable(now); !errors.Is(err, ErrRecoveryUsed) {
		t.Fatalf("used token: %v", err)
	}
	if err := revoked.Usable(now); !errors.Is(err, ErrRecoveryRevoked) {
		t.Fatalf("revoked token: %v", err)
	}
}

// KIN-443: a passkey enrolled on the recovery page answers a challenge bound to the recovery link, never to a
// session: the binding differs from the token's stored hash and between links.
func TestRecoveryChallengeBinding(t *testing.T) {
	t.Parallel()
	a, b := RecoveryChallengeBinding("token-a"), RecoveryChallengeBinding("token-b")
	if len(a) != 32 || bytes.Equal(a, b) || bytes.Equal(a, HashRecoveryToken("token-a")) {
		t.Fatalf("binding %x / %x is not a distinct 32-byte value", a, b)
	}
	if !bytes.Equal(a, RecoveryChallengeBinding("token-a")) {
		t.Fatal("binding is not stable for one link")
	}
}
