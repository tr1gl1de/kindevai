package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KIN-445: revoking one item from the review asks for a registered step-up scope for every reviewable type except a
// share link (whose own revocation needs none), so a new type cannot slip through without a step-up.
func TestRevokeOneScopeCoversEveryReviewType(t *testing.T) {
	t.Parallel()
	for _, typ := range domain.ReviewTypes {
		scope := RevokeOneScope(domain.ReviewRef{Type: typ, ID: "x1"})
		if typ == domain.ReviewShareLink {
			if scope != "" {
				t.Errorf("share link scope = %q, want none", scope)
			}
			continue
		}
		if _, err := identity.NewStepUpScope(scope); err != nil {
			t.Errorf("type %q: scope %q is not a registered step-up scope: %v", typ, scope, err)
		}
	}
}

// An unknown type fails closed: it asks for the bulk step-up instead of none.
func TestRevokeOneScopeFailsClosed(t *testing.T) {
	t.Parallel()
	if got := RevokeOneScope(domain.ReviewRef{Type: "future_type", ID: "x1"}); got != ScopeReviewRevokeAll {
		t.Fatalf("unknown type scope = %q, want %q", got, ScopeReviewRevokeAll)
	}
}
