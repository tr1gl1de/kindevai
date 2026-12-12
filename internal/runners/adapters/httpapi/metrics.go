package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// Node metrics in the API (KIN-209, KB KIN-A-31 §3.6): GET /api/runners/{id}/metrics, Owner only. The metrics are
// the runner.metrics wire shape (internal/protocol), where an absent field is a source the node lacks: unknown,
// never 0.

// MetricsPoint is one sample: when it was taken and received (the Control Plane's clock) and its values.
type MetricsPoint struct {
	SampledAt  time.Time        `json:"sampledAt"`
	ReceivedAt time.Time        `json:"receivedAt"`
	Metrics    protocol.Metrics `json:"metrics"`
}

// RunnerMetrics is GET /api/runners/{id}/metrics: the latest sample (null fields: never reported), the node's
// hardware inventory, stale when no sample arrived within two send intervals, and the samples of the last hour
// since the Control Plane started (oldest first; empty after a restart).
type RunnerMetrics struct {
	SampledAt  *time.Time         `json:"sampledAt"`
	ReceivedAt *time.Time         `json:"receivedAt"`
	Stale      bool               `json:"stale"`
	Metrics    *protocol.Metrics  `json:"metrics"`
	Hardware   *protocol.Hardware `json:"hardware"`
	History    []MetricsPoint     `json:"history"`
}

func (h *Handler) runnerMetrics(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Metrics.View(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := RunnerMetrics{Stale: v.Stale(h.Metrics.Now()), History: make([]MetricsPoint, 0, len(v.History))}
	if l := v.Latest; l != nil {
		out.SampledAt, out.ReceivedAt, out.Metrics, out.Hardware = &l.SampledAt, &l.ReceivedAt, &l.Metrics, l.Hardware
	}
	for _, s := range v.History {
		out.History = append(out.History, point(s))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func point(s app.NodeMetricsSnapshot) MetricsPoint {
	return MetricsPoint{SampledAt: s.SampledAt, ReceivedAt: s.ReceivedAt, Metrics: s.Metrics}
}
