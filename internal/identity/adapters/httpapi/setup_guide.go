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

// SetupGuideHandler serves the Owner's "Finish setup" guide setting (KIN-146).
type SetupGuideHandler struct {
	Service *app.SetupGuideService
	Logger  *slog.Logger
}

// SetupGuide is the response of GET /api/setup/guide and POST /api/setup/guide/dismiss.
type SetupGuide struct {
	Dismissed     bool       `json:"dismissed"`
	DismissedAt   *time.Time `json:"dismissedAt"`
	HasRepository bool       `json:"hasRepository"` // any project has a registered repository (KIN-162)
	UsesYouTrack  bool       `json:"usesYouTrack"`  // any project takes its tasks from YouTrack (KIN-268)
	PublicURL     string     `json:"publicUrl"`     // first --public-url origin, "" when none (KIN-162)
}

// Register mounts the routes.
func (h *SetupGuideHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup/guide", h.guide)
	mux.HandleFunc("POST /api/setup/guide/dismiss", h.dismiss)
}

func (h *SetupGuideHandler) guide(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Guide(r.Context(), p)
	h.write(w, v, err)
}

func (h *SetupGuideHandler) dismiss(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.Dismiss(r.Context(), p)
	h.write(w, v, err)
}

func (h *SetupGuideHandler) write(w http.ResponseWriter, v app.SetupGuideView, err error) {
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, SetupGuide{Dismissed: v.Dismissed, DismissedAt: v.DismissedAt,
			HasRepository: v.HasRepository, UsesYouTrack: v.UsesYouTrack, PublicURL: v.PublicURL})
	case errors.Is(err, domain.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	default:
		logger := h.Logger
		if logger == nil {
			logger = slog.New(slog.DiscardHandler)
		}
		logger.Error("setup guide API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
