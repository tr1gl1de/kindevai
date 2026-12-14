package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// Reading a project's other repositories (KIN-329): GET and PUT /api/projects/{id}/read-access, Owner only. Turning it on
// needs a fresh step-up; turning it off takes effect at once without one.

// ReadAccessScope is the step-up scope of turning it on.
func ReadAccessScope(projectID string) string { return "read_access:" + projectID }

// ReadAccess is the switch; setAt is null when it was never set.
type ReadAccess struct {
	Enabled      bool               `json:"enabled"`
	SetBy        string             `json:"setBy"`
	SetAt        *time.Time         `json:"setAt"`
	Repositories int                `json:"repositories"`
	Public       []string           `json:"public"` // public repositories next to ones that are not
	Runners      []ReadAccessRunner `json:"runners"`
}

// ReadAccessRunner is a runner of the project: supported is false for an agent that must be updated first; strict says its
// AI CLIs run in the strict sandbox.
type ReadAccessRunner struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Supported bool   `json:"supported"`
	Strict    bool   `json:"strict"`
}

// ReadAccessRequest is the body of PUT.
type ReadAccessRequest struct {
	Enabled bool `json:"enabled"`
}

func writeReadAccess(w http.ResponseWriter, v app.ReadAccessView) {
	out := ReadAccess{Enabled: v.Enabled, SetBy: v.By, Repositories: v.Repositories, Public: append([]string{}, v.Public...),
		Runners: make([]ReadAccessRunner, 0, len(v.Runners))}
	if !v.At.IsZero() {
		out.SetAt = &v.At
	}
	for _, r := range v.Runners {
		out.Runners = append(out.Runners, ReadAccessRunner(r))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) readAccess(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Service.ReadAccess(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeReadAccess(w, v)
}

func (h *Handler) setReadAccess(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	var req ReadAccessRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if _, err := h.Service.ReadAccess(r.Context(), p, id); err != nil { // before the step-up: a refusal keeps the grant
		h.fail(w, err)
		return
	}
	set := func(w http.ResponseWriter, r *http.Request) {
		v, err := h.Service.SetReadAccess(r.Context(), p, id, req.Enabled)
		if err != nil {
			h.fail(w, err)
			return
		}
		writeReadAccess(w, v)
	}
	switch {
	case !req.Enabled:
		set(w, r)
	case h.StepUp == nil: // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
	default:
		h.StepUp(func(*http.Request) string { return ReadAccessScope(id) }, http.HandlerFunc(set)).ServeHTTP(w, r)
	}
}
