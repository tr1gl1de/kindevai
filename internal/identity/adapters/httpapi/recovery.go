package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// RecoveryHandler serves the public Owner recovery endpoints (KIN-149). The token comes from the link printed by
// `ai-platform recover-owner` and travels only in JSON bodies, never in URLs.
type RecoveryHandler struct {
	Service *app.RecoveryService
	Limiter *ratelimit.Limiter // preview/complete attempts per client address
	Logger  *slog.Logger
}

// RecoveryTokenRequest is the body of POST /api/auth/recover/preview.
type RecoveryTokenRequest struct {
	Token string `json:"token"`
}

// RecoverRequest is the body of POST /api/auth/recover.
type RecoverRequest struct {
	Token          string `json:"token"`
	Password       string `json:"password"`
	// KeepPasskeys and KeepTelegram keep those sign-in methods; absent or false removes them (KIN-196).
	KeepPasskeys bool `json:"keepPasskeys"`
	KeepTelegram bool `json:"keepTelegram"`
}

// RecoveryTelegramView is the Telegram account linked to the Owner, as the recovery page shows it.
type RecoveryTelegramView struct {
	ID       int64     `json:"id"`
	Username string    `json:"username,omitempty"`
	LinkedAt time.Time `json:"linkedAt"`
}

// PasskeyView is a passkey as the recovery page lists it.
type PasskeyView struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// RecoveryPreviewView is what the link holder sees before choosing the new password.
type RecoveryPreviewView struct {
	Login     string        `json:"login"`
	ExpiresAt time.Time     `json:"expiresAt"`
	Passkeys  []PasskeyView `json:"passkeys"`
	// Telegram is the linked Telegram account (null without one).
	Telegram *RecoveryTelegramView `json:"telegram"`
}

// Register mounts the routes (public, see publicAPI).
func (h *RecoveryHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/recover/preview", h.preview)
	mux.HandleFunc("POST /api/auth/recover", h.complete)
}

func (h *RecoveryHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func (h *RecoveryHandler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	gone := func(code, msg string) { httpx.WriteError(w, http.StatusGone, code, msg) }
	switch {
	case errors.Is(err, domain.ErrRecoveryInvalid):
		httpx.WriteError(w, http.StatusNotFound, "recovery_invalid", "invalid recovery link")
	case errors.Is(err, domain.ErrRecoveryUsed):
		gone("recovery_used", "recovery link already used")
	case errors.Is(err, domain.ErrRecoveryRevoked):
		gone("recovery_revoked", "a newer recovery link replaced this one")
	case errors.Is(err, domain.ErrRecoveryExpired):
		gone("recovery_expired", "recovery link expired")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("owner recovery API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func (h *RecoveryHandler) limited(w http.ResponseWriter, r *http.Request) bool {
	client := httpx.ClientIP(r)
	if h.Limiter.Allow(client) {
		return false
	}
	h.logger().Warn("owner recovery attempts rate limited", "client", client)
	rateLimited(w)
	return true
}

func (h *RecoveryHandler) preview(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r) {
		return
	}
	var in RecoveryTokenRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, err := h.Service.Preview(r.Context(), in.Token)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := RecoveryPreviewView{Login: string(p.Login), ExpiresAt: p.ExpiresAt, Passkeys: make([]PasskeyView, 0, len(p.Passkeys))}
	for _, k := range p.Passkeys {
		out.Passkeys = append(out.Passkeys, PasskeyView{ID: k.ID, Name: k.Name, CreatedAt: k.CreatedAt})
	}
	if tg := p.Telegram; tg != nil {
		out.Telegram = &RecoveryTelegramView{ID: tg.TelegramID, Username: tg.Username, LinkedAt: tg.LinkedAt}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, out)
}

// complete sets the new password and signs the Owner in with a fresh session, so they can add other sign-in
// methods (passkey, Telegram) right away.
func (h *RecoveryHandler) complete(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r) {
		return
	}
	var in RecoverRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	token, u, err := h.Service.Complete(r.Context(), in.Token, in.Password,
		app.RecoveryOptions{KeepPasskeys: in.KeepPasskeys, KeepTelegram: in.KeepTelegram}, httpx.ClientIP(r))
	if err != nil {
		h.fail(w, err)
		return
	}
	h.logger().Warn("owner access recovered", "login", string(u.Login), "client", httpx.ClientIP(r))
	//nolint:gosec // G124: Secure is set whenever the request is HTTPS; plain HTTP is the trusted-local profile.
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: httpx.ExternalHTTPS(r), MaxAge: int(domain.SessionMaxAge.Seconds()),
	})
	httpx.WriteJSON(w, http.StatusOK, LoginResult{User: view(u)})
}
