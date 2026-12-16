package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// AccountsHandler serves account management (Owner) and the self-service password change.
type AccountsHandler struct {
	Service *app.AccountsService
	Limiter *ratelimit.Limiter // failed password-change attempts per account (successes are free)
	Logger  *slog.Logger
	// StepUp answers step_up_required when a passwordless account sets its first password (KIN-170); nil
	// answers a bare 403 (the service fails closed without its step-up consumer anyway).
	StepUp *StepUpHandler
}

// AccountView is an account as listed for the Owner (never the password hash).
type AccountView struct {
	UserView
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"createdAt"`
}

// CreateUserRequest is the body of POST /api/users.
type CreateUserRequest struct {
	Login string `json:"login"`
}

// TemporaryPasswordResult carries a server-generated password, shown to the Owner once.
type TemporaryPasswordResult struct {
	User              *AccountView `json:"user,omitempty"`
	TemporaryPassword string       `json:"temporaryPassword"`
}

// ChangePasswordRequest is the body of POST /api/auth/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// RemovePasswordRequest is the body of DELETE /api/auth/password (KIN-151).
type RemovePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
}

// Register mounts the routes.
func (h *AccountsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/password", h.changePassword)
	mux.HandleFunc("DELETE /api/auth/password", h.removePassword)
	mux.HandleFunc("GET /api/users", h.list)
	// KIN-441: creating, disabling, enabling an account and resetting its password need a fresh step-up.
	mux.HandleFunc("POST /api/users", h.createGuarded)
	mux.HandleFunc("POST /api/users/{id}/disable", h.guarded(UserDisableScope, h.checkAccount, h.setDisabled(true)))
	mux.HandleFunc("POST /api/users/{id}/enable", h.guarded(UserEnableScope, h.checkAccount, h.setDisabled(false)))
	mux.HandleFunc("POST /api/users/{id}/reset-password", h.guarded(UserPasswordResetScope, h.checkAccount, h.resetPassword))
}

func (h *AccountsHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func accountView(u domain.User) AccountView {
	return AccountView{UserView: view(u), Disabled: u.Disabled, CreatedAt: u.CreatedAt}
}

func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

func (h *AccountsHandler) fail(w http.ResponseWriter, err error, passwordField string) {
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "user_not_found", "user not found")
	case errors.Is(err, domain.ErrLoginTaken):
		httpx.WriteJSON(w, http.StatusConflict, httpx.ErrorBody{Error: "login_taken", Message: "login is already taken", Field: "login"})
	case errors.Is(err, domain.ErrInvalidCredentials):
		httpx.WriteJSON(w, http.StatusUnauthorized, httpx.ErrorBody{Error: "invalid_credentials", Message: "current password is wrong", Field: "currentPassword"})
	case errors.As(err, &ve):
		field := ve.Field
		if field == "password" && passwordField != "" {
			field = passwordField
		}
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: field})
	default:
		h.logger().Error("accounts API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func (h *AccountsHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !h.Limiter.Peek(p.UserID) {
		h.logger().Warn("password change rate limited", "user", p.Login)
		rateLimited(w)
		return
	}
	var in ChangePasswordRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	// The caller's session stays signed in; a passwordless account's step-up grant is bound to it too.
	err := h.Service.ChangePassword(r.Context(), p, in.CurrentPassword, in.NewPassword, sessionHash(r))
	switch {
	case errors.Is(err, domain.ErrStepUpRequired):
		h.Limiter.Allow(p.UserID) // each attempt without a grant costs an Argon2id hash
		if h.StepUp == nil {
			httpx.WriteError(w, http.StatusForbidden, "step_up_required", "confirm this action first")
			return
		}
		h.StepUp.WriteRequired(w, r, p, app.ScopeAccountPassword)
		return
	case errors.Is(err, domain.ErrPasswordAlreadySet):
		httpx.WriteError(w, http.StatusConflict, "password_already_set", "the account already has a password")
		return
	case err != nil:
		if errors.Is(err, domain.ErrInvalidCredentials) {
			h.Limiter.Allow(p.UserID) // only wrong current passwords count (guessing with a stolen session)
		}
		h.fail(w, err, "newPassword")
		return
	}
	h.logger().Info("password changed", "user", p.Login)
	w.WriteHeader(http.StatusNoContent)
}

// removePassword makes the account passwordless (KIN-151): the current password proves it is the user, and the
// sign-in guard keeps a passkey or a linked Telegram account. Wrong passwords count against the same limiter as
// password changes.
func (h *AccountsHandler) removePassword(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !h.Limiter.Peek(p.UserID) {
		h.logger().Warn("password removal rate limited", "user", p.Login)
		rateLimited(w)
		return
	}
	var in RemovePasswordRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	err := h.Service.RemovePassword(r.Context(), p, in.CurrentPassword, sessionHash(r))
	switch {
	case errors.Is(err, domain.ErrLastSignInMethod):
		httpx.WriteError(w, http.StatusConflict, "last_sign_in_method", "this is the account's last way to sign in")
		return
	case errors.Is(err, domain.ErrPasskeyOnlyNeedsTwo): // KIN-443
		httpx.WriteError(w, http.StatusConflict, "passkey_only_needs_two", "passkey-only sign-in needs at least two passkeys: add another passkey or keep the password")
		return
	case errors.Is(err, domain.ErrPasswordNotSet):
		httpx.WriteError(w, http.StatusConflict, "password_not_set", "the account has no password")
		return
	case err != nil:
		if errors.Is(err, domain.ErrInvalidCredentials) {
			h.Limiter.Allow(p.UserID)
		}
		h.fail(w, err, "")
		return
	}
	h.logger().Info("password removed", "user", p.Login)
	w.WriteHeader(http.StatusNoContent)
}

func (h *AccountsHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	users, err := h.Service.ListUsers(r.Context(), p)
	if err != nil {
		h.fail(w, err, "")
		return
	}
	out := make([]AccountView, 0, len(users))
	for _, u := range users {
		out = append(out, accountView(u))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// createGuarded decodes the new account, refuses an invalid or taken login, then creates it after a fresh step-up
// (KIN-441).
func (h *AccountsHandler) createGuarded(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in CreateUserRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	h.guarded(func(*http.Request) string { return UserCreateScope },
		func(r *http.Request, p auth.Principal) error {
			return h.Service.CheckCreateUser(r.Context(), p, in.Login)
		},
		func(w http.ResponseWriter, r *http.Request) { h.create(w, r, p, in) })(w, r)
}

func (h *AccountsHandler) create(w http.ResponseWriter, r *http.Request, p auth.Principal, in CreateUserRequest) {
	u, temp, err := h.Service.CreateUser(r.Context(), p, in.Login)
	if err != nil {
		h.fail(w, err, "")
		return
	}
	h.logger().Info("account created", "login", string(u.Login), "by", p.Login)
	v := accountView(u)
	httpx.WriteJSON(w, http.StatusCreated, TemporaryPasswordResult{User: &v, TemporaryPassword: temp})
}

func (h *AccountsHandler) setDisabled(disabled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if err := h.Service.SetDisabled(r.Context(), p, r.PathValue("id"), disabled); err != nil {
			h.fail(w, err, "")
			return
		}
		h.logger().Info("account status changed", "user", r.PathValue("id"), "disabled", disabled, "by", p.Login)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *AccountsHandler) resetPassword(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	temp, err := h.Service.ResetPassword(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err, "")
		return
	}
	h.logger().Info("password reset", "user", r.PathValue("id"), "by", p.Login)
	httpx.WriteJSON(w, http.StatusOK, TemporaryPasswordResult{TemporaryPassword: temp})
}
