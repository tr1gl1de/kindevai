package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-487: what became of the tracker actions the agent asked for (KIN-477).

// maxTrackerTextRunes is how much of an action's comment the API returns.
const maxTrackerTextRunes = 200

// TrackerActionView is one action. Kind, Issue, Stage, Commit and Text are the agent's untrusted text: render as plain
// text. Status: applied | rejected | pending; Reason a stable code (the web translates it). CommitURL is set only for a
// commit that is a hex SHA of a GitHub repository.
type TrackerActionView struct {
	StepID    string    `json:"stepId,omitempty"`
	Kind      string    `json:"kind"`
	Issue     string    `json:"issue,omitempty"`
	Stage     string    `json:"stage,omitempty"`
	Commit    string    `json:"commit,omitempty"`
	CommitURL string    `json:"commitUrl,omitempty"`
	Text      string    `json:"text,omitempty"`
	TextCut   bool      `json:"textCut,omitempty"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// TrackerActionsView is GET /api/tasks/{id}/tracker-actions, oldest first.
type TrackerActionsView struct {
	Actions []TrackerActionView `json:"actions"`
}

func (h *Handler) registerTrackerActions(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/tracker-actions", h.trackerActions)
}

func (h *Handler) trackerActions(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	got, err := h.Service.TaskTrackerActions(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := TrackerActionsView{Actions: make([]TrackerActionView, 0, len(got))}
	for _, o := range got {
		out.Actions = append(out.Actions, trackerActionView(o))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func trackerActionView(o domain.TrackerOutcome) TrackerActionView {
	clean := domain.CleanAgentText
	v := TrackerActionView{StepID: o.StepID, Kind: clean(o.Kind), Issue: clean(o.Issue), Stage: clean(o.Stage), Commit: clean(o.Commit), Text: clean(o.Text),
		Status: o.Status, Reason: o.Reason, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt}
	if r := []rune(v.Text); len(r) > maxTrackerTextRunes {
		v.Text, v.TextCut = string(r[:maxTrackerTextRunes]), true
	}
	v.CommitURL = domain.CommitURL(o.Repository, v.Commit)
	return v
}
