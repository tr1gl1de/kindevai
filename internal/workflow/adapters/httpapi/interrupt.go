package httpapi

import (
	"errors"
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-532: the person's message to a working task, read now.

// InterruptRequest is POST /api/tasks/{id}/interrupt.
type InterruptRequest struct {
	// Message is what the agent reads when it resumes (untrusted text; the note's length and hourly limits apply).
	Message string `json:"message"`
	// RequestKey (optional, as for a note): a retry of the same submission stops nothing twice (200 instead of 202).
	RequestKey string `json:"requestKey,omitempty"`
}

// InterruptView answers it: the note that carries the message and the steps whose attempts were asked to stop.
type InterruptView struct {
	Note  AgentNoteView `json:"note"`
	Steps []string      `json:"steps"`
}

func (h *Handler) registerInterrupt(mux httpx.Router) {
	mux.HandleFunc("POST /api/tasks/{id}/interrupt", h.interruptTask)
}

func (h *Handler) interruptTask(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req InterruptRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	got, err := h.Service.InterruptTask(r.Context(), p, r.PathValue("id"), req.Message, req.RequestKey)
	switch {
	case errors.Is(err, app.ErrNotInterruptible):
		httpx.WriteError(w, http.StatusConflict, "not_interruptible", "no agent is running on this task right now: there is nothing to interrupt")
		return
	case err != nil:
		h.notesFail(w, err)
		return
	}
	status := http.StatusAccepted // the runner stops the attempt at its next safe point
	if got.Replayed {
		status = http.StatusOK
	}
	steps := got.Steps
	if steps == nil {
		steps = []string{}
	}
	httpx.WriteJSON(w, status, InterruptView{Note: AgentNoteView{ID: got.Note.ID, Author: got.Note.Author, Text: got.Note.Text,
		CreatedAt: got.Note.CreatedAt}, Steps: steps})
}
