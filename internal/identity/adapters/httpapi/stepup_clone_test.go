package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// KIN-445: a passkey that sign-in flagged as a suspected clone (its signature counter went back) no longer signs in,
// and it confirms no step-up either, whatever counter it shows: a session opened earlier, e.g. by whoever holds the
// clone, cannot keep confirming dangerous actions with it (the use is refused where it is recorded). The refusal is
// audited and the password still confirms.
func TestStepUpPasskeyRefusesASuspectedClone(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	alice, _ := login(t, e.h, "alice", pkPass)
	a := newAuthenticator(t)
	e.registerWith(t, alice, "laptop", a)
	a.count = 5
	if rec := e.signIn(t, a); rec.Code != 200 {
		t.Fatalf("sign-in = %d %s", rec.Code, rec.Body)
	}
	clone := *a // same key, stale counter: sign-in flags the passkey
	wantPasskeyInvalid(t, e.signIn(t, &clone))

	a.count = 9 // a counter that advanced does not lift the flag
	b := e.stepUpBegin(t, alice, "terminal:r1")
	wantError(t, e.stepUpFinish(t, alice, "terminal:r1", b.ID, a.assert(t, b.Options)), http.StatusForbidden, "passkey_invalid")
	if c := e.danger(t, alice, "r1"); c != http.StatusForbidden {
		t.Fatalf("a suspected clone granted a step-up: %d", c)
	}
	denied := e.stepUpAudit(t, "auth.step_up_denied")
	if len(denied) != 1 || !strings.Contains(denied[0], `"passkeyId":`) {
		t.Fatalf("denied audit = %v", denied)
	}
	// The password still confirms: the account is not locked out of step-up.
	if rec := e.call(t, "POST", "/api/auth/step-up", alice, map[string]string{"method": "password", "scope": "terminal:r1",
		"password": pkPass}); rec.Code != 200 {
		t.Fatalf("password step-up = %d %s", rec.Code, rec.Body)
	}
}
