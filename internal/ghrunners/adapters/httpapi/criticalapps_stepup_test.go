package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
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
