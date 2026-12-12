package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Updating runner agents from the panel (KIN-232, KB KIN-A-18): POST /api/runners/{id}/agent-update asks one
// outdated runner to update its agent to the Control Plane's release, POST /api/runners/agent-update {runnerIds}
// asks several. Owner only, with a fresh step-up (KIN-137) for "agent_update:<runner id>" or, in bulk,
// "agent_update:all"; audited. 202 with what was queued; the outcome arrives with the runner's next telemetry.

// AgentUpdateScope is the step-up scope of updating one runner's agent; AgentUpdateAllScope of a bulk update.
func AgentUpdateScope(runnerID string) string { return "agent_update:" + runnerID }

// AgentUpdateAllScope is the step-up scope of a bulk agent update.
const AgentUpdateAllScope = "agent_update:all"

// AgentUpdateView is one queued agent update.
type AgentUpdateView struct {
	RunnerID  string `json:"runnerId"`
	RequestID string `json:"requestId"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// AgentUpdateBulkRequest is the body of POST /api/runners/agent-update.
type AgentUpdateBulkRequest struct {
	RunnerIDs []string `json:"runnerIds"`
}

// AgentUpdateOutcomeView is one runner of a bulk update: status requested, or refused with the error code.
type AgentUpdateOutcomeView struct {
	RunnerID  string `json:"runnerId"`
	Status    string `json:"status"`
	RequestID string `json:"requestId,omitempty"`
	From      string `json:"from,omitempty"`
	To        string `json:"to,omitempty"`
	Error     string `json:"error,omitempty"`
}

// AgentUpdateBulkResult is the 202 body of a bulk update.
type AgentUpdateBulkResult struct {
	Results []AgentUpdateOutcomeView `json:"results"`
}

// AgentUpdatePendingView is an agent update requested and not reported yet (KIN-257).
type AgentUpdatePendingView struct {
	RequestID   string    `json:"requestId"`
	To          string    `json:"to"`
	RequestedAt time.Time `json:"requestedAt"`
}

// pendingUpdates loads the runners' running agent updates; a failure leaves them unknown (the request is still
// refused by the use case).
func (h *Handler) pendingUpdates(ctx context.Context) map[string]domain.AgentUpdateRequest {
	if h.AgentUpdates == nil {
		return nil
	}
	p, err := h.AgentUpdates.Pending(ctx)
	if err != nil {
		h.logger().Error("loading pending agent updates", "err", err)
		return nil
	}
	return p
}

func withPendingUpdate(v RunnerView, p map[string]domain.AgentUpdateRequest) RunnerView {
	if u, ok := p[v.ID]; ok {
		v.AgentUpdatePending = &AgentUpdatePendingView{RequestID: u.RequestID, To: u.To, RequestedAt: u.RequestedAt}
	}
	return v
}

// AgentUpdateResultView is the last self-update outcome a runner reported (capabilities.update).
type AgentUpdateResultView struct {
	RequestID string `json:"requestId"`
	Version   string `json:"version"`
	From      string `json:"from"`
	Status    string `json:"status"`
	Error     string `json:"error"`
	At        string `json:"at"`
}

func agentUpdateResultView(u *domain.AgentUpdateResult) *AgentUpdateResultView {
	if u == nil {
		return nil
	}
	return &AgentUpdateResultView{RequestID: u.RequestID, Version: u.Version, From: u.From, Status: u.Status, Error: u.Error,
		At: u.At.UTC().Format("2006-01-02T15:04:05Z07:00")}
}

func (h *Handler) agentUpdate(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := h.AgentUpdates.Check(r.Context(), p, []string{id}); err != nil { // before the step-up
		h.failAgentUpdate(w, err)
		return
	}
	if h.StepUp == nil { // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return AgentUpdateScope(id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, err := h.AgentUpdates.Request(r.Context(), p, id)
		if err != nil {
			h.failAgentUpdate(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusAccepted, AgentUpdateView(req))
	})).ServeHTTP(w, r)
}

func (h *Handler) agentUpdateBulk(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body AgentUpdateBulkRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := h.AgentUpdates.CheckBulk(p, body.RunnerIDs); err != nil { // before the step-up
		h.failAgentUpdate(w, err)
		return
	}
	if h.StepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	h.StepUp(func(*http.Request) string { return AgentUpdateAllScope }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		outs, err := h.AgentUpdates.RequestMany(r.Context(), p, body.RunnerIDs)
		if err != nil {
			h.failAgentUpdate(w, err)
			return
		}
		res := AgentUpdateBulkResult{Results: make([]AgentUpdateOutcomeView, 0, len(outs))}
		for _, o := range outs {
			v := AgentUpdateOutcomeView{RunnerID: o.RunnerID, Status: "requested", RequestID: o.RequestID, From: o.From, To: o.To}
			if o.Err != nil {
				v = AgentUpdateOutcomeView{RunnerID: o.RunnerID, Status: "refused", Error: agentUpdateCode(o.Err)}
			}
			res.Results = append(res.Results, v)
		}
		httpx.WriteJSON(w, http.StatusAccepted, res)
	})).ServeHTTP(w, r)
}

// agentUpdateCode is the error code of a per-runner refusal ("" for other errors).
func agentUpdateCode(err error) string {
	switch {
	case errors.Is(err, protocol.ErrAgentUpdateRequired):
		return "agent_update_required"
	case errors.Is(err, domain.ErrAgentCurrent):
		return "agent_current"
	case errors.Is(err, domain.ErrNoReleaseVersion):
		return "no_release_version"
	case errors.Is(err, domain.ErrInvalidTransition):
		return "invalid_transition"
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, domain.ErrAgentUpdateRunning):
		return "agent_update_running"
	}
	return ""
}

func (h *Handler) failAgentUpdate(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNoReleaseVersion):
		httpx.WriteError(w, http.StatusConflict, "no_release_version",
			"this Control Plane is a development build: it has no release to update agents to")
	case errors.Is(err, domain.ErrAgentCurrent):
		httpx.WriteError(w, http.StatusConflict, "agent_current", "the runner's agent is not older than the Control Plane")
	case errors.Is(err, domain.ErrAgentUpdateRunning):
		httpx.WriteError(w, http.StatusConflict, "agent_update_running",
			"an agent update of this runner is still running; wait for its outcome (at most 45 minutes)")
	case errors.Is(err, protocol.ErrAgentUpdateRequired):
		httpx.WriteError(w, http.StatusConflict, "agent_update_required",
			"this agent cannot update itself (started without --self-update or too old); re-run install.sh --upgrade on the server")
	default:
		h.fail(w, err)
	}
}
