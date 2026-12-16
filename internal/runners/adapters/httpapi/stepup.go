package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-441: enrolment tokens and runner revocation are dangerous Owner actions; each needs a fresh, single-use step-up.

// EnrollmentTokenScope is the step-up scope of creating a runner enrolment token.
const EnrollmentTokenScope = "enrollment_token:create"

// EnrollmentTokenRevokeScope is the step-up scope of revoking enrolment token id.
func EnrollmentTokenRevokeScope(id string) string { return "enrollment_token_revoke:" + id }

// RevokeScope is the step-up scope of revoking runner id.
func RevokeScope(id string) string { return "runner_revoke:" + id }

// guarded runs next after a fresh step-up for scope. Anyone but the Owner is refused first, without a step-up, and
// without a step-up service every call is refused (fail closed).
func (h *Handler) guarded(scope func(*http.Request) string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if err := h.Service.CheckOwner(p); err != nil {
			h.fail(w, err)
			return
		}
		if h.StepUp == nil {
			httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
			return
		}
		h.StepUp(scope, next).ServeHTTP(w, r)
	}
}
