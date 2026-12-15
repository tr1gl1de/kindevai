package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Runner starts the agent for a card (app.Runs).
type Runner interface {
	Run(ctx context.Context, actor projects.Actor, key string, force bool, seen string) (app.RunResult, error)
}

// RunHandler serves POST /api/issues/{key}/run ("Run with agent", KIN-242).
type RunHandler struct {
	Runs   Runner
	Logger *slog.Logger
}

// Register mounts the route.
func (h *RunHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/issues/{key}/run", h.run)
}

// run starts the card's task. The body is optional ({"force": true}: the Owner overrides open blockers; "version":
// the card's runVersion the person saw, KIN-385).
func (h *RunHandler) run(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return
	}
	var req RunIssueRequest
	if (r.ContentLength > 0 || r.Header.Get("Content-Type") != "") && !httpx.DecodeJSON(w, r, &req) {
		return
	}
	res, err := h.Runs.Run(r.Context(), projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner},
		r.PathValue("key"), req.Force, req.Version)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, RunIssueResponse{TaskID: res.TaskID})
}

func (h *RunHandler) fail(w http.ResponseWriter, err error) {
	var blocked *app.BlockedError
	var ve *domain.ValidationError
	var limit *app.StartLimitError
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	case errors.As(err, &limit):
		w.Header().Set("Retry-After", strconv.Itoa(int(limit.RetryAfter.Seconds())))
		httpx.WriteError(w, http.StatusTooManyRequests, "daily_start_limit", limit.Error())
	case errors.Is(err, app.ErrMemberStartsOff):
		httpx.WriteError(w, http.StatusForbidden, "member_starts_off", "the Owner has not let this project's members start agents")
	case errors.Is(err, app.ErrRunForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the Owner or a project admin may run the agent; "+
			"only the Owner may override blockers")
	case errors.As(err, &blocked):
		httpx.WriteError(w, http.StatusConflict, "blocked_by_open_issue",
			"blocked by issues that are not done: "+strings.Join(blocked.Keys, ", "))
	case errors.Is(err, app.ErrCardChanged):
		httpx.WriteError(w, http.StatusConflict, "card_changed", "the card changed since you opened it; look at it again")
	case errors.Is(err, app.ErrRunActive):
		httpx.WriteError(w, http.StatusConflict, "task_active", "the card's agent task is still active")
	case errors.Is(err, domain.ErrNotLocalTracker):
		httpx.WriteError(w, http.StatusConflict, "not_local_tracker", "the project uses YouTrack")
	case errors.Is(err, domain.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "the card changed; try again")
	case errors.Is(err, app.ErrAgentUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "planner_unavailable", "the planner is not configured")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		if h.Logger != nil {
			h.Logger.Error("run issue", "err", err)
		}
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
