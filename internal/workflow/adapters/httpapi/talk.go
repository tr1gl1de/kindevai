package httpapi

import (
	"errors"
	"net/http"
	"strconv"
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

// TalkView is GET /api/tasks/{id}/talk: what the reader's next message does. kind: question (an agent answers, nothing
// changes) | note (an agent reads it at its next attempt) | plan (the planner answers and may change the plan) | "" (the
// reader may not write). because, for a question of someone who may steer the task: plan_limit | note_limit | merge_waits.
type TalkView struct {
	Kind            string `json:"kind"`
	Because         string `json:"because,omitempty"`
	MaxMessageChars int    `json:"maxMessageChars"`
	// Messages are those of the plan discussion or the notes; absent for a question (its number has no limit).
	Messages *TalkBudgetView `json:"messages,omitempty"`
	// Hour are the reader's messages of every kind, over all tasks, in the last hour.
	Hour          TalkBudgetView `json:"hour"`
	RetryAfterSec int64          `json:"retryAfterSec,omitempty"` // the hour is used up
}

// SayRequest is POST /api/tasks/{id}/talk/messages. as is the kind the person was shown; when a message would be another
// kind by now nothing is stored (409 talk_moved). requestKey counts over all kinds; attachments go with a plan message only.
type SayRequest struct {
	As          string   `json:"as"`
	Text        string   `json:"text"`
	RequestKey  string   `json:"requestKey,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
}

// SaidView answers it: the stored message under the name of its kind (202), or the one the same request key stored (200).
type SaidView struct {
	Kind     string              `json:"kind"`
	Question *TaskChatPostedView `json:"question,omitempty"`
	Note     *AgentNoteView      `json:"note,omitempty"`
	Plan     *MessageView        `json:"plan,omitempty"`
}

// TalkMovedBody is the 409: what a message would be now.
type TalkMovedBody struct {
	Error   string `json:"error"` // talk_moved
	Message string `json:"message"`
	Now     string `json:"now"`
	Because string `json:"because,omitempty"`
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
	out := TalkView{Kind: string(t.Kind), Because: string(t.Because), MaxMessageChars: t.MaxMessageChars, Hour: TalkBudgetView(t.Hour),
		RetryAfterSec: int64(t.RetryAfter / time.Second)}
	if t.Messages != (app.TalkBudget{}) {
		b := TalkBudgetView(t.Messages)
		out.Messages = &b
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
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid_kind", "as is question, note or plan")
		return
	}
	got, err := h.Service.SayInTalk(r.Context(), p, r.PathValue("id"), as, req.Text, req.RequestKey, req.Attachments...)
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
	case domain.TalkNote:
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
			Because: string(moved.Because)})
	case errors.Is(err, app.ErrTalkFiles):
		httpx.WriteError(w, http.StatusUnprocessableEntity, "files_with_plan_only", "only a message about the plan carries files")
	case errors.Is(err, app.ErrAttachmentsUnavailable), errors.As(err, new(*domain.AttachmentError)):
		h.attachmentFail(w, err)
	default:
		h.chatFail(w, err)
	}
}

// newestAsked is ?limit=, how many of the newest messages the reader wants; 0 (none given, or nonsense) is the usual number.
func newestAsked(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
