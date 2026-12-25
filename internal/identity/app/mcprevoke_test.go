package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

type revokedUsers []string

func (r *revokedUsers) DeleteByUser(_ context.Context, userID string) error {
	*r = append(*r, userID)
	return nil
}

// KIN-644: taking the account back ends the MCP tokens, on every self-service path.
func TestOwnPasswordChangeRevokesMCPTokens(t *testing.T) {
	t.Parallel()
	s, _, _, _ := accountsFixtureWithAudit()
	var r revokedUsers
	s.MCPTokens = &r
	if err := s.ChangePassword(t.Context(), bobP, "bob password 12", "another password 12", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r, revokedUsers{"u-bob"}) {
		t.Fatalf("revoked %v", r)
	}
}

func TestRemovePasswordRevokesMCPTokens(t *testing.T) {
	t.Parallel()
	s, repo, _, _ := accountsFixtureWithAudit()
	s.Guard = &SignInGuard{Users: repo, Passkeys: countedPasskeys(2)}
	var r revokedUsers
	s.MCPTokens = &r
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r, revokedUsers{"u-bob"}) {
		t.Fatalf("revoked %v", r)
	}
}

func TestEndingOtherSessionsRevokesMCPTokens(t *testing.T) {
	t.Parallel()
	f := newSessionsFixture()
	var r revokedUsers
	f.svc.MCPTokens = &r
	cur := f.add(t, "u1", domain.ViaPassword, 0)
	f.add(t, "u1", domain.ViaPasskey, time.Hour)
	for range 2 { // also when no other session is left
		if _, err := f.svc.RevokeOthers(t.Context(), "u1", cur.TokenHash); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(r, revokedUsers{"u1", "u1"}) {
		t.Fatalf("revoked %v", r)
	}
}
