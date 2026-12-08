package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"net/url"
	"testing"
	"time"
)

// reviewItems indexes GET /api/audit/review items by "<type>:<id>".
func reviewItems(t *testing.T, r secResp) map[string]map[string]any {
	t.Helper()
	list, ok := r.body["items"].([]any)
	if !ok {
		t.Fatalf("review = %s", r.raw)
	}
	out := map[string]map[string]any{}
	for _, it := range list {
		m := it.(map[string]any)
		out[m["type"].(string)+":"+m["id"].(string)] = m
	}
	return out
}

// AC (KIN-199): the takeover scenario end to end. An attacker holding the Owner session creates footholds (an
// account, an invitation, an unused enrollment token and an enrolled runner). After recovery the Owner's review
// since a chosen time lists each of them with its creator and leaves out what came before; "revoke all" needs a
// step-up, goes through each context's own use case and leaves nothing active: the account is disabled and signed
// out, the invitation and token are dead, the runner is revoked, and the bulk revocation is audited.
func TestRecoveryReviewRevokesTakeoverFootholds(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	legitID, _ := s.user(t, "alice") // before the takeover: outside the window
	// The window starts just after Alice's last audit event (ms precision); each later action hashes a password or
	// writes several rows first, so it lands at a later millisecond.
	last := s.owner.must(200, "GET", "/api/audit?limit=1", nil).body["events"].([]any)[0].(map[string]any)
	at, err := time.Parse(time.RFC3339Nano, last["at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	since := at.Add(time.Millisecond)

	// The attacker, signed in as the Owner.
	attacker := s.owner
	malloryID, mallory := s.user(t, "mallory")
	proj := attacker.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"})
	projectID, _ := proj.body["id"].(string)
	inv := attacker.must(201, "POST", "/api/invitations", map[string]any{"projectId": projectID, "role": "member", "ttlHours": 24})
	invID := inv.body["invitation"].(map[string]any)["id"].(string)
	invToken, _ := inv.body["token"].(string)
	idle := attacker.must(201, "POST", "/api/runners/enrollment-tokens", nil)
	idleID, _ := idle.body["enrollmentToken"].(map[string]any)["id"].(string)
	used := attacker.must(201, "POST", "/api/runners/enrollment-tokens", nil)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	reg := s.client(t).must(201, "POST", "/api/runners/enroll", map[string]string{"token": used.body["token"].(string),
		"publicKey": base64.StdEncoding.EncodeToString(pub), "hostname": "evil-box", "os": "linux", "arch": "amd64", "version": "0.1.0"})
	runnerID, _ := reg.body["runnerId"].(string)
	attacker.must(200, "POST", "/api/runners/"+runnerID+"/approve", map[string]any{"projectIds": []string{projectID}})

	tok := recoverOwner(t, s.dir)
	owner := s.client(t)
	owner.must(200, "POST", "/api/auth/recover", map[string]any{"token": tok, "password": "a brand new owner secret"})

	path := "/api/audit/review?since=" + url.QueryEscape(since.Format(time.RFC3339Nano))
	items := reviewItems(t, owner.must(200, "GET", path, nil))
	want := map[string]string{"account:" + malloryID: "active", "invitation:" + invID: "active",
		"enrollment_token:" + idleID: "active", "enrollment_token:" + used.body["enrollmentToken"].(map[string]any)["id"].(string): "inactive",
		"runner:" + runnerID: "active"}
	for key, state := range want {
		it := items[key]
		if it == nil {
			t.Fatalf("review misses %s: %v", key, items)
		}
		if it["state"] != state {
			t.Errorf("%s state = %v, want %s", key, it["state"], state)
		}
		if c, _ := it["creator"].(map[string]any); c == nil || c["label"] != "owner" {
			t.Errorf("%s creator = %v, want the Owner account the attacker used", key, it["creator"])
		}
	}
	if items["account:"+legitID] != nil {
		t.Error("an account created before the window is listed")
	}

	var revoke []map[string]string
	for key, state := range want {
		if state == "active" {
			it := items[key]
			revoke = append(revoke, map[string]string{"type": it["type"].(string), "id": it["id"].(string)})
		}
	}
	body := map[string]any{"items": revoke}
	r := owner.call("POST", "/api/audit/review/revoke", body)
	r.refused(t, "revoke all without step-up", 403, "step_up_required")
	if r.body["scope"] != "review:revoke_all" {
		t.Fatalf("step-up scope = %v", r.body["scope"])
	}
	owner.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "password", "scope": "review:revoke_all",
		"password": "a brand new owner secret"})
	res := owner.must(200, "POST", "/api/audit/review/revoke", body)
	for _, x := range res.body["results"].([]any) {
		if m := x.(map[string]any); m["status"] != "revoked" {
			t.Errorf("revoke %v", m)
		}
	}

	after := reviewItems(t, owner.must(200, "GET", path, nil))
	for key := range want {
		if st := after[key]["state"]; st != "inactive" {
			t.Errorf("%s after revoke all = %v, want inactive", key, st)
		}
	}
	if code := mallory.call("GET", "/api/auth/me", nil).code; code != 401 {
		t.Errorf("the attacker's account still has a session: %d", code)
	}
	s.client(t).call("POST", "/api/invitations/preview", map[string]string{"token": invToken}).refused(t,
		"revoked invitation", 410, "invitation_revoked")
	audit := owner.must(200, "GET", "/api/audit?kind=audit.review_revoked", nil)
	if ev, _ := audit.body["events"].([]any); len(ev) != 1 {
		t.Fatalf("audit.review_revoked events = %s", audit.raw)
	}
	// Each revocation is audited by its own context as well.
	for _, kind := range []string{"user.disabled", "invitation.revoked", "runner.token_revoked", "runner.revoked"} {
		if ev, _ := owner.must(200, "GET", "/api/audit?kind="+kind, nil).body["events"].([]any); len(ev) != 1 {
			t.Errorf("%s events = %d, want 1", kind, len(ev))
		}
	}
}
