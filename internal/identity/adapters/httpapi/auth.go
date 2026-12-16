package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// SessionCookie is the name of the session cookie.
const SessionCookie = "kd_session"

// publicAPI lists API paths reachable without a session; everything else under /api/ requires one.
var publicAPI = map[string]bool{
	"/api/health":       true,
	"/api/setup/status": true,
	"/api/setup":        true,
	"/api/auth/login":   true,
	"/api/auth/logout":  true,
	// Owner recovery (KIN-149): the holder of the link printed on the host shell; rate limited per address.
	"/api/auth/recover/preview": true,
	"/api/auth/recover":         true,
	// KIN-443: a passwordless Owner enrols a passkey with the same link (rate limited with the endpoints above).
	"/api/auth/recover/passkey/begin":  true,
	"/api/auth/recover/passkey/finish": true,
	// Invitation holders have no account yet; both endpoints are rate limited per client address.
	"/api/invitations/preview": true,
	"/api/invitations/accept":  true,
	// Mini App sign-in and the Telegram side of linking prove identity with signed initData (rate limited).
	"/api/telegram/login":        true,
	"/api/telegram/link/preview": true,
	"/api/telegram/link/confirm": true,
	// Telegram Login on the website proves identity with a signed tgAuthResult (rate limited); methods feed the
	// login page.
	"/api/auth/telegram-web/login": true,
	"/api/auth/methods":            true,
	// KIN-203: the session probe answers a signed-out visitor with 200 {authenticated:false} (no failed request in
	// the sign-in page's console); it reveals nothing beyond what the caller's own cookie proves.
	"/api/auth/session": true,
	// Passkey sign-in (KIN-150) proves identity with a WebAuthn assertion; rate limited per address with password login.
	"/api/auth/passkeys/login/begin":  true,
	"/api/auth/passkeys/login/finish": true,
	// A new runner has only its one-time enrollment token (runners context; rate limited per client address).
	"/api/runners/enroll": true,
	// YouTrack calls the intake webhook with its shared secret (integrations context; rate limited per address).
	"/api/webhooks/youtrack": true,
	// GitHub deliveries carry no session: their HMAC-SHA256 signature is verified by the integrations context.
	"/api/webhooks/github": true,
}

// AuthHandler serves login/logout/me and authenticates API requests.
type AuthHandler struct {
	Service      *app.AuthService
	IPLimiter    *ratelimit.Limiter // login attempts per client address
	LoginLimiter *ratelimit.Limiter // login attempts per account
	Logger       *slog.Logger
}

// sessionKey carries the token hash of the session that authenticated the request.
type sessionKey struct{}

// authFailedKey marks a public request whose session cookie could not be checked (a database error), so the
// session probe does not mistake it for a signed-out visitor.
type authFailedKey struct{}

// SessionStatus is the response of GET /api/auth/session: whether the caller is signed in, and as whom.
type SessionStatus struct {
	Authenticated bool      `json:"authenticated"`
	User          *UserView `json:"user,omitempty"`
}

// LoginRequest is the body of POST /api/auth/login.
type LoginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// UserView is the public shape of the current user.
type UserView struct {
	ID                 string `json:"id"`
	Login              string `json:"login"`
	Role               string `json:"role"`
	MustChangePassword bool   `json:"mustChangePassword"`
	HasPassword        bool   `json:"hasPassword"` // false: the account page offers "set a password" (KIN-170)
}

// allowedDuringPasswordChange are the protected paths a user with a temporary password may call.
var allowedDuringPasswordChange = map[string]bool{
	"/api/auth/me":       true,
	"/api/auth/password": true,
	"/api/auth/logout":   true,
}

// LoginResult is the response of a successful login.
type LoginResult struct {
	User UserView `json:"user"`
}

func view(u domain.User) UserView {
	return UserView{ID: u.ID, Login: string(u.Login), Role: string(u.Role), MustChangePassword: u.MustChangePassword,
		HasPassword: u.HasPassword()}
}

// Register mounts the routes.
func (h *AuthHandler) Register(mux *http.ServeMux) {
	mux.Handle("/api/auth/login", httpx.Allow([]string{http.MethodPost}, h.login))
	mux.Handle("/api/auth/logout", httpx.Allow([]string{http.MethodPost}, h.logout))
	mux.Handle("/api/auth/me", httpx.Allow([]string{http.MethodGet}, h.me))
	mux.Handle("/api/auth/session", httpx.Allow([]string{http.MethodGet}, h.session))
}

func (h *AuthHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

// Middleware rejects cross-origin state changes (CSRF), resolves the session cookie into an auth.Principal,
// and answers 401 for every non-public /api/ path without a valid session.
func (h *AuthHandler) Middleware(next http.Handler) http.Handler {
	authn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") { // static dashboard assets need no session lookup
			next.ServeHTTP(w, r)
			return
		}
		public := publicAPI[r.URL.Path]
		// KIN-176: a sign-in on this request stores the browser and the client's network with the new session.
		r = r.WithContext(app.WithSessionClient(r.Context(), domain.NewSessionClient(r.UserAgent(), httpx.ClientIP(r))))
		// The password session wins; the Mini App session is the fallback (see TelegramSessionCookie).
	cookies:
		for _, name := range []string{SessionCookie, TelegramSessionCookie} {
			c, err := r.Cookie(name)
			if err != nil || c.Value == "" {
				continue
			}
			u, err := h.Service.Authenticate(r.Context(), c.Value)
			switch {
			case err == nil:
				ctx := auth.WithPrincipal(r.Context(), auth.Principal{
					UserID: u.ID, Login: string(u.Login), Owner: u.Role == domain.RoleOwner,
					MustChangePassword: u.MustChangePassword, HasPassword: u.HasPassword(),
				})
				r = r.WithContext(context.WithValue(ctx, sessionKey{}, domain.HashSessionToken(c.Value)))
			case errors.Is(err, domain.ErrUnauthenticated):
				continue
			case public: // health, setup and login keep working while the database hiccups
				h.logger().Warn("authenticating session on a public path", "err", err)
				r = r.WithContext(context.WithValue(r.Context(), authFailedKey{}, true))
			default:
				h.logger().Error("authenticating session", "err", err)
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
			break cookies
		}
		if !public {
			p, ok := auth.FromContext(r.Context())
			if !ok {
				httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
				return
			}
			if p.MustChangePassword && !allowedDuringPasswordChange[r.URL.Path] {
				httpx.WriteError(w, http.StatusForbidden, "password_change_required", "set a new password first")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
	}))
	return csrf.Handler(authn)
}

// login rate limits: every attempt counts against the client address; only failed attempts count against the
// account, so a legitimate user's successful logins never lock them out. Invalid login names are not tracked
// per account (the address limit still applies), which keeps the per-account limiter bounded.
func (h *AuthHandler) login(w http.ResponseWriter, r *http.Request) {
	client := httpx.ClientIP(r)
	if !h.IPLimiter.Allow(client) {
		h.logger().Warn("login rate limited", "client", client, "by", "address")
		rateLimited(w)
		return
	}
	var in LoginRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	account := ""
	if l, err := domain.NewLogin(in.Login); err == nil {
		account = string(l)
		if !h.LoginLimiter.Peek(account) {
			h.logger().Warn("login rate limited", "client", client, "by", "account")
			rateLimited(w)
			return
		}
	}
	token, u, err := h.Service.Login(r.Context(), in.Login, in.Password, client)
	switch {
	case errors.Is(err, domain.ErrInvalidCredentials):
		if account != "" {
			h.LoginLimiter.Allow(account)
		}
		h.logger().Warn("failed login", "client", client)
		httpx.WriteError(w, http.StatusUnauthorized, "invalid_credentials", "invalid login or password")
		return
	case err != nil:
		h.logger().Error("login", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	// A new login replaces the browser's previous session instead of leaving it valid.
	if c, err := r.Cookie(SessionCookie); err == nil && c.Value != "" {
		if err := h.Service.Revoke(r.Context(), c.Value); err != nil {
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

func (h *AuthHandler) logout(w http.ResponseWriter, r *http.Request) {
	for _, name := range []string{SessionCookie, TelegramSessionCookie} {
		if c, err := r.Cookie(name); err == nil {
			if err := h.Service.Logout(r.Context(), c.Value); err != nil {
				h.logger().Error("logout", "err", err)
				httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
				return
			}
		}
	}
	if _, err := r.Cookie(TelegramSessionCookie); err == nil {
		setTelegramCookie(w, r, "", -1)
	}
	//nolint:gosec // G124: Secure is set whenever the request is HTTPS; plain HTTP is the trusted-local profile.
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: httpx.ExternalHTTPS(r), MaxAge: -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (h *AuthHandler) me(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	httpx.WriteJSON(w, http.StatusOK, principalView(p))
}

// session is the web app's session probe (KIN-203): the same user as /api/auth/me, but a signed-out caller is an
// expected state (200, authenticated false), not an error.
func (h *AuthHandler) session(w http.ResponseWriter, r *http.Request) {
	if failed, _ := r.Context().Value(authFailedKey{}).(bool); failed {
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteJSON(w, http.StatusOK, SessionStatus{})
		return
	}
	u := principalView(p)
	httpx.WriteJSON(w, http.StatusOK, SessionStatus{Authenticated: true, User: &u})
}

func principalView(p auth.Principal) UserView {
	role := domain.RoleUser
	if p.Owner {
		role = domain.RoleOwner
	}
	return UserView{ID: p.UserID, Login: p.Login, Role: string(role), MustChangePassword: p.MustChangePassword,
		HasPassword: p.HasPassword}
}
