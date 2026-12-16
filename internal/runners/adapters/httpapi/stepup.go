package httpapi

import (
	"context"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// KIN-441: enrolment tokens and runner revocation are dangerous Owner actions; each needs a fresh, single-use step-up.

// EnrollmentTokenScope is the step-up scope of creating a runner enrolment token.
const EnrollmentTokenScope = "enrollment_token:create"

// EnrollmentTokenRevokeScope is the step-up scope of revoking enrolment token id.
func EnrollmentTokenRevokeScope(id string) string {
	return "enrollment_token_revoke:" + stepupscope.Target(id)
}

// RevokeScope is the step-up scope of revoking runner id.
func RevokeScope(id string) string { return "runner_revoke:" + stepupscope.Target(id) }

// ApproveScope is the step-up scope of approving runner id for projects.
func ApproveScope(id string) string { return "runner_approve:" + stepupscope.Target(id) }

// ProjectsScope is the step-up scope of changing the projects of runner id.
func ProjectsScope(id string) string { return "runner_projects:" + stepupscope.Target(id) }

// guarded runs next after a fresh step-up for scope, once check (the use case's own refusals: not the Owner, an
// unknown or unchangeable target) lets the request through, so a refusal never uses up a grant; without a step-up
// service every call is refused (fail closed).
func (h *Handler) guarded(scope func(*http.Request) string, check func(context.Context, auth.Principal, string) error,
	next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if err := check(r.Context(), p, r.PathValue("id")); err != nil {
			h.fail(w, err)
			return
		}
		h.confirm(w, r, scope(r), next)
	}
}

// confirm runs next after a fresh step-up for scope; without a step-up service it refuses.
func (h *Handler) confirm(w http.ResponseWriter, r *http.Request, scope string, next http.HandlerFunc) {
	if h.StepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return scope }, next).ServeHTTP(w, r)
}
