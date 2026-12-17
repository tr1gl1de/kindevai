package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// ReworkRequest is the body of POST /api/tasks/{id}/review/rework (KIN-516): the revision and hash of the pending
// merge approval the Owner reviewed, and the required comment the agent is told (untrusted data to it).
// requestKey (8-64 of [A-Za-z0-9_-], optional) is the form's key; a second try finds nothing pending (409 not_ready),
// so a double click makes one round either way.
type ReworkRequest struct {
	PlanRevision int    `json:"planRevision"`
	PlanHash     string `json:"planHash"`
	Comment      string `json:"comment"`
	RequestKey   string `json:"requestKey,omitempty"`
}

// rework is the Owner's "Rework" on the review card. Like a rejection it grants nothing, so it needs no step-up.
func (h *Handler) rework(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req ReworkRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if requestkey.Valid(req.RequestKey) != nil {
		h.fail(w, &domain.ValidationError{Field: "requestKey", Code: "request_key_invalid"})
		return
	}
	a, err := h.Service.Rework(r.Context(), p, r.PathValue("id"),
		app.ReworkInput{Revision: req.PlanRevision, PlanHash: req.PlanHash, Comment: req.Comment})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, approvalView(a, ""))
}
