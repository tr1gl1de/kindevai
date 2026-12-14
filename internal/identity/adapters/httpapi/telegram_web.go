package httpapi

import (
	"errors"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// TelegramWebLoginRequest is the body of POST /api/auth/telegram-web/login: the #tgAuthResult value that
// oauth.telegram.org returned to /login/telegram, unchanged.
type TelegramWebLoginRequest struct {
	TgAuthResult string `json:"tgAuthResult"`
}

// TelegramWebLinkRequest is the body of POST /api/telegram/link/web. Without a password the link is confirmed by
// the session's step-up grant for telegram:link (KIN-173).
type TelegramWebLinkRequest struct {
	TgAuthResult string `json:"tgAuthResult"`
	Password     string `json:"password,omitempty"`
}

// webLogin is Telegram Login on the website (public, rate limited per address). The session is an ordinary
// kd_session (SameSite=Strict), not the Mini App cookie.
func (h *TelegramHandler) webLogin(w http.ResponseWriter, r *http.Request) {
	lim := h.WebLimiter
	if lim == nil {
		lim = h.Limiter
	}
	client := httpx.ClientIP(r)
	if !lim.Allow(client) {
		h.logger().Warn("Telegram web sign-in rate limited", "client", client)
		rateLimited(w)
		return
	}
	var in TelegramWebLoginRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	token, u, err := h.Service.WebLogin(r.Context(), in.TgAuthResult, client)
	if err != nil {
		h.fail(w, err)
		return
	}
	// A new sign-in replaces the browser's previous session instead of leaving it valid.
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		if err := h.Service.RevokeSession(r.Context(), c.Value); err != nil {
			h.logger().Warn("revoking previous session", "err", err)
		}
	}
	//nolint:gosec // G124: Secure is set whenever the request is HTTPS; plain HTTP is the trusted-local profile.
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: httpx.ExternalHTTPS(r), MaxAge: int(domain.SessionMaxAge.Seconds()),
	})
	httpx.WriteJSON(w, http.StatusOK, LoginResult{User: view(u)})
}

// linkWeb links Telegram from the website with a Telegram Login result, confirmed with the account password or a
// step-up grant (403 step_up_required without one). Wrong passwords count against the account (guessing with a
// stolen session).
func (h *TelegramHandler) linkWeb(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.AccountLimiter != nil && !h.AccountLimiter.Peek(p.UserID) {
		h.logger().Warn("Telegram web link rate limited", "user", p.Login)
		rateLimited(w)
		return
	}
	var in TelegramWebLinkRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id, err := h.Service.LinkWeb(r.Context(), p, sessionHash(r), in.TgAuthResult, in.Password)
	if errors.Is(err, domain.ErrStepUpRequired) {
		if h.StepUp == nil {
			httpx.WriteError(w, http.StatusForbidden, "step_up_required", "confirm this action first")
			return
		}
		h.StepUp.WriteRequired(w, r, p, app.ScopeTelegramLink)
		return
	}
	if err != nil {
		if errors.Is(err, domain.ErrConfirmPasswordWrong) && h.AccountLimiter != nil {
			h.AccountLimiter.Allow(p.UserID)
		}
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, identityView(id))
}
