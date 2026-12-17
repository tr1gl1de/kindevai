package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-480: the agents' decision requests and the owner's answers.

// DecisionOptionView is an option the owner may pick (the agent's text: render as plain text).
type DecisionOptionView struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
}

// DecisionView is one request. State: open | answered | expired | cancelled. Kind: choice | confirm (options confirm,
// deny). Question, labels and details are the agent's untrusted text: render as plain text.
type DecisionView struct {
	ID          string               `json:"id"`
	StepID      string               `json:"stepId"`
	StepKey     string               `json:"stepKey"`
	Attempt     int64                `json:"fence"`
	Kind        string               `json:"kind"`
	Question    string               `json:"question"`
	Options     []DecisionOptionView `json:"options"`
	Recommended string               `json:"recommended,omitempty"`
	State       string               `json:"state"`
	Answer      string               `json:"answer,omitempty"`
	AnsweredBy  string               `json:"answeredBy,omitempty"`
	Reason      string               `json:"reason,omitempty"`
	CreatedAt   time.Time            `json:"createdAt"`
	ExpiresAt   time.Time            `json:"expiresAt"`
	ClosedAt    *time.Time           `json:"closedAt,omitempty"`
}

// DecisionsView is GET /api/tasks/{id}/decisions: newest first; CanAnswer when the caller may answer an open one.
type DecisionsView struct {
	Decisions []DecisionView `json:"decisions"`
	CanAnswer bool           `json:"canAnswer"`
}

// AnswerDecisionRequest is POST /api/tasks/{id}/decisions/{decision}/answer: the id of one of the request's options.
type AnswerDecisionRequest struct {
	Option string `json:"option"`
}

func (h *Handler) registerDecisions(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/decisions", h.decisions)
	mux.HandleFunc("POST /api/tasks/{id}/decisions/{decision}/answer", h.answerDecision)
}

func decisionView(d domain.Decision) DecisionView {
	v := DecisionView{ID: d.ID, StepID: d.StepID, StepKey: d.StepKey, Attempt: d.Fence, Kind: string(d.Request.Kind),
		Question: d.Request.Question, Recommended: d.Request.Recommended, State: string(d.State), Answer: d.Choice,
		AnsweredBy: d.AnsweredBy, Reason: d.Reason, CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt, ClosedAt: d.ClosedAt,
		Options: make([]DecisionOptionView, 0, len(d.Request.Options))}
	for _, o := range d.Request.Options {
		v.Options = append(v.Options, DecisionOptionView(o))
	}
	return v
}

// decisionsFail words the decision requests' own refusals; the rest as the task API's.
func (h *Handler) decisionsFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrDecisionsUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "decisions_unavailable", "decision requests are not configured")
	case errors.Is(err, domain.ErrDecisionOption):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "not_an_option", Field: "option"})
	case errors.Is(err, domain.ErrDecisionClosed):
		httpx.WriteError(w, http.StatusConflict, "decision_closed", "the decision request was answered otherwise, expired or was cancelled")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) decisions(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	got, err := h.Service.TaskDecisions(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.decisionsFail(w, err)
		return
	}
	out := DecisionsView{Decisions: make([]DecisionView, 0, len(got.Decisions)), CanAnswer: got.CanAnswer}
	for _, d := range got.Decisions {
		out.Decisions = append(out.Decisions, decisionView(d))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) answerDecision(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req AnswerDecisionRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	d, _, err := h.Service.AnswerDecisionAs(r.Context(), p, r.PathValue("id"), r.PathValue("decision"), req.Option)
	if err != nil {
		h.decisionsFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, decisionView(d))
}
