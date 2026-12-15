package httpapi

import (
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-398: the person's messages to the agent while the task works.

// AgentNoteView is a note and the attempt that read it (null: the next work attempt reads it).
type AgentNoteView struct {
	ID        string        `json:"id"`
	Author    string        `json:"author"`
	Text      string        `json:"text"` // untrusted: render as text
	CreatedAt time.Time     `json:"createdAt"`
	Read      *NoteReadView `json:"read"`
}

// NoteReadView names the work attempt whose prompt first carried a note; attempt 0 while the runner has not started it.
type NoteReadView struct {
	StepID    string    `json:"stepId"`
	StepTitle string    `json:"stepTitle"`
	Attempt   int       `json:"attempt"`
	At        time.Time `json:"at"`
}

// AgentNotesView is GET /api/tasks/{id}/notes.
type AgentNotesView struct {
	Notes           []AgentNoteView `json:"notes"`
	CanWrite        bool            `json:"canWrite"`
	MaxMessageChars int             `json:"maxMessageChars"`
}

// PostAgentNoteRequest is POST /api/tasks/{id}/notes.
type PostAgentNoteRequest struct {
	Text string `json:"text"`
}

func (h *Handler) registerAgentNotes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/notes", h.agentNotes)
	mux.HandleFunc("POST /api/tasks/{id}/notes", h.postAgentNote)
}

func (h *Handler) agentNotes(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	got, err := h.Service.TaskAgentNotes(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	out := AgentNotesView{Notes: make([]AgentNoteView, 0, len(got.Notes)), CanWrite: got.CanWrite, MaxMessageChars: got.Limits.MaxMessageChars}
	for _, n := range got.Notes {
		v := AgentNoteView{ID: n.Note.ID, Author: n.Note.Author, Text: n.Note.Text, CreatedAt: n.Note.CreatedAt}
		if n.Read != nil {
			v.Read = &NoteReadView{StepID: n.Read.StepID, StepTitle: n.Read.StepTitle, Attempt: n.Read.Attempt, At: n.Read.At}
		}
		out.Notes = append(out.Notes, v)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) postAgentNote(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PostAgentNoteRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	n, err := h.Service.PostAgentNote(r.Context(), p, r.PathValue("id"), req.Text)
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, AgentNoteView{ID: n.ID, Author: n.Author, Text: n.Text, CreatedAt: n.CreatedAt})
}
