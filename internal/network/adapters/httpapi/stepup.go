package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// KIN-452: a network profile holds a proxy, its credentials and the egress rules of the runners it applies to, and an
// assignment decides where the agents' traffic goes: creating, changing or deleting a profile and changing an
// assignment are dangerous Owner actions, each behind a fresh single-use step-up of exactly that profile or scope.

// NewProfileScope is the step-up scope of creating a network profile.
const NewProfileScope = "network_profile:new"

// ProfileScope is the step-up scope of changing network profile id.
func ProfileScope(id string) string { return "network_profile:" + stepupscope.Target(id) }

// ProfileDeleteScope is the step-up scope of deleting network profile id.
func ProfileDeleteScope(id string) string { return "network_profile_delete:" + stepupscope.Target(id) }

// AssignmentScope is the step-up scope of changing which profile applies at level (system, runner, project, role)
// and target ("" for the system).
func AssignmentScope(level, target string) string {
	if target == "" {
		return "network_assignment:" + stepupscope.Target(level)
	}
	return "network_assignment:" + stepupscope.Target(level, target)
}

// confirm runs next after a fresh step-up for scope once check (the use case's own refusals) lets the request
// through, so a refusal never asks for or uses up a grant; without a step-up service it refuses (fail closed).
func (h *Handler) confirm(w http.ResponseWriter, r *http.Request, check error, scope string, next http.HandlerFunc) {
	switch {
	case check != nil:
		h.fail(w, check)
	case h.StepUp == nil:
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
	default:
		h.StepUp(func(*http.Request) string { return scope }, next).ServeHTTP(w, r)
	}
}
