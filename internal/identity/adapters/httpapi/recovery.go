package httpapi

import (
	"encoding/json"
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
	Limiter *ratelimit.Limiter // preview/complete attempts per client address (passkey enrolment included)
	Logger  *slog.Logger
	// RP is the passkey relying party (from --public-url only) for enrolling a passkey on recovery (KIN-443).
	RP domain.RelyingPartyConfig
}

// RecoverPasskeyBeginRequest is the body of POST /api/auth/recover/passkey/begin (KIN-443).
type RecoverPasskeyBeginRequest struct {
	Token        string `json:"token"`
	KeepPasskeys bool   `json:"keepPasskeys"`
}

// RecoverPasskeyFinishRequest is the body of POST /api/auth/recover/passkey/finish: the recovery choices plus the
// registration result (Credential is the PublicKeyCredential JSON from the browser).
type RecoverPasskeyFinishRequest struct {
	Token        string          `json:"token"`
	ChallengeID  string          `json:"challengeId"`
	Name         string          `json:"name"`
	Credential   json.RawMessage `json:"credential"`
	KeepPasskeys bool            `json:"keepPasskeys"`
	KeepTelegram bool            `json:"keepTelegram"`
}

// RecoveryTokenRequest is the body of POST /api/auth/recover/preview.
type RecoveryTokenRequest struct {
	Token string `json:"token"`
}

// RecoverRequest is the body of POST /api/auth/recover.
type RecoverRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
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
	// HasPassword: the Owner has a password (a passkey recovery clears it). PasskeyEnrolment: the Owner may enrol a
	// new passkey instead of setting a password (wired, and passkeys work at this address) (KIN-443).
	HasPassword      bool `json:"hasPassword"`
	PasskeyEnrolment bool `json:"passkeyEnrolment"`
}

// Register mounts the routes (public, see publicAPI).
func (h *RecoveryHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/recover/preview", h.preview)
	mux.HandleFunc("POST /api/auth/recover", h.complete)
	mux.HandleFunc("POST /api/auth/recover/passkey/begin", h.passkeyBegin)
	mux.HandleFunc("POST /api/auth/recover/passkey/finish", h.passkeyFinish)
}

func (h *RecoveryHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func (h *RecoveryHandler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	var ue *domain.PasskeysUnavailableError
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
	case errors.Is(err, domain.ErrRecoveryChoiceChanged): // KIN-443
		httpx.WriteError(w, http.StatusConflict, "recovery_choice_changed", "the choices changed since the passkey registration started; start again")
	case errors.As(err, &ue):
		httpx.WriteJSON(w, http.StatusConflict, unavailableBody{Error: "passkeys_unavailable",
			Message: "passkeys are not available at this address", Reason: ue.Reason})
	case errors.Is(err, domain.ErrPasskeyLimit):
		httpx.WriteError(w, http.StatusConflict, "passkey_limit", "at most 10 passkeys per account")
	case errors.Is(err, domain.ErrPasskeyExists):
		httpx.WriteError(w, http.StatusConflict, "passkey_exists", "this passkey is already registered")
	case errors.Is(err, domain.ErrChallengeInvalid):
		httpx.WriteError(w, http.StatusBadRequest, "challenge_invalid", "registration expired or already used; start again")
	case errors.Is(err, domain.ErrPasskeyInvalid):
		httpx.WriteError(w, http.StatusBadRequest, "passkey_invalid", "the authenticator response could not be verified")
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
	out.HasPassword = p.HasPassword
	if _, rpErr := h.relyingParty(r); rpErr == nil && h.Service.CanEnrolPasskey() {
		out.PasskeyEnrolment = true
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
	h.signedIn(w, r, token, u, "password")
}

// signedIn answers a completed recovery: the new session cookie and the user.
func (h *RecoveryHandler) signedIn(w http.ResponseWriter, r *http.Request, token string, u domain.User, method string) {
	h.logger().Warn("owner access recovered", "login", string(u.Login), "client", httpx.ClientIP(r), "method", method)
	//nolint:gosec // G124: Secure is set whenever the request is HTTPS; plain HTTP is the trusted-local profile.
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: httpx.ExternalHTTPS(r), MaxAge: int(domain.SessionMaxAge.Seconds()),
	})
	httpx.WriteJSON(w, http.StatusOK, LoginResult{User: view(u)})
}

// relyingParty is the passkey RP for this request, as for the signed-in passkey endpoints.
func (h *RecoveryHandler) relyingParty(r *http.Request) (domain.RelyingParty, error) {
	return h.RP.For(r.Host, loopbackPeer(r))
}

// passkeyBegin starts enrolling a new passkey for a passwordless Owner on the recovery page (KIN-443). The link
// is checked, not spent: it is spent by passkeyFinish.
func (h *RecoveryHandler) passkeyBegin(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r) {
		return
	}
	var in RecoverPasskeyBeginRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	reg, err := h.Service.BeginPasskey(r.Context(), rp, in.Token, in.KeepPasskeys)
	if err != nil {
		h.fail(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, RegisterBeginResponse{ChallengeID: reg.ChallengeID, Options: reg.Options})
}

// passkeyFinish verifies the new passkey, spends the link like complete and signs the Owner in (KIN-443).
func (h *RecoveryHandler) passkeyFinish(w http.ResponseWriter, r *http.Request) {
	if h.limited(w, r) {
		return
	}
	var in RecoverPasskeyFinishRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	token, u, err := h.Service.CompleteWithPasskey(r.Context(), rp, in.Token, in.ChallengeID, in.Name, in.Credential,
		app.RecoveryOptions{KeepPasskeys: in.KeepPasskeys, KeepTelegram: in.KeepTelegram}, httpx.ClientIP(r))
	if err != nil {
		h.fail(w, err)
		return
	}
	h.signedIn(w, r, token, u, "passkey")
}
