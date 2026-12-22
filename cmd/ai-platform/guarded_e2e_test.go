package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"testing"

	approvalsdomain "github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

// AC (KIN-441), end to end through the served Control Plane: every newly guarded endpoint is wired to the real
// step-up (identity's RequireStepUp, never a nil guard): without a grant the Owner gets 403 step_up_required with the
// action's scope, its tier and the Owner's methods, and nothing changes; after a password step-up the same request
// goes through.
func TestGuardedEndpointsAskForStepUpEndToEnd(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	project := s.owner.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"}).body["id"].(string)
	repo := s.owner.must(201, "POST", "/api/projects/"+project+"/repositories", map[string]string{"owner": "acme", "name": "web"}).body["id"].(string)
	carolID, _ := s.user(t, "carol")
	tok := s.owner.must(201, "POST", "/api/runners/enrollment-tokens", nil)
	tokenID := s.owner.must(201, "POST", "/api/runners/enrollment-tokens", nil).body["enrollmentToken"].(map[string]any)["id"].(string)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	runner := s.client(t).must(201, "POST", "/api/runners/enroll", map[string]string{"token": tok.body["token"].(string),
		"publicKey": base64.StdEncoding.EncodeToString(pub), "hostname": "box", "os": "linux", "arch": "amd64", "version": "0.1.0"}).body["runnerId"].(string)

	for _, c := range []struct {
		method, path string
		body         any
		scope        string
	}{
		{"POST", "/api/runners/enrollment-tokens", nil, "enrollment_token:create"},
		{"POST", "/api/runners/enrollment-tokens/" + tokenID + "/revoke", nil, "enrollment_token_revoke:" + tokenID},
		{"POST", "/api/runners/" + runner + "/revoke", nil, "runner_revoke:" + runner},
		{"DELETE", "/api/projects/" + project + "/repositories/" + repo, nil, "repository_remove:" + project + "." + repo},
		{"PUT", "/api/integrations/youtrack", map[string]string{"baseUrl": "https://acme.youtrack.cloud", "token": "perm:x.y.z"}, "integration_secret:youtrack"},
		{"POST", "/api/runners/" + runner + "/approve", map[string]any{"projectIds": []string{project}}, "runner_approve:" + runner},
		{"POST", "/api/projects/" + project + "/repositories", map[string]string{"owner": "acme", "name": "api"}, "repository_add:" + project},
		{"POST", "/api/projects/" + project + "/repositories/batch", map[string]any{"repositories": []map[string]string{{"owner": "acme", "name": "api"}}}, "repository_add:" + project},
		{"PUT", "/api/projects/" + project + "/repositories/" + repo, map[string]string{"integrationBranch": "next"}, "repository_update:" + project + "." + repo},
		{"PUT", "/api/integrations/youtrack/webhook", map[string]string{"secret": strings.Repeat("w", 40)}, "integration_secret:youtrack_webhook"},
		{"DELETE", "/api/integrations/youtrack/webhook", nil, "integration_secret:youtrack_webhook"},
		{"PUT", "/api/telegram/settings", map[string]string{"botUsername": "kindev_bot", "appShortName": "app", "botToken": secBotToken}, "integration_secret:telegram"},
		{"POST", "/api/users", map[string]string{"login": "dave"}, "user_create:new"},
		{"POST", "/api/users/" + carolID + "/disable", nil, "user_disable:" + carolID},
		{"POST", "/api/users/" + carolID + "/enable", nil, "user_enable:" + carolID},
		{"POST", "/api/users/" + carolID + "/reset-password", nil, "user_password_reset:" + carolID},
		{"PUT", "/api/projects/" + project + "/members/carol", map[string]string{"role": "member"}, "member_role:" + project + ".carol"},
		{"DELETE", "/api/projects/" + project + "/members/carol", nil, "member_role:" + project + ".carol"},
	} {
		r := s.owner.call(c.method, c.path, c.body)
		methods, _ := r.body["methods"].([]any)
		if r.code != 403 || r.body["error"] != "step_up_required" || r.body["scope"] != c.scope || r.body["tier"] != "dangerous" ||
			len(methods) == 0 {
			t.Errorf("%s %s without step-up = %d %s, want 403 step_up_required %s (dangerous)", c.method, c.path, r.code, r.raw, c.scope)
		}
	}
	// Sensitive: the risk policy (autonomy family).
	if r := s.owner.call("PUT", "/api/projects/"+project+"/risk-policy", map[string]any{"version": approvalsdomain.DefaultPolicy().Version(false), "rules": []map[string]any{
		{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}); r.code != 403 || r.body["scope"] != "risk_policy:"+project ||
		r.body["tier"] != "sensitive" {
		t.Errorf("risk policy without step-up = %d %s", r.code, r.raw)
	}
	if r := s.owner.must(200, "GET", "/api/runners/"+runner, nil); r.body["status"] == "revoked" {
		t.Fatal("runner revoked without a step-up")
	}
	if r := s.owner.must(200, "GET", "/api/users", nil); strings.Contains(r.raw, `"dave"`) {
		t.Fatal("account created without a step-up")
	}
	// With a step-up (must confirms with the password and retries) the same requests go through.
	s.owner.must(200, "PUT", "/api/projects/"+project+"/members/carol", map[string]string{"role": "member"})
	s.owner.must(204, "DELETE", "/api/projects/"+project+"/repositories/"+repo, nil)
	s.owner.must(200, "POST", "/api/runners/"+runner+"/revoke", nil)
	s.owner.must(204, "POST", "/api/users/"+carolID+"/disable", nil)
}
