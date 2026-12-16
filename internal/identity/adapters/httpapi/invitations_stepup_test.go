package httpapi

import (
	"bytes"
	"net/http"
	"testing"
)

// KIN-451/452 AC: creating an invitation (a new account with a project role) and revoking one need a dangerous
// step-up of exactly that project or invitation: without one nothing is created or revoked, with one it works. A
// member, an unknown project or role and an invitation that is no longer pending are refused before any prompt, so
// a grant already given stays unused.
func TestInvitationsNeedStepUp(t *testing.T) {
	t.Parallel()
	h, d := invitationsStack(t, &bytes.Buffer{}, 100)
	owner, _ := login(t, h, "owner", "correct horse battery")
	create := call{method: "POST", target: "/api/invitations", body: `{"projectId":"p1","role":"member"}`, cookie: owner}
	rec := doCall(t, h, create)
	wantError(t, rec, http.StatusForbidden, "step_up_required")
	if got := decode(t, rec)["scope"]; got != "invitation_create:p1" {
		t.Fatalf("scope = %v", got)
	}
	if n := countRows(t, d, "SELECT count(*) FROM invitations"); n != 0 {
		t.Fatalf("%d invitations created without a step-up", n)
	}

	stepUpWith(t, h, owner, InvitationCreateScope("p1"))
	wantError(t, doCall(t, h, call{method: "POST", target: "/api/invitations", body: `{"projectId":"nope","role":"member"}`, cookie: owner}), 422, "validation")
	wantError(t, doCall(t, h, call{method: "POST", target: "/api/invitations", body: `{"projectId":"p1","role":"emperor"}`, cookie: owner}), 422, "validation")
	rec = doCall(t, h, create) // the grant survived the refusals above
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with a step-up = %d %s", rec.Code, rec.Body)
	}
	id, _ := decode(t, rec)["invitation"].(map[string]any)["id"].(string)
	wantError(t, doCall(t, h, create), http.StatusForbidden, "step_up_required") // single use

	revoke := call{method: "POST", target: "/api/invitations/" + id + "/revoke", cookie: owner}
	wantError(t, doCall(t, h, revoke), http.StatusForbidden, "step_up_required")
	if n := countRows(t, d, "SELECT count(*) FROM invitations WHERE revoked_at IS NULL"); n != 1 {
		t.Fatal("invitation revoked without a step-up")
	}
	wantError(t, doCall(t, h, call{method: "POST", target: "/api/invitations/missing/revoke", cookie: owner}), 404, "invitation_not_found")
	stepUpWith(t, h, owner, InvitationRevokeScope(id))
	if rec := doCall(t, h, revoke); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke with a step-up = %d %s", rec.Code, rec.Body)
	}
	stepUpWith(t, h, owner, InvitationRevokeScope(id))
	wantError(t, doCall(t, h, revoke), 422, "validation") // no longer pending: refused before the step-up
}
