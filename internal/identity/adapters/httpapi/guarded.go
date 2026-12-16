package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-441: account changes and a new Telegram bot token are dangerous Owner actions, each behind a fresh step-up.

const (
	// UserCreateScope is the step-up scope of creating an account.
	UserCreateScope = "user_create:new"
	// TelegramBotScope is the step-up scope of storing a new Telegram bot token.
	TelegramBotScope = "integration_secret:telegram"
)

// UserDisableScope is the step-up scope of disabling the account in the request path.
func UserDisableScope(r *http.Request) string { return "user_disable:" + r.PathValue("id") }

// UserEnableScope is the step-up scope of enabling the account in the request path again.
func UserEnableScope(r *http.Request) string { return "user_enable:" + r.PathValue("id") }

// UserPasswordResetScope is the step-up scope of resetting the password of the account in the request path.
func UserPasswordResetScope(r *http.Request) string {
	return "user_password_reset:" + r.PathValue("id")
}

func writeStepUpUnavailable(w http.ResponseWriter) {
	httpx.WriteJSON(w, http.StatusForbidden, StepUpRequiredBody{ErrorBody: httpx.ErrorBody{Error: "step_up_required",
		Message: "step-up confirmation is not available"}})
}

// guarded runs next after a fresh step-up for scope. Anyone but the Owner, or an unknown account in the path, is
// refused first without a step-up; without a step-up handler every call is refused (fail closed).
func (h *AccountsHandler) guarded(scope func(*http.Request) string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		err := app.CheckOwner(p)
		if id := r.PathValue("id"); err == nil && id != "" {
			err = h.Service.CheckAccountChange(r.Context(), p, id)
		}
		if err != nil {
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
