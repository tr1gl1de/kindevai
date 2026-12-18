package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ToolCallView is one tool call of the agent (KIN-497): the tool, a one-line summary of what it was given, the input and
// the output (bounded), status running | done | failed (absent: the turn ended without a result) and durationMs once
// it ended. Every string is the runner's untrusted text, masked: render it as text only.
type ToolCallView struct {
	ID         string    `json:"id,omitempty"`
	Tool       string    `json:"tool"`
	Summary    string    `json:"summary,omitempty"`
	Input      string    `json:"input,omitempty"`
	Output     string    `json:"output,omitempty"`
	Status     string    `json:"status,omitempty"`
	At         time.Time `json:"at"`
	DurationMs *int64    `json:"durationMs,omitempty"`
}

// ToolCallsView are a turn's or an attempt's newest calls, oldest first; earlier: older ones were left out.
type ToolCallsView struct {
	Calls   []ToolCallView `json:"calls"`
	Earlier bool           `json:"earlier,omitempty"`
}

func toolCallsView(c domain.ToolCalls) ToolCallsView {
	out := ToolCallsView{Calls: make([]ToolCallView, 0, len(c.Calls)), Earlier: c.Earlier}
	for _, x := range c.Calls {
		v := ToolCallView{ID: x.ID, Tool: x.Tool, Summary: x.Summary, Input: x.Input, Output: x.Output, Status: string(x.Status), At: x.At}
		if x.Ended {
			ms := x.Duration.Milliseconds()
			v.DurationMs = &ms
		}
		out.Calls = append(out.Calls, v)
	}
	return out
}

// toolCallsPtr is toolCallsView of a turn's calls; nil when it has none.
func toolCallsPtr(c *domain.ToolCalls) *ToolCallsView {
	if c == nil || len(c.Calls) == 0 {
		return nil
	}
	v := toolCallsView(*c)
	return &v
}

// attemptTools is GET /api/tasks/{id}/steps/{step}/attempts/{fence}/tools (KIN-497): the attempt's newest tool calls for
// whoever may read its log. The task talk polls it while the attempt runs.
func (h *Handler) attemptTools(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	fence, ok := nonNegative(w, "fence", r.PathValue("fence"))
	if !ok {
		return
	}
	c, err := h.Service.AttemptTools(r.Context(), p, r.PathValue("id"), r.PathValue("step"), fence)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toolCallsView(c)) // Cache-Control: no-store
}

// ToolCallsOf is the JSON view of calls for another context's live endpoint (KIN-539); nil when there are none.
func ToolCallsOf(c *domain.ToolCalls) *ToolCallsView { return toolCallsPtr(c) }
