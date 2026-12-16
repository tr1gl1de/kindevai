package httpapi_test

import (
	"bytes"
	"net/http"
	"testing"
)

// KIN-445 (regression): revoking a single item from the security review was not guarded, so it disabled an account
// (and revoked an invitation, an enrolment token or a runner) without the step-up its own endpoint asks for since
// KIN-441/451. One item now asks for the step-up of that object's own revocation, a grant of another scope does not
// open it, and nothing changes until it is confirmed.
func TestReviewRevokeOneAsksForTheObjectsOwnStepUp(t *testing.T) {
	t.Parallel()
	h, acc := reviewSetup(t)
	one := map[string]any{"items": []map[string]string{{"type": "account", "id": "u2"}}}
	for _, grant := range []string{"", "review:revoke_all", "user_disable:u3"} {
		w := post(t, h, "owner", grant, "/api/audit/review/revoke", one)
		if w.Code != http.StatusForbidden || !bytes.Contains(w.Body.Bytes(), []byte(`"scope":"user_disable:u2"`)) || !acc.active["u2"] {
			t.Fatalf("revoke one with grant %q = %d %s (active %v)", grant, w.Code, w.Body, acc.active["u2"])
		}
	}
	if w := post(t, h, "owner", "user_disable:u2", "/api/audit/review/revoke", one); w.Code != http.StatusOK || acc.active["u2"] {
		t.Fatalf("revoke one with its step-up = %d %s", w.Code, w.Body)
	}
}
