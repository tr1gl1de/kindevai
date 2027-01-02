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

// TelegramConnectionHandler serves the Owner's setting of how the bot reaches the Telegram Bot API (update mode and
// proxy) and the "check connection" button. No handler here calls Telegram: saving stores the setting, and a check
// is queued in the outbox and read back later.
type TelegramConnectionHandler struct {
	Service *app.TelegramConnectionService
	// StepUp guards every change (the proxy sees all of the bot's traffic); without it changes are refused.
	StepUp *StepUpHandler
	// CheckLimiter bounds check requests per account; nil: only one check runs at a time.
	CheckLimiter *ratelimit.Limiter
	Logger       *slog.Logger
}

// TelegramConnectionView is the Owner's view of the connection setting. The proxy login and password are
// write-only: only whether they are set is returned.
type TelegramConnectionView struct {
	UpdateMode          string     `json:"updateMode"`
	ProxyURL            string     `json:"proxyUrl"` // "" without a proxy; never with credentials
	ProxyCredentialsSet bool       `json:"proxyCredentialsSet"`
	UpdatedAt           *time.Time `json:"updatedAt"` // null until the Owner saves a setting
}

// TelegramConnectionRequest is the body of PUT /api/telegram/connection. An empty proxyUrl removes the proxy and its
// credentials; an empty proxyUsername and proxyPassword keep the stored ones; clearProxyCredentials removes them.
type TelegramConnectionRequest struct {
	UpdateMode            string `json:"updateMode"`
	ProxyURL              string `json:"proxyUrl"`
	ProxyUsername         string `json:"proxyUsername"`
	ProxyPassword         string `json:"proxyPassword"`
	ClearProxyCredentials bool   `json:"clearProxyCredentials"`
}

// ConnectionCheckView is a connection check: pending until the worker has called getMe, then ok with the bot that
// answered or failed with a reason code.
type ConnectionCheckView struct {
	ID          string     `json:"id"`
	State       string     `json:"state"`
	Reason      string     `json:"reason,omitempty"`
	BotUsername string     `json:"botUsername,omitempty"`
	RequestedAt time.Time  `json:"requestedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

// ConnectionCheckResponse is the answer of the connection-check routes; check is null before the first one.
type ConnectionCheckResponse struct {
	Check *ConnectionCheckView `json:"check"`
}

// Register mounts the routes; all are for the Owner's session.
func (h *TelegramConnectionHandler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/telegram/connection", h.settings)
	mux.HandleFunc("PUT /api/telegram/connection", h.save)
	mux.HandleFunc("GET /api/telegram/connection-check", h.lastCheck)
	mux.HandleFunc("POST /api/telegram/connection-check", h.requestCheck)
}

func (h *TelegramConnectionHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func (h *TelegramConnectionHandler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, app.ErrConnectionCheckUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "connection_check_unavailable", "the connection check is not available")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("telegram connection API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func connectionView(v app.ConnectionView) TelegramConnectionView {
	out := TelegramConnectionView{UpdateMode: string(v.UpdateMode), ProxyURL: v.ProxyURL, ProxyCredentialsSet: v.ProxyCredentialsSet}
	if !v.UpdatedAt.IsZero() {
		out.UpdatedAt = &v.UpdatedAt
	}
	return out
}

func checkView(c domain.ConnectionCheck) ConnectionCheckResponse {
	return ConnectionCheckResponse{Check: &ConnectionCheckView{ID: c.ID, State: string(c.State), Reason: string(c.Reason),
		BotUsername: c.BotUsername, RequestedAt: c.RequestedAt, FinishedAt: c.FinishedAt}}
}

func (h *TelegramConnectionHandler) settings(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Settings(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, connectionView(v))
}

func (h *TelegramConnectionHandler) save(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req TelegramConnectionRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	in := app.ConnectionInput{UpdateMode: req.UpdateMode, ProxyURL: req.ProxyURL, ProxyUsername: req.ProxyUsername,
		ProxyPassword: req.ProxyPassword, ClearProxyCredentials: req.ClearProxyCredentials}
	// A refusal (not the Owner, an invalid setting) comes before the step-up and does not use up a grant.
	if err := h.Service.CheckSaveSettings(p, in); err != nil {
		h.fail(w, err)
		return
	}
	if h.StepUp == nil {
		writeStepUpUnavailable(w)
		return
	}
	h.StepUp.RequireStepUp(func(*http.Request) string { return TelegramBotScope }, http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			v, err := h.Service.SaveSettings(r.Context(), p, in)
			if err != nil {
				h.fail(w, err)
				return
			}
			httpx.WriteJSON(w, http.StatusOK, connectionView(v))
		})).ServeHTTP(w, r)
}

func (h *TelegramConnectionHandler) lastCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	c, err := h.Service.LastCheck(r.Context(), p)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteJSON(w, http.StatusOK, ConnectionCheckResponse{})
	case err != nil:
		h.fail(w, err)
	default:
		httpx.WriteJSON(w, http.StatusOK, checkView(c))
	}
}

// requestCheck queues a check and answers 202 with it as pending: the result is read with GET.
func (h *TelegramConnectionHandler) requestCheck(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !p.Owner { // before the limiter: a member's calls do not use up the Owner's budget or reveal it
		h.fail(w, domain.ErrForbidden)
		return
	}
	if h.CheckLimiter != nil && !h.CheckLimiter.Allow(p.UserID) {
		rateLimited(w)
		return
	}
	c, err := h.Service.RequestCheck(r.Context(), p)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, checkView(c))
}
