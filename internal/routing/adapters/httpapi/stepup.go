package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
	"github.com/tr1gl1de/kindevai/internal/routing/app"
)

// KIN-452: turning a CLI on again for every project is how an emergency stop is lifted (the stored switch cannot tell
// a stop from a plain "off"), so it is dangerous and single use (agent_resume). Turning a CLI on in a project and
// changing or resetting a role's binding are policy-like changes of what agents run: a sensitive step-up of the
// autonomy family. Turning a CLI off and the emergency stop only narrow and never ask: the stop is a safety brake.

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// ResumeScope is the step-up scope of turning agent on again for every project (lifting an emergency stop).
func ResumeScope(agent string) string { return "agent_resume:" + stepupscope.Target(agent) }

// SwitchScope is the step-up scope of turning agent on in project projectID.
func SwitchScope(projectID, agent string) string {
	return "agent_switch:" + stepupscope.Target(projectID, agent)
}

// BindingScope is the step-up scope of setting or resetting role's binding in projectID (app.GlobalScope: System).
func BindingScope(projectID, role string) string {
	if projectID == app.GlobalScope {
		return "agent_binding:" + stepupscope.Target(role)
	}
	return "agent_binding:" + stepupscope.Target(projectID, role)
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
