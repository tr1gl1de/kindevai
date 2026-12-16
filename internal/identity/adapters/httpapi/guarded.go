package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

// KIN-441: account changes and a new Telegram bot token are dangerous Owner actions, each behind a fresh step-up.

const (
	// UserCreateScope is the step-up scope of creating an account.
	UserCreateScope = "user_create:new"
	// TelegramBotScope is the step-up scope of storing a new Telegram bot token.
	TelegramBotScope = "integration_secret:telegram"
	// TelegramUnlinkScope is the step-up scope of unlinking Telegram from one's own account (KIN-452): it removes a
	// sign-in method, the Telegram confirmations and the alerts sent there.
	TelegramUnlinkScope = "telegram:unlink"
)

// InvitationCreateScope is the step-up scope of creating an invitation to project projectID (KIN-451/452): an
// invitation hands out a new account with a project role.
func InvitationCreateScope(projectID string) string {
	return "invitation_create:" + stepupscope.Target(projectID)
}

// InvitationRevokeScope is the step-up scope of revoking invitation id.
func InvitationRevokeScope(id string) string { return "invitation_revoke:" + stepupscope.Target(id) }

// UserDisableScope is the step-up scope of disabling the account in the request path.
func UserDisableScope(r *http.Request) string {
	return "user_disable:" + stepupscope.Target(r.PathValue("id"))
}

// UserEnableScope is the step-up scope of enabling the account in the request path again.
func UserEnableScope(r *http.Request) string {
	return "user_enable:" + stepupscope.Target(r.PathValue("id"))
}

// UserPasswordResetScope is the step-up scope of resetting the password of the account in the request path.
func UserPasswordResetScope(r *http.Request) string {
	return "user_password_reset:" + stepupscope.Target(r.PathValue("id"))
}

// checkAccount refuses a change of the account in the path before a step-up: not the Owner, an unknown account.
func (h *AccountsHandler) checkAccount(r *http.Request, p auth.Principal) error {
	return h.Service.CheckAccountChange(r.Context(), p, r.PathValue("id"))
}

func writeStepUpUnavailable(w http.ResponseWriter) {
	httpx.WriteJSON(w, http.StatusForbidden, StepUpRequiredBody{ErrorBody: httpx.ErrorBody{Error: "step_up_required",
		Message: "step-up confirmation is not available"}})
}

// guarded runs next after a fresh step-up for scope once check (the use case's own refusals) lets the request
// through, so a refusal never uses up a grant; without a step-up handler every call is refused (fail closed).
func (h *AccountsHandler) guarded(scope func(*http.Request) string, check func(*http.Request, auth.Principal) error,
	next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if err := check(r, p); err != nil {
			h.fail(w, err, "")
			return
		}
		if h.StepUp == nil {
			writeStepUpUnavailable(w)
			return
		}
		h.StepUp.RequireStepUp(scope, next).ServeHTTP(w, r)
	}
}
