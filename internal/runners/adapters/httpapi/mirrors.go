package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Repository mirrors in the API (KIN-168, KB KIN-A-16/KIN-A-26): GET /api/runners/{id}/mirrors lists the
// per-mirror disk usage of the runner's latest measurement and its latest prune; POST .../mirrors/prune asks it
// to delete the mirrors of repositories it no longer needs. Owner only; repository names only, never a path. The
// prune deletes data, so it needs a fresh step-up (KIN-137) for the scope "mirrors_prune:<runner id>".

// StepUpFunc guards a handler with a fresh step-up for the request's scope (identity's RequireStepUp, KIN-137).
type StepUpFunc func(scope func(*http.Request) string, next http.Handler) http.Handler

// PruneScope is the step-up scope of pruning a runner's mirrors.
func PruneScope(runnerID string) string { return "mirrors_prune:" + runnerID }

// MirrorView is one repository mirror; partial: the size is a lower bound.
type MirrorView struct {
	Repository string `json:"repository"`
	Bytes      int64  `json:"bytes"`
	Partial    bool   `json:"partial"`
}

// MirrorPruneView is a prune: pending, done, failed (code busy or failed) or timed_out.
type MirrorPruneView struct {
	ID          string       `json:"id"`
	Status      string       `json:"status"`
	Code        string       `json:"code,omitempty"`
	RequestedAt time.Time    `json:"requestedAt"`
	CompletedAt *time.Time   `json:"completedAt"`
	Removed     []MirrorView `json:"removed"`
	Skipped     int          `json:"skipped"`
	FreedBytes  int64        `json:"freedBytes"`
}

// RunnerMirrors is GET /api/runners/{id}/mirrors: measuredAt null when the runner never measured (it measures only
// with ai-runner run --measure-space).
type RunnerMirrors struct {
	MeasuredAt *time.Time       `json:"measuredAt"`
	Mirrors    []MirrorView     `json:"mirrors"`
	Prune      *MirrorPruneView `json:"prune"`
}

func mirrorViews(ms []domain.Mirror) []MirrorView {
	out := make([]MirrorView, 0, len(ms))
	for _, m := range ms {
		out = append(out, MirrorView(m))
	}
	return out
}

func pruneView(p domain.MirrorPrune, now time.Time) MirrorPruneView {
	return MirrorPruneView{ID: p.ID, Status: string(p.StatusAt(now)), Code: p.Code, RequestedAt: p.RequestedAt,
		CompletedAt: p.CompletedAt, Removed: mirrorViews(p.Removed), Skipped: p.Skipped, FreedBytes: p.FreedBytes}
}

func (h *Handler) runnerMirrors(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Mirrors.View(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := RunnerMirrors{MeasuredAt: v.MeasuredAt, Mirrors: mirrorViews(v.Mirrors)}
	if v.Prune != nil {
		pv := pruneView(*v.Prune, v.At)
		out.Prune = &pv
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) pruneMirrors(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := h.Mirrors.CheckPrune(r.Context(), p, id); err != nil { // before the step-up: a refusal keeps the grant
		h.failPrune(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return PruneScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pr, err := h.Mirrors.Prune(r.Context(), p, id)
		if err != nil {
			h.failPrune(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusAccepted, pruneView(pr, pr.RequestedAt))
	})).ServeHTTP(w, r)
}

func (h *Handler) failPrune(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrRunnerOffline):
		httpx.WriteError(w, http.StatusConflict, "runner_offline", "the runner must be online to prune its mirrors")
	case errors.Is(err, domain.ErrPruneRunning):
		httpx.WriteError(w, http.StatusConflict, "prune_running", "a prune of this runner's mirrors is still running")
	default:
		h.fail(w, err)
	}
}
