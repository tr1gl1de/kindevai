package httpapi_test

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/audit/domain"
)

// KIN-445 (regression): revoking a single item from the security review was not guarded, so it disabled an account
// (and revoked an invitation, an enrolment token or a runner) without the step-up its own endpoint asks for since
// KIN-441/451. One item now asks for the step-up of that object's own revocation: without a grant and with a grant
// of another scope it is refused and nothing changes; its own scope revokes it. A share link, whose own revocation
// needs no step-up, needs none here either.
func TestReviewRevokeOneAsksForTheObjectsOwnStepUp(t *testing.T) {
	t.Parallel()
	own := map[domain.ReviewType]string{
		domain.ReviewAccount:         "user_disable:x2",
		domain.ReviewInvitation:      "invitation_revoke:x2",
		domain.ReviewEnrollmentToken: "enrollment_token_revoke:x2",
		domain.ReviewRunner:          "runner_revoke:x2",
		domain.ReviewShareLink:       "",
	}
	if len(own) != len(domain.ReviewTypes) {
		t.Fatalf("the table covers %d of %d review types", len(own), len(domain.ReviewTypes))
	}
	for _, typ := range domain.ReviewTypes {
		scope, ok := own[typ]
		if !ok {
			t.Fatalf("review type %q is not in the table", typ)
		}
		t.Run(string(typ), func(t *testing.T) {
			t.Parallel()
			h, acc := reviewSetup(t)
			acc.mu.Lock()
			acc.active["x2"] = true
			acc.mu.Unlock()
			active := func() bool { acc.mu.Lock(); defer acc.mu.Unlock(); return acc.active["x2"] }
			one := map[string]any{"items": []map[string]string{{"type": string(typ), "id": "x2"}}}
			if scope == "" { // share link: no step-up at all
				if w := post(t, h, "owner", "", "/api/audit/review/revoke", one); w.Code != http.StatusOK || active() {
					t.Fatalf("share link without a grant = %d %s", w.Code, w.Body)
				}
				return
			}
			for name, grant := range map[string]string{"no grant": "", "bulk grant": "review:revoke_all",
				"another object's grant": scope[:len(scope)-2] + "x3", "another action's grant": "terminal:x2"} {
				w := post(t, h, "owner", grant, "/api/audit/review/revoke", one)
				if w.Code != http.StatusForbidden || !bytes.Contains(w.Body.Bytes(), []byte(`"scope":"`+scope+`"`)) || !active() {
					t.Fatalf("%s = %d %s (active %v), want 403 asking for %s", name, w.Code, w.Body, active(), scope)
				}
			}
			if w := post(t, h, "owner", scope, "/api/audit/review/revoke", one); w.Code != http.StatusOK || active() {
				t.Fatalf("with its own step-up = %d %s", w.Code, w.Body)
			}
		})
	}
}
