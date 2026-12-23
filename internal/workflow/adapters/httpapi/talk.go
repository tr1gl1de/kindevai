package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-435: the one talk about a task: what the next message does, and the message itself.

// TalkBudgetView is how much of a limit is used.
type TalkBudgetView struct {
	Used int `json:"used"`
	Max  int `json:"max"`
}

// TalkModeView is a kind the reader can choose for the next message. because: why it cannot be chosen now (plan_limit |
// note_limit | merge_waits | no_right | no_plan | over | nothing), absent when it can.
type TalkModeView struct {
	Kind            string          `json:"kind"` // question | note | plan | interrupt
	Because         string          `json:"because,omitempty"`
	MaxMessageChars int             `json:"maxMessageChars"`
	Messages        *TalkBudgetView `json:"messages,omitempty"`
	Stops           []TalkStopView  `json:"stops,omitempty"` // interrupt: the attempts it would stop now
}

// TalkStopView is an attempt an interrupt stops: fence tells which one of the step, title is untrusted text.
type TalkStopView struct {
	StepID string `json:"stepId"`
	Fence  int64  `json:"fence"`
	Title  string `json:"title,omitempty"`
}

func stopViews(stops []domain.TalkStop) []TalkStopView {
	out := make([]TalkStopView, 0, len(stops))
	for _, s := range stops {
		out = append(out, TalkStopView{StepID: s.StepID, Fence: s.Fence, Title: s.Title})
	}
	return out
}

// TalkInterruptedView is what an interrupt did (InterruptView without the note).
type TalkInterruptedView struct {
	Status string   `json:"status"`
	Steps  []string `json:"steps"`
}

// TalkView is GET /api/tasks/{id}/talk: what the reader's next message does. kind: question (an agent answers, nothing
// changes) | note (an agent reads it at its next attempt) | plan (the planner answers and may change the plan) | "" (the
// reader may not write). because, for a question of someone who may steer the task: plan_limit | note_limit | merge_waits.
// modes are the kinds the person can choose from instead (KIN-422), empty for who may not write.
type TalkView struct {
	Kind            string         `json:"kind"`
	Because         string         `json:"because,omitempty"`
	Modes           []TalkModeView `json:"modes"`
	MaxMessageChars int            `json:"maxMessageChars"`
	// Messages are those of the plan discussion or the notes; absent for a question (its number has no limit).
	Messages *TalkBudgetView `json:"messages,omitempty"`
	// Hour are the reader's messages of every kind, over all tasks, in the last hour.
	Hour          TalkBudgetView `json:"hour"`
	RetryAfterSec int64          `json:"retryAfterSec,omitempty"` // the hour is used up
}

// SayRequest is POST /api/tasks/{id}/talk/messages. as is the kind the person was shown or chose; when a message cannot be
// that by now nothing is stored (409 talk_moved). requestKey counts over all kinds; attachments go with a plan message only.
type SayRequest struct {
	As          string   `json:"as"`
	Text        string   `json:"text"`
	RequestKey  string   `json:"requestKey,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	// Stops: an interrupt's attempts as the person confirmed them (TalkModeView.Stops); when it would stop others by now,
	// nothing is stored or stopped (409 talk_moved, now "interrupt", stops the new ones).
	Stops []TalkStopView `json:"stops,omitempty"`
}

// SaidView answers it: the stored message under the name of its kind (202), or the one the same request key stored (200).
type SaidView struct {
	Kind     string              `json:"kind"`
	Question *TaskChatPostedView `json:"question,omitempty"`
	Note     *AgentNoteView      `json:"note,omitempty"`
	Plan     *MessageView        `json:"plan,omitempty"`
	// Interrupted stands beside the note of an interrupt.
	Interrupted *TalkInterruptedView `json:"interrupted,omitempty"`
}

// TalkMovedBody is the 409: what a message would be now.
type TalkMovedBody struct {
	Error   string         `json:"error"` // talk_moved
	Message string         `json:"message"`
	Now     string         `json:"now"`
	Because string         `json:"because,omitempty"`
	Stops   []TalkStopView `json:"stops,omitempty"` // now "interrupt": what it would stop
}

func (h *Handler) registerTalk(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/talk", h.talk)
	mux.HandleFunc("POST /api/tasks/{id}/talk/messages", h.say)
}

func (h *Handler) talk(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	t, err := h.Service.TaskTalk(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.chatFail(w, err)
		return
	}
	budget := func(b app.TalkBudget) *TalkBudgetView {
		if b == (app.TalkBudget{}) {
			return nil
		}
		v := TalkBudgetView(b)
		return &v
	}
	out := TalkView{Kind: string(t.Kind), Because: string(t.Because), MaxMessageChars: t.MaxMessageChars, Hour: TalkBudgetView(t.Hour),
		RetryAfterSec: int64(t.RetryAfter / time.Second), Messages: budget(t.Messages), Modes: make([]TalkModeView, 0, len(t.Modes))}
	for _, m := range t.Modes {
		out.Modes = append(out.Modes, TalkModeView{Kind: string(m.Kind), Because: string(m.Because), MaxMessageChars: m.MaxMessageChars,
			Messages: budget(m.Messages), Stops: stopViews(m.Stops)})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) say(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req SayRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	as := domain.TalkKind(req.As)
	if !as.Valid() {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid_kind", "as is question, note, plan or interrupt")
		return
	}
	var got app.TalkSaid
	var err error
	if as == domain.TalkInterrupt {
		confirmed := make([]domain.TalkStop, 0, len(req.Stops))
		for _, s := range req.Stops {
			confirmed = append(confirmed, domain.TalkStop{StepID: s.StepID, Fence: s.Fence})
		}
		got, err = h.Service.InterruptInTalk(r.Context(), p, r.PathValue("id"), req.Text, req.RequestKey, confirmed)
	} else {
		got, err = h.Service.SayInTalk(r.Context(), p, r.PathValue("id"), as, req.Text, req.RequestKey, req.Attachments...)
	}
	if err != nil {
		h.sayFail(w, err)
		return
	}
	out := SaidView{Kind: string(got.Kind)}
	switch got.Kind {
	case domain.TalkPlan:
		v := messageView(got.Message)
		v.RequestKey = got.Message.RequestKey
		if len(req.Attachments) > 0 || got.Replayed {
			list, err := h.Service.MessageAttachments(r.Context(), got.Message.ID)
			if err != nil {
				h.fail(w, err)
				return
			}
			v.Attachments = attachmentViews(list, h.now())
		}
		out.Plan = &v
	case domain.TalkNote, domain.TalkInterrupt:
		if got.Kind == domain.TalkInterrupt {
			out.Interrupted = &TalkInterruptedView{Status: got.Interrupted.Status, Steps: append([]string{}, got.Interrupted.Steps...)}
		}
		n := got.Note
		out.Note = &AgentNoteView{ID: n.ID, Author: n.Author, Text: n.Text, CreatedAt: n.CreatedAt, RequestKey: n.RequestKey}
	default:
		q := got.Question
		out.Question = &TaskChatPostedView{Message: chatMessageView(q.Message, &q.Turn), Wait: chatWaitView(q.Wait, q.WaitDetail)}
	}
	code := http.StatusAccepted
	if got.Replayed {
		code = http.StatusOK
	}
	httpx.WriteJSON(w, code, out)
}

func (h *Handler) sayFail(w http.ResponseWriter, err error) {
	var moved *domain.TalkMoved
	switch {
	case errors.As(err, &moved):
		httpx.WriteJSON(w, http.StatusConflict, TalkMovedBody{Error: "talk_moved", Message: err.Error(), Now: string(moved.Now),
			Because: string(moved.Because), Stops: stopViews(moved.Stops)})
	case errors.Is(err, app.ErrTalkFiles):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "files_with_plan_only", "only a message about the plan carries files")
	case errors.Is(err, app.ErrAttachmentsUnavailable), errors.As(err, new(*domain.AttachmentError)):
		h.attachmentFail(w, err)
	default:
		h.chatFail(w, err)
	}
}
