package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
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
	// AnswerText is the owner's answer in their own words instead of an option (KIN-515): plain text.
	AnswerText string `json:"answerText,omitempty"`
	AnsweredBy string `json:"answeredBy,omitempty"`
	// Auto: nobody answered; the agent's recommended option was taken by the Owner's setting (KIN-482).
	Auto      bool       `json:"auto"`
	Reason    string     `json:"reason,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
}

// DecisionsView is GET /api/tasks/{id}/decisions: newest first; CanAnswer when the caller may answer an open one.
type DecisionsView struct {
	Decisions []DecisionView `json:"decisions"`
	CanAnswer bool           `json:"canAnswer"`
}

// AnswerDecisionRequest is POST /api/tasks/{id}/decisions/{decision}/answer: the id of one of the request's options, or
// (KIN-515, a choice only) the owner's own words as plain text; exactly one of the two.
type AnswerDecisionRequest struct {
	Option string `json:"option,omitempty"`
	Text   string `json:"text,omitempty"`
}

func (h *Handler) registerDecisions(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/decisions", h.decisions)
	mux.HandleFunc("POST /api/tasks/{id}/decisions/{decision}/answer", h.answerDecision)
}

func decisionView(d domain.Decision) DecisionView {
	v := DecisionView{ID: d.ID, StepID: d.StepID, StepKey: d.StepKey, Attempt: d.Fence, Kind: string(d.Request.Kind),
		Question: d.Request.Question, Recommended: d.Request.Recommended, State: string(d.State), Answer: d.Choice, AnswerText: d.Text,
		AnsweredBy: d.AnsweredBy, Auto: d.Auto, Reason: d.Reason, CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt, ClosedAt: d.ClosedAt,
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
	case errors.Is(err, domain.ErrDecisionAnswer):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "invalid_answer", Field: "text"})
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
	id, decision := r.PathValue("id"), r.PathValue("decision")
	if (req.Option == "") == (req.Text == "") {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "option_or_text", Field: "option"})
		return
	}
	// The step-up of an owner's words is bound to those very words: another text needs another confirmation.
	choice := req.Option
	if req.Text != "" {
		choice = textChoice(req.Text)
	}
	answer := func(w http.ResponseWriter, r *http.Request) {
		var d domain.Decision
		var err error
		if req.Text != "" {
			d, _, err = h.Service.AnswerDecisionTextAs(r.Context(), p, id, decision, req.Text)
		} else {
			d, _, err = h.Service.AnswerDecisionAs(r.Context(), p, id, decision, req.Option)
		}
		if err != nil {
			h.decisionsFail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, decisionView(d))
	}
	// KIN-480 review: the owner's choice steers the agent like an approval: on an L2 task it needs an approval's
	// step-up, on an L3 task a single-use one bound to this request and option. A refusal comes first.
	var risk domain.Risk
	var err error
	if req.Text != "" {
		risk, err = h.Service.CheckAnswerDecisionTextAs(r.Context(), p, id, decision, req.Text)
	} else {
		risk, err = h.Service.CheckAnswerDecisionAs(r.Context(), p, id, decision, req.Option)
	}
	switch {
	case err != nil:
		h.decisionsFail(w, err)
	case risk != domain.RiskL2 && risk != domain.RiskL3:
		answer(w, r)
	case h.StepUp == nil: // fail closed
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
	default:
		scope := DecisionScope(decision, choice)
		if risk == domain.RiskL3 {
			scope = DecisionL3Scope(decision, choice)
		}
		h.StepUp(func(*http.Request) string { return scope }, http.HandlerFunc(answer)).ServeHTTP(w, r)
	}
}

// textChoice names an answer in the owner's own words for a step-up scope: "text:" and a digest of the trimmed text
// (an option id never contains a colon), so a confirmation covers exactly the words the owner saw.
func textChoice(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return "text:" + hex.EncodeToString(sum[:8])
}

// DecisionScope is the step-up scope of answering a decision request of an L2 task with option (sensitive, the
// approvals' family: one confirmation covers the owner's approvals and answers for a few minutes).
func DecisionScope(decisionID, option string) string {
	return "decision:" + stepupscope.Target(decisionID, option)
}

// DecisionL3Scope is the step-up scope of answering a decision request of an L3 task (dangerous: single use, this
// request and option only).
func DecisionL3Scope(decisionID, option string) string {
	return "decision_critical:" + stepupscope.Target(decisionID, option)
}
