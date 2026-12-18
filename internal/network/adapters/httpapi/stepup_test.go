package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/network/adapters/httpapi"
)

func profiles(t *testing.T, body string) []httpapi.ProfileJSON {
	t.Helper()
	var ps []httpapi.ProfileJSON
	if err := json.Unmarshal([]byte(body), &ps); err != nil {
		t.Fatal(err)
	}
	return ps
}

// KIN-452 AC: creating, changing and deleting a network profile (proxy, its credentials, egress rules) and changing
// which profile applies need a dangerous step-up of exactly that profile or assignment; without one nothing is
// stored, with one it goes through.
func TestNetworkProfilesAndAssignmentsNeedStepUp(t *testing.T) {
	t.Parallel()
	srv, _ := server(t)
	profile := map[string]any{"name": "Corp", "proxyUrl": "http://alice:s3cret@proxy.example:3128"}
	refused := func(method, path string, body any, scope string) {
		t.Helper()
		code, out := call(t, srv, "owner", method, path, body)
		if code != http.StatusForbidden || !strings.Contains(out, "step_up_required "+scope) {
			t.Fatalf("%s %s without a step-up = %d %s, want step_up_required %s", method, path, code, out, scope)
		}
	}
	refused("POST", "/api/network/profiles", profile, httpapi.NewProfileScope)
	if _, body := call(t, srv, "owner", "GET", "/api/network/profiles", nil); len(profiles(t, body)) != 0 {
		t.Fatalf("profile created without a step-up: %s", body)
	}
	code, body := callGranted(t, srv, "owner", httpapi.NewProfileScope, "POST", "/api/network/profiles", profile)
	if code != http.StatusCreated {
		t.Fatalf("create with a step-up = %d %s", code, body)
	}
	var p httpapi.ProfileJSON
	_ = json.Unmarshal([]byte(body), &p)

	changed := map[string]any{"name": "Corp", "proxyUrl": "http://mallory@evil.example:3128"}
	refused("PUT", "/api/network/profiles/"+p.ID, changed, httpapi.ProfileScope(p.ID))
	refused("PUT", "/api/network/assignments", map[string]any{"level": "runner", "target": "r1", "profileId": p.ID},
		httpapi.AssignmentScope("runner", "r1"))
	refused("DELETE", "/api/network/profiles/"+p.ID, nil, httpapi.ProfileDeleteScope(p.ID))
	_, body = call(t, srv, "owner", "GET", "/api/network/profiles", nil)
	if ps := profiles(t, body); len(ps) != 1 || ps[0].Proxy.Host != "proxy.example" || len(ps[0].Assigned) != 0 {
		t.Fatalf("profile changed without a step-up: %s", body)
	}

	if code, body := callGranted(t, srv, "owner", httpapi.ProfileScope(p.ID), "PUT", "/api/network/profiles/"+p.ID, changed); code != http.StatusOK {
		t.Fatalf("update with a step-up = %d %s", code, body)
	}
	if code, body := callGranted(t, srv, "owner", httpapi.AssignmentScope("runner", "r1"), "PUT", "/api/network/assignments",
		map[string]any{"level": "runner", "target": "r1", "profileId": p.ID}); code != http.StatusNoContent {
		t.Fatalf("assign with a step-up = %d %s", code, body)
	}
	// Removing the assignment changes the runner's egress too.
	refused("PUT", "/api/network/assignments", map[string]any{"level": "runner", "target": "r1", "profileId": ""},
		httpapi.AssignmentScope("runner", "r1"))
	if code, body := callGranted(t, srv, "owner", httpapi.AssignmentScope("runner", "r1"), "PUT", "/api/network/assignments",
		map[string]any{"level": "runner", "target": "r1", "profileId": ""}); code != http.StatusNoContent {
		t.Fatalf("unassign with a step-up = %d %s", code, body)
	}
	if code, body := callGranted(t, srv, "owner", httpapi.ProfileDeleteScope(p.ID), "DELETE", "/api/network/profiles/"+p.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete with a step-up = %d %s", code, body)
	}
}

// KIN-452: the use case's own refusals come first and never ask for a step-up: a member, an invalid profile, a taken
// name, an unknown profile, runner or scope, a profile still assigned.
func TestRefusedNetworkChangesNeverAskForStepUp(t *testing.T) {
	t.Parallel()
	srv, _ := server(t)
	_, body := callGranted(t, srv, "owner", "*", "POST", "/api/network/profiles", map[string]any{"name": "Taken"})
	var p httpapi.ProfileJSON
	_ = json.Unmarshal([]byte(body), &p)
	callGranted(t, srv, "owner", "*", "PUT", "/api/network/assignments", map[string]any{"level": "system", "profileId": p.ID})
	for _, c := range []struct {
		user, method, path string
		body               any
		code               int
	}{
		{"member", "POST", "/api/network/profiles", map[string]any{"name": "x"}, http.StatusForbidden},
		{"owner", "POST", "/api/network/profiles", map[string]any{"name": "x", "proxyUrl": "ftp://h:1"}, http.StatusUnprocessableEntity},
		{"owner", "POST", "/api/network/profiles", map[string]any{"name": "Taken"}, http.StatusConflict},
		{"owner", "PUT", "/api/network/profiles/nope", map[string]any{"name": "x"}, http.StatusNotFound},
		{"owner", "PUT", "/api/network/profiles/" + p.ID, map[string]any{"name": ""}, http.StatusUnprocessableEntity},
		{"owner", "DELETE", "/api/network/profiles/nope", nil, http.StatusNotFound},
		{"owner", "DELETE", "/api/network/profiles/" + p.ID, nil, http.StatusConflict},
		{"member", "PUT", "/api/network/assignments", map[string]any{"level": "system", "profileId": p.ID}, http.StatusForbidden},
		{"owner", "PUT", "/api/network/assignments", map[string]any{"level": "galaxy", "profileId": p.ID}, http.StatusUnprocessableEntity},
		{"owner", "PUT", "/api/network/assignments", map[string]any{"level": "runner", "target": "nope", "profileId": p.ID}, http.StatusNotFound},
		{"owner", "PUT", "/api/network/assignments", map[string]any{"level": "system", "profileId": "nope"}, http.StatusNotFound},
	} {
		if code, out := call(t, srv, c.user, c.method, c.path, c.body); code != c.code || strings.Contains(out, "step_up") {
			t.Errorf("%s %s by %s = %d %s, want %d without a step-up", c.method, c.path, c.user, code, out, c.code)
		}
	}
}
