package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// CLI usage limits in the API (KIN-142, KB KIN-A-29 §4): GET /api/runners/{id}/usage, POST
// /api/runners/{id}/usage/refresh and RunnerView.usage. Owner only, like every runner endpoint. Numbers, times and
// short labels only: nothing in it is a credential.

// Window states: ok, high (≥ 90%: routing ranks the runner lower for the CLI), full (used up with a known reset:
// routing holds the CLI until it), reset (its reset time passed: usage unknown until the next snapshot).
const (
	WindowOK    = "ok"
	WindowHigh  = "high"
	WindowFull  = "full"
	WindowReset = "reset"
)

// UsageWindowView is one limit window; usedPercent is null once the window reset.
type UsageWindowView struct {
	Kind          string     `json:"kind"`
	UsedPercent   *float64   `json:"usedPercent"`
	ResetsAt      *time.Time `json:"resetsAt"`
	WindowMinutes int        `json:"windowMinutes"`
	State         string     `json:"state"`
}

// UsageSnapshotView is the latest snapshot of one CLI on a runner.
type UsageSnapshotView struct {
	CLI        string            `json:"cli"`
	Account    string            `json:"account"`
	Status     string            `json:"status"` // allowed, allowed_warning, rejected (as the CLI said)
	Source     string            `json:"source"` // stream, rollout, probe
	ObservedAt time.Time         `json:"observedAt"`
	ReceivedAt time.Time         `json:"receivedAt"`
	AgeSeconds int64             `json:"ageSeconds"`
	Stale      bool              `json:"stale"`     // older than 30 min: never used to hold or alert
	NearLimit  bool              `json:"nearLimit"` // routing ranks the runner below others for this CLI
	HeldUntil  *time.Time        `json:"heldUntil"` // used up: routing holds the CLI until then
	Windows    []UsageWindowView `json:"windows"`
}

// RunnerUsage is GET /api/runners/{id}/usage.
type RunnerUsage struct {
	GeneratedAt       time.Time           `json:"generatedAt"`
	StaleAfterSeconds int                 `json:"staleAfterSeconds"`
	HighPercent       float64             `json:"highPercent"`
	RefreshMinSeconds int                 `json:"refreshMinSeconds"`
	Snapshots         []UsageSnapshotView `json:"snapshots"`
}

// RefreshUsageRequest is the body of POST /api/runners/{id}/usage/refresh; cli "" (or no body) asks for every CLI.
type RefreshUsageRequest struct {
	CLI string `json:"cli"`
}

// RefreshUsageResult names the CLIs the runner was asked to refresh (202); it answers on a later heartbeat.
type RefreshUsageResult struct {
	CLIs []string `json:"clis"`
}

func usageViews(vs []app.UsageView) []UsageSnapshotView {
	out := make([]UsageSnapshotView, 0, len(vs))
	for _, v := range vs {
		full := v.Full(v.At)
		s := UsageSnapshotView{CLI: v.CLI, Account: v.Account, Status: v.Status, Source: v.Source, ObservedAt: v.ObservedAt,
			ReceivedAt: v.ReceivedAt, AgeSeconds: int64(v.At.Sub(v.ObservedAt) / time.Second), Stale: v.Stale,
			NearLimit: v.High, HeldUntil: v.HeldUntil, Windows: make([]UsageWindowView, 0, len(v.Windows))}
		for _, w := range v.Windows {
			wv := UsageWindowView{Kind: w.Kind, ResetsAt: w.ResetsAt, WindowMinutes: w.WindowMinutes, State: WindowOK}
			switch {
			case w.Reset(v.At):
				wv.State = WindowReset
			case containsWindow(full, w.Kind):
				wv.State = WindowFull
			case w.UsedPercent >= domain.UsageHighPercent:
				wv.State = WindowHigh
			}
			if wv.State != WindowReset {
				pct := w.UsedPercent
				wv.UsedPercent = &pct
			}
			s.Windows = append(s.Windows, wv)
		}
		out = append(out, s)
	}
	return out
}

func containsWindow(ws []domain.UsageWindow, kind string) bool {
	for _, w := range ws {
		if w.Kind == kind {
			return true
		}
	}
	return false
}

// usage loads every runner's CLI usage for the runner views; a failure leaves it empty.
func (h *Handler) usage(ctx context.Context) map[string][]app.UsageView {
	if h.Usage == nil {
		return nil
	}
	u, err := h.Usage.All(ctx)
	if err != nil {
		h.logger().Error("loading CLI usage", "err", err)
		return nil
	}
	return u
}

func withUsage(v RunnerView, u map[string][]app.UsageView) RunnerView {
	v.Usage = usageViews(u[v.ID])
	return v
}

// decorate adds liveness, capabilities, CLI usage and CLI sign-in status to one runner view.
func (h *Handler) decorate(ctx context.Context, v RunnerView) RunnerView {
	return withCLIInstall(h.withCLIs(withPendingUpdate(withUsage(h.withPresence(v, h.presence(ctx)), h.usage(ctx)), h.pendingUpdates(ctx))),
		h.cliInstalls(ctx, v.ID))
}

func (h *Handler) runnerUsage(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	vs, err := h.Usage.Snapshots(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	at := h.Usage.Now()
	if len(vs) > 0 {
		at = vs[0].At
	}
	httpx.WriteJSON(w, http.StatusOK, RunnerUsage{GeneratedAt: at, StaleAfterSeconds: int(domain.UsageStaleAfter / time.Second),
		HighPercent: domain.UsageHighPercent, RefreshMinSeconds: int(domain.UsageRefreshEvery / time.Second),
		Snapshots: usageViews(vs)})
}

func (h *Handler) refreshUsage(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if !p.Owner { // answer 403 before looking at the body
		h.fail(w, domain.ErrForbidden)
		return
	}
	var in RefreshUsageRequest
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	res, err := h.Usage.Refresh(r.Context(), p, r.PathValue("id"), in.CLI)
	var soon *app.RefreshTooSoonError
	if errors.As(err, &soon) {
		secs := int64((soon.RetryAfter + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.FormatInt(secs, 10))
		httpx.WriteError(w, http.StatusTooManyRequests, "refresh_too_soon", "usage was refreshed less than 5 minutes ago")
		return
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, RefreshUsageResult{CLIs: res.CLIs})
}
