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
	Dismissed   bool       `json:"dismissed"`
	DismissedAt *time.Time `json:"dismissedAt"`
	// Repository is the one the guide works with, null when no project has one; hasRepository says the same (KIN-162).
	Repository     *SetupGuideRepository `json:"repository"`
	HasRepository  bool                  `json:"hasRepository"`
	HasPullRequest bool                  `json:"hasPullRequest"` // a task got as far as a pull request: setup is finished (KIN-282)
	SampleTaskID   string                `json:"sampleTaskId"`   // "" when no sample task was started (KIN-282)
	UsesYouTrack   bool                  `json:"usesYouTrack"`   // any project takes its tasks from YouTrack (KIN-268)
	PublicURL      string                `json:"publicUrl"`      // first --public-url origin, "" when none (KIN-162)
}

// SetupGuideRepository is the guide's repository; Ready: GitHub confirmed it and its integration branch.
type SetupGuideRepository struct {
	ProjectID         string `json:"projectId"`
	FullName          string `json:"fullName"`
	IntegrationBranch string `json:"integrationBranch"`
	Ready             bool   `json:"ready"`
}

// SampleTaskRequest is the body of POST /api/setup/sample-task: the language of the task's text, "en" or "ru".
type SampleTaskRequest struct {
	Language string `json:"language"`
}

// SampleTaskResponse names the started (or still open) sample task.
type SampleTaskResponse struct {
	TaskID string `json:"taskId"`
}

// Register mounts the routes.
func (h *SetupGuideHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup/guide", h.guide)
	mux.HandleFunc("POST /api/setup/guide/dismiss", h.dismiss)
	mux.HandleFunc("POST /api/setup/sample-task", h.sample)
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

func (h *SetupGuideHandler) sample(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req SampleTaskRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id, err := h.Service.StartSample(r.Context(), p, req.Language)
	switch {
	case err == nil:
		httpx.WriteJSON(w, http.StatusOK, SampleTaskResponse{TaskID: id})
	case errors.Is(err, app.ErrSampleNoRepository):
		httpx.WriteError(w, http.StatusConflict, "sample_no_repository", "no repository is ready")
	case errors.Is(err, app.ErrSampleTracker):
		httpx.WriteError(w, http.StatusConflict, "sample_tracker", "the project takes its tasks from YouTrack")
	case errors.Is(err, app.ErrSampleUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "planner_unavailable", "the planner is not configured")
	default:
		h.write(w, app.SetupGuideView{}, err)
	}
}

func (h *SetupGuideHandler) write(w http.ResponseWriter, v app.SetupGuideView, err error) {
	switch {
	case err == nil:
		out := SetupGuide{Dismissed: v.Dismissed, DismissedAt: v.DismissedAt, HasRepository: v.Repository != nil,
			HasPullRequest: v.HasPullRequest, SampleTaskID: v.SampleTaskID, UsesYouTrack: v.UsesYouTrack, PublicURL: v.PublicURL}
		if r := v.Repository; r != nil {
			out.Repository = &SetupGuideRepository{ProjectID: r.ProjectID, FullName: r.FullName, IntegrationBranch: r.Branch, Ready: r.Ready}
		}
		httpx.WriteJSON(w, http.StatusOK, out)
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
