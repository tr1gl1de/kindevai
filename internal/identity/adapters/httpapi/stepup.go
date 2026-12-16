package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// StepUpHandler serves step-up confirmation (KIN-137):
//
//	GET  /api/auth/step-up           methods available to the caller
//	POST /api/auth/step-up           {method, scope, password | lang}: password → 200 granted; telegram → 202 pending;
//	                                 passkey (KIN-152): {method, scope} → 200 pending + WebAuthn request options,
//	                                 then {method, scope, challengeId, credential} → 200 granted
//	GET  /api/auth/step-up/{id}      state of the session's Telegram challenge (the UI polls it ≤ 2 min)
//
// and RequireStepUp for the handlers of dangerous actions. Grants live only on the server, keyed by the session.
type StepUpHandler struct {
	Service *app.StepUpService
	// Password re-entry shares the sign-in limiters (per address, failures per account), so step-up cannot be
	// used to guess a password faster than the login form.
	IPLimiter    *ratelimit.Limiter
	LoginLimiter *ratelimit.Limiter
	// TelegramLimiter bounds confirmation messages per user (spam in their chat).
	TelegramLimiter *ratelimit.Limiter
	// PasskeyLimiter bounds passkey step-up attempts per user (nil: unlimited). RP comes only from --public-url,
	// exactly as for passkey registration (KIN-147).
	PasskeyLimiter *ratelimit.Limiter
	RP             domain.RelyingPartyConfig
	Logger         *slog.Logger
}

// StepUpRequest is the body of POST /api/auth/step-up.
type StepUpRequest struct {
	Method   string `json:"method"`
	Scope    string `json:"scope"`
	Password string `json:"password,omitempty"`
	Lang     string `json:"lang,omitempty"` // language of the Telegram message: "en" or "ru"
	// Passkey finish (KIN-152): the challenge id from the begin answer and the PublicKeyCredential JSON (toJSON()).
	ChallengeID string          `json:"challengeId,omitempty"`
	Credential  json.RawMessage `json:"credential,omitempty"`
}

// StepUpView is the state of a step-up attempt.
type StepUpView struct {
	Status    string    `json:"status"` // pending | granted | denied | expired
	ID        string    `json:"id,omitempty"`
	Scope     string    `json:"scope"`
	Method    string    `json:"method"`
	Tier      string    `json:"tier"`      // KIN-440: dangerous (single use) | sensitive (reusable for 5 min)
	ExpiresAt time.Time `json:"expiresAt"` // of the challenge while pending, of the grant once granted
	// Options are the WebAuthn request options of a pending passkey step-up, for navigator.credentials.get().
	Options json.RawMessage `json:"options,omitempty"`
}

// tierOf is the tier of scope for answers; an invalid scope counts as dangerous (KIN-440).
func tierOf(scope string) string { return string(domain.StepUpScope(scope).Tier()) }

// familyOf is the scope's reuse family (KIN-440): a sensitive grant covers every scope of it for the window.
func familyOf(scope string) string { return domain.StepUpScope(scope).Family() }

// StepUpRequiredBody is the 403 answer of RequireStepUp.
type StepUpRequiredBody struct {
	httpx.ErrorBody
	Scope   string                `json:"scope"`
	Tier    string                `json:"tier"`   // KIN-440: dangerous | sensitive (one grant covers 5 min of sensitive actions)
	Family  string                `json:"family"` // KIN-442: the sensitive scopes one grant covers; the web panel shares a prompt by it
	Methods []domain.StepUpMethod `json:"methods"`
}

// Register mounts the routes.
func (h *StepUpHandler) Register(mux *http.ServeMux) {
	mux.Handle("/api/auth/step-up", httpx.Allow([]string{http.MethodGet, http.MethodPost}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			h.methods(w, r)
			return
		}
		h.start(w, r)
	}))
	mux.Handle("/api/auth/step-up/{id}", httpx.Allow([]string{http.MethodGet}, h.status))
}

func (h *StepUpHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func (h *StepUpHandler) internal(w http.ResponseWriter, what string, err error) {
	h.logger().Error(what, "err", err)
	httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
}

func (h *StepUpHandler) methods(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	m, err := h.available(r, p.UserID)
	if err != nil {
		h.internal(w, "listing step-up methods", err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"methods": m})
}

// available lists the caller's methods for this request: the passkey method only where this address can use
// passkeys. (A browser without WebAuthn, e.g. some Telegram WebViews, hides it itself and keeps the others.)
func (h *StepUpHandler) available(r *http.Request, userID string) ([]domain.StepUpMethod, error) {
	m, err := h.Service.Methods(r.Context(), userID)
	if err != nil {
		return nil, err
	}
	if _, err := h.RP.For(r.Host, loopbackPeer(r)); err != nil {
		m = slices.DeleteFunc(m, func(x domain.StepUpMethod) bool { return x == domain.StepUpPasskey })
	}
	return m, nil
}

func (h *StepUpHandler) start(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	client := httpx.ClientIP(r)
	var in StepUpRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if _, err := domain.NewStepUpScope(in.Scope); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_scope", "invalid step-up scope")
		return
	}
	switch domain.StepUpMethod(in.Method) {
	case domain.StepUpPassword:
		h.password(w, r, p, in, client)
	case domain.StepUpTelegram:
		h.telegram(w, r, p, in, client)
	case domain.StepUpPasskey:
		h.passkey(w, r, p, in, client)
	default:
		httpx.WriteError(w, http.StatusBadRequest, "invalid_method", "unknown step-up method")
	}
}

// password applies the sign-in limits (KIN-137 AC: "uses the login rate limiter and lockout"). Accepted trade-off:
// someone holding a stolen session can fail step-up on purpose to lock the password sign-in of that account for
// the lockout window — exactly as they could on the login form without any session.
func (h *StepUpHandler) password(w http.ResponseWriter, r *http.Request, p auth.Principal, in StepUpRequest, client string) {
	if !h.IPLimiter.Allow(client) {
		h.logger().Warn("step-up rate limited", "client", client, "by", "address")
		rateLimited(w)
		return
	}
	account := p.Login // the same per-account key as the sign-in form: failures here count towards its lockout
	if !h.LoginLimiter.Peek(account) {
		h.logger().Warn("step-up rate limited", "client", client, "by", "account")
		rateLimited(w)
		return
	}
	g, err := h.Service.ConfirmPassword(r.Context(), p, sessionHash(r), in.Scope, in.Password, client)
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		h.LoginLimiter.Allow(account)
		h.logger().Warn("failed step-up", "client", client)
		httpx.WriteError(w, http.StatusForbidden, "invalid_password", "wrong password")
	case err != nil:
		h.fail(w, r, p, err)
	default:
		httpx.WriteJSON(w, http.StatusOK, StepUpView{Status: string(domain.ChallengeGranted), Scope: string(g.Scope),
			Method: string(g.Method), Tier: tierOf(string(g.Scope)), ExpiresAt: g.ExpiresAt})
	}
}

func (h *StepUpHandler) telegram(w http.ResponseWriter, r *http.Request, p auth.Principal, in StepUpRequest, client string) {
	if !h.TelegramLimiter.Allow(p.UserID) {
		h.logger().Warn("step-up rate limited", "client", client, "by", "telegram")
		rateLimited(w)
		return
	}
	c, err := h.Service.StartTelegram(r.Context(), p, sessionHash(r), in.Scope, in.Lang, client)
	if err != nil {
		h.fail(w, r, p, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, StepUpView{Status: string(domain.ChallengePending), ID: c.ID,
		Scope: string(c.Scope), Method: string(domain.StepUpTelegram), Tier: tierOf(string(c.Scope)), ExpiresAt: c.ExpiresAt})
}

// passkey begins (no challengeId) or finishes a passkey step-up. Every challenge problem — unknown, used, expired,
// another session's or another scope's, a sign-in or registration challenge — is 403 step_up_required: the user
// simply starts again. A response that fails verification (another user's key, bad signature, counter that did
// not advance) is 403 passkey_invalid and audited.
func (h *StepUpHandler) passkey(w http.ResponseWriter, r *http.Request, p auth.Principal, in StepUpRequest, client string) {
	if h.PasskeyLimiter != nil && !h.PasskeyLimiter.Allow(p.UserID) {
		h.logger().Warn("step-up rate limited", "client", client, "by", "passkey")
		rateLimited(w)
		return
	}
	rp, err := h.RP.For(r.Host, loopbackPeer(r))
	var ue *domain.PasskeysUnavailableError
	if errors.As(err, &ue) {
		httpx.WriteJSON(w, http.StatusConflict, unavailableBody{Error: "passkeys_unavailable",
			Message: "passkeys are not available at this address", Reason: ue.Reason})
		return
	}
	if err != nil {
		h.internal(w, "passkey relying party", err)
		return
	}
	if in.ChallengeID == "" {
		b, err := h.Service.BeginPasskey(r.Context(), rp, p, sessionHash(r), in.Scope)
		if err != nil {
			h.fail(w, r, p, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, StepUpView{Status: string(domain.ChallengePending), ID: b.ChallengeID,
			Scope: string(b.Scope), Method: string(domain.StepUpPasskey), Tier: tierOf(string(b.Scope)), ExpiresAt: b.ExpiresAt, Options: b.Options})
		return
	}
	g, err := h.Service.FinishPasskey(r.Context(), rp, p, sessionHash(r), in.Scope, in.ChallengeID, in.Credential, client)
	switch {
	case errors.Is(err, domain.ErrStepUpRequired):
		h.WriteRequired(w, r, p, in.Scope)
	case errors.Is(err, domain.ErrPasskeyInvalid):
		httpx.WriteError(w, http.StatusForbidden, "passkey_invalid", "the passkey response could not be verified")
	case err != nil:
		h.fail(w, r, p, err)
	default:
		httpx.WriteJSON(w, http.StatusOK, StepUpView{Status: string(domain.ChallengeGranted), Scope: string(g.Scope),
			Method: string(g.Method), Tier: tierOf(string(g.Scope)), ExpiresAt: g.ExpiresAt})
	}
}

func (h *StepUpHandler) fail(w http.ResponseWriter, r *http.Request, p auth.Principal, err error) {
	switch {
	case errors.Is(err, domain.ErrStepUpMethodNotAllowed):
		m, merr := h.available(r, p.UserID)
		if merr != nil {
			h.internal(w, "listing step-up methods", merr)
			return
		}
		httpx.WriteJSON(w, http.StatusConflict, map[string]any{"error": "method_unavailable",
			"message": "this step-up method is not available for your account", "methods": m})
	case errors.Is(err, domain.ErrStepUpScope):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_scope", "invalid step-up scope")
	case errors.Is(err, domain.ErrUnauthenticated):
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	default:
		h.internal(w, "step-up", err)
	}
}

func (h *StepUpHandler) status(w http.ResponseWriter, r *http.Request) {
	if _, ok := auth.FromContext(r.Context()); !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	c, st, err := h.Service.Challenge(r.Context(), sessionHash(r), r.PathValue("id"))
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "no such step-up request")
		return
	case err != nil:
		h.internal(w, "loading step-up challenge", err)
		return
	}
	v := StepUpView{Status: string(st), ID: c.ID, Scope: string(c.Scope), Method: string(domain.StepUpTelegram),
		Tier: tierOf(string(c.Scope)), ExpiresAt: c.ExpiresAt}
	if st == domain.ChallengeGranted && c.DecidedAt != nil {
		v.ExpiresAt = c.DecidedAt.Add(domain.StepUpGrantTTL)
	}
	httpx.WriteJSON(w, http.StatusOK, v)
}

// RequireStepUp guards a dangerous action: scope derives the action scope from the request (e.g.
// "terminal:"+r.PathValue("id")). The session's grant for that scope is consumed (single use) before next runs;
// without one the answer is 403 step_up_required with the scope and the caller's methods, which the UI turns into
// the step-up dialog. Run it after the handler's own authorisation and precondition checks (Owner, runner online…)
// so a refused request does not use up the grant; a grant consumed by an action that then fails is not refunded.
func (h *StepUpHandler) RequireStepUp(scope func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := auth.FromContext(r.Context())
		if !ok {
			httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
			return
		}
		sc := scope(r)
		err := h.Service.Consume(r.Context(), sessionHash(r), sc)
		switch {
		case err == nil:
			next.ServeHTTP(w, r)
		case errors.Is(err, domain.ErrStepUpScopeUnregistered): // a wiring bug: fail loudly, never a silent lockout
			h.internal(w, "unregistered step-up scope "+sc, err)
		case errors.Is(err, domain.ErrStepUpRequired), errors.Is(err, domain.ErrStepUpScope):
			h.WriteRequired(w, r, p, sc)
		default:
			h.internal(w, "consuming step-up grant", err)
		}
	})
}

// WriteRequired answers 403 step_up_required for scope with the caller's methods, for handlers whose use case
// consumes the grant itself (e.g. the first password of a passwordless account, KIN-170).
func (h *StepUpHandler) WriteRequired(w http.ResponseWriter, r *http.Request, p auth.Principal, scope string) {
	m, err := h.available(r, p.UserID)
	if err != nil {
		h.internal(w, "listing step-up methods", err)
		return
	}
	msg := "confirm this action first"
	if len(m) == 0 { // fail closed: e.g. a password-less account without linked Telegram
		msg = "no step-up method is available for this account: link Telegram to confirm dangerous actions"
	}
	httpx.WriteJSON(w, http.StatusForbidden, StepUpRequiredBody{
		ErrorBody: httpx.ErrorBody{Error: "step_up_required", Message: msg},
		Scope:     scope, Tier: tierOf(scope), Family: familyOf(scope), Methods: m})
}
