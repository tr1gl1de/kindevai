package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// PasskeysHandler serves passkey registration and management for the signed-in user (KIN-147) and passwordless
// sign-in with a passkey (KIN-150).
type PasskeysHandler struct {
	Service *app.PasskeyService
	// RP comes only from --public-url (domain.NewRelyingParty); request headers never choose the RP ID.
	RP      domain.RelyingPartyConfig
	Limiter *ratelimit.Limiter // wrong re-entered passwords per user
	// LoginLimiter is the per-address sign-in limiter shared with POST /api/auth/login (AuthHandler.IPLimiter):
	// every login/begin and every failed login/finish counts.
	LoginLimiter *ratelimit.Limiter
	// StepUp answers step_up_required (with the caller's methods) when a Mini App session removes a passkey
	// without a grant (KIN-177); nil answers a plain 403.
	StepUp *StepUpHandler
	Logger *slog.Logger
}

// OwnPasskeyView is one passkey in API responses; no key material.
type OwnPasskeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	AAGUID     string     `json:"aaguid,omitempty"`
	Transports []string   `json:"transports"`
	BackedUp   bool       `json:"backedUp"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	// SuspectedClone: sign-in saw a signature counter that did not advance; this passkey no longer signs in.
	SuspectedClone bool `json:"suspectedClone"`
}

// PasskeyList is the response of GET /api/auth/passkeys. Available/UnavailableReason say whether this page may
// register passkeys (the list is shown either way).
type PasskeyList struct {
	Passkeys          []OwnPasskeyView `json:"passkeys"`
	Max               int              `json:"max"`
	Available         bool             `json:"available"`
	UnavailableReason string           `json:"unavailableReason,omitempty"`
}

// RegisterBeginRequest is the body of POST /api/auth/passkeys/register/begin. Password is optional: without it the
// session must have signed in within the last 10 minutes (accounts may have no password).
type RegisterBeginRequest struct {
	Password string `json:"password"`
}

// RegisterBeginResponse carries the opaque challenge id and the options for navigator.credentials.create().
type RegisterBeginResponse struct {
	ChallengeID string          `json:"challengeId"`
	Options     json.RawMessage `json:"options"`
}

// RegisterFinishRequest is the body of POST /api/auth/passkeys/register/finish; Credential is the
// PublicKeyCredential JSON (toJSON()) from the browser.
type RegisterFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Name        string          `json:"name"`
	Credential  json.RawMessage `json:"credential"`
}

// LoginBeginResponse carries the opaque challenge id and the options for navigator.credentials.get() (the same for
// the "Sign in with a passkey" button and for conditional mediation, the login field's autofill).
type LoginBeginResponse struct {
	ChallengeID string          `json:"challengeId"`
	Options     json.RawMessage `json:"options"`
}

// LoginFinishRequest is the body of POST /api/auth/passkeys/login/finish; Credential is the PublicKeyCredential
// JSON (toJSON()) from navigator.credentials.get().
type LoginFinishRequest struct {
	ChallengeID string          `json:"challengeId"`
	Credential  json.RawMessage `json:"credential"`
}

// RenamePasskeyRequest is the body of PATCH /api/auth/passkeys/{id}.
type RenamePasskeyRequest struct {
	Name string `json:"name"`
}

type unavailableBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
}

// Register mounts the routes.
func (h *PasskeysHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/passkeys", h.list)
	mux.HandleFunc("POST /api/auth/passkeys/register/begin", h.begin)
	mux.HandleFunc("POST /api/auth/passkeys/register/finish", h.finish)
	mux.HandleFunc("PATCH /api/auth/passkeys/{id}", h.rename)
	mux.HandleFunc("DELETE /api/auth/passkeys/{id}", h.revoke)
	mux.HandleFunc("POST /api/auth/passkeys/login/begin", h.loginBegin)
	mux.HandleFunc("POST /api/auth/passkeys/login/finish", h.loginFinish)
}

// Available reports whether passkeys may be used on the page that sent r (GET /api/auth/methods).
func (h *PasskeysHandler) Available(r *http.Request) bool {
	_, err := h.relyingParty(r)
	return err == nil
}

func (h *PasskeysHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

// relyingParty is the RP for this request: the configured one, or http://localhost reached directly from this
// host when there is no public URL.
func (h *PasskeysHandler) relyingParty(r *http.Request) (domain.RelyingParty, error) {
	return h.RP.For(r.Host, loopbackPeer(r))
}

// loopbackPeer reports whether the browser itself is on this host: the TCP peer is loopback and so is the client
// address after trusted-proxy resolution (a proxy on this host forwarding a remote client does not count).
func loopbackPeer(r *http.Request) bool {
	client, err := netip.ParseAddr(httpx.ClientIP(r)) // the forwarded client when a trusted proxy rewrote it
	return err == nil && client.Unmap().IsLoopback() && httpx.Peer(r).Unmap().IsLoopback()
}

func ownPasskeyView(p domain.Passkey) OwnPasskeyView {
	v := OwnPasskeyView{ID: p.ID, Name: string(p.Name), AAGUID: p.AAGUIDString(), Transports: p.Transports,
		BackedUp: p.BackupState, CreatedAt: p.CreatedAt, SuspectedClone: !p.SuspectedCloneAt.IsZero()}
	if v.Transports == nil {
		v.Transports = []string{}
	}
	if !p.LastUsedAt.IsZero() {
		t := p.LastUsedAt
		v.LastUsedAt = &t
	}
	return v
}

func (h *PasskeysHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	keys, err := h.Service.List(r.Context(), p.UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := PasskeyList{Passkeys: make([]OwnPasskeyView, 0, len(keys)), Max: domain.MaxPasskeysPerUser, Available: true}
	for _, k := range keys {
		out.Passkeys = append(out.Passkeys, ownPasskeyView(k))
	}
	var ue *domain.PasskeysUnavailableError
	if _, err := h.relyingParty(r); errors.As(err, &ue) {
		out.Available, out.UnavailableReason = false, ue.Reason
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *PasskeysHandler) begin(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in RegisterBeginRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	// Only wrong re-entered passwords count against the user, so legitimate retries never lock them out.
	if !h.Limiter.Peek(p.UserID) {
		h.logger().Warn("passkey registration rate limited", "user", p.UserID)
		rateLimited(w)
		return
	}
	reg, err := h.Service.BeginRegistration(r.Context(), rp, p.UserID, sessionHash(r), in.Password)
	if errors.Is(err, domain.ErrReauthFailed) {
		h.Limiter.Allow(p.UserID)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RegisterBeginResponse{ChallengeID: reg.ChallengeID, Options: reg.Options})
}

func (h *PasskeysHandler) finish(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in RegisterFinishRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	pk, err := h.Service.FinishRegistration(r.Context(), rp, p.UserID, sessionHash(r), in.ChallengeID, in.Name, in.Credential)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, ownPasskeyView(pk))
}

// loginBegin starts a passwordless sign-in (public). Every call counts against the client address, shared with
// password sign-in, which also bounds the sign-in challenges one address can create.
func (h *PasskeysHandler) loginBegin(w http.ResponseWriter, r *http.Request) {
	client := httpx.ClientIP(r)
	if !h.LoginLimiter.Allow(client) {
		h.logger().Warn("passkey sign-in rate limited", "client", client)
		rateLimited(w)
		return
	}
	var in struct{}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	si, err := h.Service.BeginLogin(r.Context(), rp)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, LoginBeginResponse{ChallengeID: si.ChallengeID, Options: si.Options})
}

// loginFinish completes a passwordless sign-in (public). Failures count against the client address and all look
// alike: 401 passkey_invalid. Success opens an ordinary kd_session (SameSite=Strict) replacing the browser's
// previous one.
func (h *PasskeysHandler) loginFinish(w http.ResponseWriter, r *http.Request) {
	client := httpx.ClientIP(r)
	if !h.LoginLimiter.Peek(client) {
		h.logger().Warn("passkey sign-in rate limited", "client", client)
		rateLimited(w)
		return
	}
	var in LoginFinishRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rp, err := h.relyingParty(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	token, u, err := h.Service.FinishLogin(r.Context(), rp, in.ChallengeID, in.Credential, client)
	if errors.Is(err, domain.ErrPasskeyInvalid) {
		h.LoginLimiter.Allow(client)
		h.logger().Warn("failed passkey sign-in", "client", client)
		httpx.WriteError(w, http.StatusUnauthorized, "passkey_invalid", "the passkey could not be verified")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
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

func (h *PasskeysHandler) rename(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in RenamePasskeyRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	pk, err := h.Service.Rename(r.Context(), p.UserID, r.PathValue("id"), in.Name)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ownPasskeyView(pk))
}

func (h *PasskeysHandler) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	err := h.Service.Revoke(r.Context(), p.UserID, sessionHash(r), r.PathValue("id"))
	switch {
	case errors.Is(err, domain.ErrStepUpRequired): // a Mini App session confirms the removal first (KIN-177)
		if h.StepUp == nil {
			httpx.WriteJSON(w, http.StatusForbidden, StepUpRequiredBody{ErrorBody: httpx.ErrorBody{Error: "step_up_required",
				Message: "confirm this action first"}, Scope: app.ScopePasskeyRevoke,
				Tier: tierOf(app.ScopePasskeyRevoke), Family: familyOf(app.ScopePasskeyRevoke)})
			return
		}
		h.StepUp.WriteRequired(w, r, p, app.ScopePasskeyRevoke)
		return
	case err != nil:
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *PasskeysHandler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	var ue *domain.PasskeysUnavailableError
	switch {
	case errors.As(err, &ue):
		httpx.WriteJSON(w, http.StatusConflict, unavailableBody{Error: "passkeys_unavailable",
			Message: "passkeys are not available at this address", Reason: ue.Reason})
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "passkey_not_found", "passkey not found")
	case errors.Is(err, domain.ErrPasskeyLimit):
		httpx.WriteError(w, http.StatusConflict, "passkey_limit", "at most 10 passkeys per account")
	case errors.Is(err, domain.ErrPasskeyExists):
		httpx.WriteError(w, http.StatusConflict, "passkey_exists", "this passkey is already registered")
	case errors.Is(err, domain.ErrChallengeInvalid):
		httpx.WriteError(w, http.StatusBadRequest, "challenge_invalid", "registration expired or already used; start again")
	case errors.Is(err, domain.ErrPasskeyInvalid):
		httpx.WriteError(w, http.StatusBadRequest, "passkey_invalid", "the authenticator response could not be verified")
	case errors.Is(err, domain.ErrReauthRequired):
		// scope lets the UI offer step-up confirmation instead (KIN-171).
		httpx.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "reauth_required",
			"message": "sign in again, enter your password or confirm with step-up", "scope": app.ScopePasskeyRegister})
	case errors.Is(err, domain.ErrReauthFailed):
		httpx.WriteJSON(w, http.StatusForbidden, httpx.ErrorBody{Error: "reauth_failed", Message: "password is wrong", Field: "password"})
	case errors.Is(err, domain.ErrLastSignInMethod):
		httpx.WriteError(w, http.StatusConflict, "last_sign_in_method", "this is the account's last way to sign in")
	case errors.Is(err, domain.ErrPasskeyOnlyNeedsTwo): // KIN-443
		httpx.WriteError(w, http.StatusConflict, "passkey_only_needs_two", "passkey-only sign-in needs at least two passkeys: add another passkey or keep the password")
	default:
		h.logger().Error("passkeys", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
