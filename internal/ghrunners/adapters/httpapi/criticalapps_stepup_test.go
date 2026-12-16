package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-452 AC: marking a machine as hosting critical applications protects it and never asks; clearing the mark lets
// host-socket runners onto it, so it needs a dangerous step-up of that machine — without one the mark stays, with one
// it is cleared. A member or an unknown machine is refused before any prompt.
func TestClearingCriticalAppsNeedsStepUp(t *testing.T) {
	t.Parallel()
	srv, su := setup(t)
	const path = "/api/runners/nodea/critical-apps"
	if code, out := do(t, srv, "PUT", path, `{"criticalApps":true}`, false); code != http.StatusOK || out["criticalApps"] != true {
		t.Fatalf("marking without a step-up: %d %v", code, out)
	}
	if code, out := do(t, srv, "PUT", path, `{"criticalApps":false}`, false); code != http.StatusForbidden || out["error"] != "step_up_required" {
		t.Fatalf("clearing without a step-up: %d %v", code, out)
	}
	if _, out := do(t, srv, "GET", "/api/runners/nodea/docker-modes", "", false); out["criticalApps"] != true {
		t.Fatalf("mark cleared without a step-up: %v", out)
	}
	su.granted[httpapi.CriticalAppsScope("nodea")] = true
	if code, out := do(t, srv, "PUT", "/api/runners/nope/critical-apps", `{"criticalApps":false}`, false); code != http.StatusNotFound {
		t.Fatalf("unknown machine: %d %v", code, out)
	}
	if code, out := do(t, srv, "PUT", path, `{"criticalApps":false}`, true); code != http.StatusForbidden || out["error"] == "step_up_required" {
		t.Fatalf("member: %d %v", code, out)
	}
	if code, out := do(t, srv, "PUT", path, `{"criticalApps":false}`, false); code != http.StatusOK || out["criticalApps"] != false {
		t.Fatalf("clearing with a step-up: %d %v", code, out)
	}
	if _, err := identity.NewStepUpScope(httpapi.CriticalAppsScope("nodea")); err != nil {
		t.Fatal(err)
	}
}

// KIN-452 review: clearing the mark asks only while it is set; an unmarked machine answers false without a step-up.
func TestClearingAnUnsetCriticalAppsMarkNeedsNoStepUp(t *testing.T) {
	t.Parallel()
	srv, _ := setup(t)
	if code, out := do(t, srv, "PUT", "/api/runners/nodea/critical-apps", `{"criticalApps":false}`, false); code != http.StatusOK || out["criticalApps"] != false {
		t.Fatalf("unset mark answered false: %d %v", code, out)
	}
}

// KIN-452 review: a resource policy that weakens the machine's protection needs a sensitive step-up
// (ghrunners_policy); tightening it does not. Validation comes first.
func TestWeakeningTheResourcePolicyNeedsStepUp(t *testing.T) {
	t.Parallel()
	srv, su := setup(t)
	put := func(mut func(*protocol.ResourcePolicy)) (int, map[string]any) {
		p := app.DefaultPolicy()
		mut(&p)
		b, _ := json.Marshal(map[string]any{"policy": p})
		return do(t, srv, "PUT", "/api/runners/nodea/resource-policy", string(b), false)
	}
	if code, out := put(func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 70 }); code != http.StatusOK {
		t.Fatalf("tightening: %d %v", code, out)
	}
	if code, out := put(func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 95 }); code != http.StatusForbidden || out["error"] != "step_up_required" {
		t.Fatalf("weakening without a step-up: %d %v", code, out)
	}
	if _, out := do(t, srv, "GET", "/api/runners/nodea/resource-policy", "", false); out["policy"].(map[string]any)["suspend"].(map[string]any)["cpuAbovePercent"] != float64(70) {
		t.Fatalf("policy changed without a step-up: %v", out)
	}
	if code, out := put(func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 500 }); code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid policy: %d %v", code, out)
	}
	su.granted[httpapi.PolicyScope("nodea")] = true
	if code, out := put(func(p *protocol.ResourcePolicy) { p.Suspend.CPUAbovePercent = 95 }); code != http.StatusOK {
		t.Fatalf("weakening with a step-up: %d %v", code, out)
	}
	if _, err := identity.NewStepUpScope(httpapi.PolicyScope("nodea")); err != nil {
		t.Fatal(err)
	}
}
