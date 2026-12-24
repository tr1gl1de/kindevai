package httpapi

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-635: a passkey's name is the person's own text; one shaped like a credential must not make the outbox refuse
// the suspected-clone alert (and roll back the mark).
func TestCloneAlertOfACredentialShapedPasskeyNameIsAccepted(t *testing.T) {
	t.Parallel()
	e := passkeyStack(t, pkOrigin)
	a := e.withPasskey(t)
	if _, err := e.db.ExecContext(t.Context(), "UPDATE webauthn_credentials SET name = 'password=abc'"); err != nil {
		t.Fatal(err)
	}
	a.count = 5
	if rec := e.signIn(t, a); rec.Code != 200 {
		t.Fatalf("counter 5 = %d %s", rec.Code, rec.Body)
	}
	clone := *a
	wantPasskeyInvalid(t, e.signIn(t, &clone))
	if len(e.outbox.msgs) != 1 {
		t.Fatalf("alert = %+v", e.outbox.msgs)
	}
	real := messaging.NewOutbox(dbtest.Open(t), messaging.Config{})
	if err := real.Enqueue(t.Context(), e.outbox.msgs[0]); err != nil {
		t.Fatal(err)
	}
}
