package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// SessionsHandler serves the signed-in user's active sessions on the Security page (KIN-176): list, end one, end all
// others. Session tokens and their hashes never appear in a response; sessions are named by a random public id.
type SessionsHandler struct {
	Service *app.SessionsService
	// StepUp answers step_up_required (with the caller's methods) when a Mini App session ends other sessions without
	// a grant; nil answers a plain 403.
	StepUp *StepUpHandler
	Logger *slog.Logger
}

// SessionView is one session in GET /api/auth/sessions. Browser and OS are guessed from the User-Agent ("" when
// unknown); Network is the client's IPv4 /24 or IPv6 /48, never the full address.
type SessionView struct {
	ID         string    `json:"id"`
	Via        string    `json:"via"` // password | passkey | telegram (Mini App) | telegram_web
	Browser    string    `json:"browser"`
	OS         string    `json:"os"`
	Network    string    `json:"network"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	Current    bool      `json:"current"`
}

// SessionList is the response of GET /api/auth/sessions, most recently active first.
type SessionList struct {
	Sessions []SessionView `json:"sessions"`
}

// RevokeOthersResult is the response of POST /api/auth/sessions/revoke-others.
type RevokeOthersResult struct {
	Revoked int `json:"revoked"`
}

// Register mounts the routes.
func (h *SessionsHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/sessions", h.list)
	mux.HandleFunc("DELETE /api/auth/sessions/{id}", h.revoke)
	mux.HandleFunc("POST /api/auth/sessions/revoke-others", h.revokeOthers)
}

func (h *SessionsHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	list, err := h.Service.List(r.Context(), p.UserID, sessionHash(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := SessionList{Sessions: make([]SessionView, 0, len(list))}
	for _, s := range list {
		out.Sessions = append(out.Sessions, SessionView{ID: s.ID, Via: string(s.Via), Browser: s.Client.Browser(),
			OS: s.Client.OS(), Network: s.Client.AddressHint, CreatedAt: s.CreatedAt.UTC(), LastSeenAt: s.LastSeenAt.UTC(),
			Current: s.Current})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *SessionsHandler) revoke(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Service.Revoke(r.Context(), p.UserID, sessionHash(r), r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *SessionsHandler) revokeOthers(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in struct{}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	n, err := h.Service.RevokeOthers(r.Context(), p.UserID, sessionHash(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RevokeOthersResult{Revoked: n})
}

func (h *SessionsHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrStepUpRequired): // a Mini App session confirms first (KIN-177 rule)
		p, _ := principal(w, r)
		if h.StepUp == nil {
			httpx.WriteJSON(w, http.StatusForbidden, StepUpRequiredBody{ErrorBody: httpx.ErrorBody{Error: "step_up_required",
				Message: "confirm this action first"}, Scope: app.ScopeSessionsRevoke,
				Tier: tierOf(app.ScopeSessionsRevoke), Family: familyOf(app.ScopeSessionsRevoke)})
			return
		}
		h.StepUp.WriteRequired(w, r, p, app.ScopeSessionsRevoke)
	case errors.Is(err, domain.ErrCurrentSession):
		httpx.WriteError(w, http.StatusConflict, "current_session", "this is the current session: sign out instead")
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "session not found")
	default:
		h.logger().Error("sessions", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func (h *SessionsHandler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}
