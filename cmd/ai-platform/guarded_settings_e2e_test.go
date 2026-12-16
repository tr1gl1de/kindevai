package main

import (
	"testing"
)

// AC (KIN-452), end to end through the served Control Plane: the remaining security settings are wired to the real
// step-up (never a nil guard): without a grant the Owner gets 403 step_up_required with the action's scope, its tier
// and the Owner's methods; after a password step-up the same request goes through. Loosening only: the emergency
// stop, turning a CLI off and switching maintenance on never ask.
func TestRemainingSettingsAskForStepUpEndToEnd(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	project := s.owner.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"}).body["id"].(string)

	// Brakes and narrowing never ask.
	s.owner.must(200, "POST", "/api/agents/switches/codex/emergency-stop", nil)
	if r := s.owner.call("PUT", "/api/agents/switches/claude", map[string]bool{"enabled": false}); r.code != 204 {
		t.Fatalf("turning a CLI off = %d %s", r.code, r.raw)
	}

	for _, c := range []struct {
		method, path string
		body         any
		scope, tier  string
	}{
		{"PUT", "/api/agents/switches/codex", map[string]bool{"enabled": true}, "agent_switch:codex", "sensitive"},
		{"PUT", "/api/agents/bindings/implementer", map[string]any{"primary": map[string]string{"agent": "claude"}}, "agent_binding:implementer", "sensitive"},
		{"DELETE", "/api/projects/" + project + "/agents/bindings/reviewer", nil, "agent_binding:" + project + ".reviewer", "sensitive"},
		{"POST", "/api/network/profiles", map[string]string{"name": "Corp"}, "network_profile:new", "dangerous"},
		{"PUT", "/api/network/assignments", map[string]string{"level": "project", "target": project, "profileId": ""}, "network_assignment:project." + project, "dangerous"},
		{"POST", "/api/invitations", map[string]string{"projectId": project, "role": "member"}, "invitation_create:" + project, "dangerous"},
	} {
		r := s.owner.call(c.method, c.path, c.body)
		methods, _ := r.body["methods"].([]any)
		if r.code != 403 || r.body["error"] != "step_up_required" || r.body["scope"] != c.scope || r.body["tier"] != c.tier || len(methods) == 0 {
			t.Errorf("%s %s without step-up = %d %s, want 403 step_up_required %s (%s)", c.method, c.path, r.code, r.raw, c.scope, c.tier)
		}
	}

	s.owner.must(200, "PUT", "/api/maintenance", map[string]any{"enabled": true, "reason": "incident"})
	if r := s.owner.call("PUT", "/api/maintenance", map[string]any{"enabled": false}); r.code != 403 || r.body["scope"] != "maintenance:off" {
		t.Fatalf("lifting maintenance without step-up = %d %s", r.code, r.raw)
	}
	// With a step-up (must confirms with the password and retries) the requests go through.
	s.owner.must(200, "PUT", "/api/maintenance", map[string]any{"enabled": false})
	s.owner.must(204, "PUT", "/api/agents/switches/codex", map[string]bool{"enabled": true})
	s.owner.must(201, "POST", "/api/network/profiles", map[string]string{"name": "Corp"})
	s.owner.must(201, "POST", "/api/invitations", map[string]string{"projectId": project, "role": "member"})
}
