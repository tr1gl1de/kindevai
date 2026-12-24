package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-417: the task chat — ask the agent about a task in any state.

// ChatTurnView is a question's current turn: QUEUED | RUNNING | ANSWERED | FAILED | CANCELLED; number counts its sends.
type ChatTurnView struct {
	ID        string     `json:"id"`
	State     string     `json:"state"`
	Number    int        `json:"number"`
	Reason    string     `json:"reason,omitempty"` // FAILED: why
	Agent     string     `json:"agent,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
}

// ChatMessageView is a question (role user, with its turn) or an answer (role assistant). text is untrusted: render it
// as text or sanitised Markdown.
type ChatMessageView struct {
	ID        string        `json:"id"`
	Role      string        `json:"role"`
	Author    string        `json:"author"`
	Text      string        `json:"text"`
	ReplyTo   string        `json:"replyTo,omitempty"`
	Agent     string        `json:"agent,omitempty"`
	Model     string        `json:"model,omitempty"`
	Usage     *UsageView    `json:"usage,omitempty"`
	WorkMs    int64         `json:"workMs,omitempty"`
	CreatedAt time.Time     `json:"createdAt"`
	Turn      *ChatTurnView `json:"turn,omitempty"`
	// FreshSession: an answer the CLI wrote in a fresh session, the one to resume being gone (KIN-421).
	FreshSession bool `json:"freshSession,omitempty"`
	// Tools are the tool calls of the turn that wrote an answer (KIN-497; the newest answers only).
	Tools *ToolCallsView `json:"tools,omitempty"`
}

// ChatWaitView says why the active turn is QUEUED: no_runner | no_agent | cli_limit | busy.
type ChatWaitView struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// TaskChatView is GET /api/tasks/{id}/chat.
type TaskChatView struct {
	Messages        []ChatMessageView `json:"messages"`
	Earlier         bool              `json:"earlier"` // older messages exist: ?before=<id of the first> gives the page before these
	Active          *ChatTurnView     `json:"active"`  // the task's QUEUED or RUNNING turn (one at a time)
	Wait            *ChatWaitView     `json:"wait"`    // null: nothing waits, or a runner can take it now
	CanAsk          bool              `json:"canAsk"`
	MaxMessageChars int               `json:"maxMessageChars"`
	// Review is the review card while the merge into dev waits for the Owner (KIN-516); null otherwise.
	Review *ReviewCardView `json:"review"`
}

// TaskChatPostedView answers an ask or a retry.
type TaskChatPostedView struct {
	Message ChatMessageView `json:"message"`
	Wait    *ChatWaitView   `json:"wait"`
}

// AskTaskChatRequest is POST /api/tasks/{id}/chat/messages. requestKey (8–64 of [A-Za-z0-9_-], optional) makes a
// retry of the same submission get the first question.
type AskTaskChatRequest struct {
	Text       string `json:"text"`
	RequestKey string `json:"requestKey,omitempty"`
}

func (h *Handler) registerTaskChat(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/chat", h.taskChat)
	mux.HandleFunc("POST /api/tasks/{id}/chat/messages", h.askTaskChat)
	mux.HandleFunc("POST /api/tasks/{id}/chat/messages/{msg}/retry", h.retryTaskChat)
	mux.HandleFunc("POST /api/tasks/{id}/chat/messages/{msg}/cancel", h.cancelTaskChat)
	mux.HandleFunc("GET /api/tasks/{id}/chat/turns/{turn}/live", h.taskChatLive)
}

// ChatLiveAnswerView is the part of a running turn's answer written so far (KIN-420): state text | waiting | none |
// ended | off. Text is the model's untrusted text, masked: render it as text or sanitised Markdown, never as HTML. It
// starts at from (later than after= when the older part is gone); ask on with after=next.
type ChatLiveAnswerView struct {
	State string `json:"state"`
	Text  string `json:"text,omitempty"`
	From  int64  `json:"from"`
	Next  int64  `json:"next"`
}

// ChatLiveView is GET /api/tasks/{id}/chat/turns/{turn}/live?after=&thinkingAfter=&toolsAfter= (KIN-420, KIN-540): the turn, the answer as
// it is written and the thinking apart (fold it), live only. Once the turn is not RUNNING both are "ended" and the
// stored answer in GET /api/tasks/{id}/chat is the one that counts. Clients poll at most once a second (the runner
// sends about once a second); faster polling per user is refused with 429 rate_limited.
type ChatLiveView struct {
	Turn     ChatTurnView       `json:"turn"`
	Answer   ChatLiveAnswerView `json:"answer"`
	Thinking ThinkingView       `json:"thinking"`
	Tools    *ToolCallsView     `json:"tools,omitempty"` // KIN-497: the turn's tool calls; KIN-540: those after toolsAfter
	// ToolsNext is what to send as toolsAfter next (KIN-540): a log place, not a count or a time.
	// Merge calls by id: a call sent before may come again with its result.
	ToolsNext int64 `json:"toolsNext"`
	// ToolsCapped: more calls wait, cut by the size cap; the next read has them, oldest first.
	ToolsCapped bool `json:"toolsCapped,omitempty"`
}

func (h *Handler) taskChatLive(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.LiveLimiter != nil && !h.LiveLimiter.Allow(p.UserID) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "poll the live answer at most once a second")
		return
	}
	after, ok := nonNegative(w, "after", r.URL.Query().Get("after"))
	if !ok {
		return
	}
	thinkingAfter, ok := nonNegative(w, "thinkingAfter", r.URL.Query().Get("thinkingAfter"))
	if !ok {
		return
	}
	toolsAfter, ok := nonNegative(w, "toolsAfter", r.URL.Query().Get("toolsAfter"))
	if !ok {
		return
	}
	l, err := h.Service.TaskChatLiveFrom(r.Context(), p, r.PathValue("id"), r.PathValue("turn"),
		app.LiveCursors{Answer: after, Thinking: thinkingAfter, Tools: toolsAfter})
	if err != nil {
		h.chatFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ChatLiveView{Turn: *chatTurnView(l.Turn), Answer: ChatLiveAnswerView(l.Answer),
		Thinking: ThinkingView(l.Thinking), Tools: toolCallsPtr(l.Tools), ToolsNext: l.ToolsNext, ToolsCapped: l.ToolsCapped}) // Cache-Control: no-store
}

// chatFail words the chat's own refusals; limits as the plan chat's; the rest as the task API's.
func (h *Handler) chatFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrTaskChatUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "chat_unavailable", "the task chat is not configured")
	case errors.Is(err, domain.ErrInvalidTransition):
		httpx.WriteError(w, http.StatusConflict, "invalid_state", "the question's turn does not allow this now")
	case errors.Is(err, app.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "only the project's members ask; only the asker or a manager takes a question back")
	default:
		h.discussionFail(w, err)
	}
}

func chatTurnView(c domain.ChatTurn) *ChatTurnView {
	return &ChatTurnView{ID: c.ID, State: string(c.State), Number: c.Number, Reason: c.Reason, Agent: c.Agent,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, StartedAt: c.StartedAt, EndedAt: c.EndedAt}
}

func chatMessageView(m domain.ChatMessage, turn *domain.ChatTurn) ChatMessageView {
	v := ChatMessageView{ID: m.ID, Role: string(m.Role), Author: m.Author, Text: m.Text, ReplyTo: m.ReplyTo, Agent: m.Agent,
		Model: m.Model, WorkMs: m.Work.Milliseconds(), CreatedAt: m.CreatedAt, FreshSession: m.FreshSession}
	if m.Role == domain.RoleAssistant {
		v.Usage = usageView(m.Usage)
	}
	if turn != nil {
		v.Turn = chatTurnView(*turn)
	}
	return v
}

func chatWaitView(w domain.ChatWait, detail string) *ChatWaitView {
	if w == domain.ChatWaitNone {
		return nil
	}
	return &ChatWaitView{Code: string(w), Detail: detail}
}

func (h *Handler) taskChat(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	th, err := h.Service.TaskChatPage(r.Context(), p, r.PathValue("id"), r.URL.Query().Get("before"))
	if err != nil {
		h.chatFail(w, err)
		return
	}
	out := TaskChatView{Messages: make([]ChatMessageView, 0, len(th.Messages)), Earlier: th.Earlier, Wait: chatWaitView(th.Wait, th.WaitDetail),
		CanAsk: th.CanAsk, MaxMessageChars: th.Limits.MaxMessageChars, Review: reviewCardView(th.Review, p.Owner)}
	for _, e := range th.Messages {
		v := chatMessageView(e.Message, e.Turn)
		v.Tools = toolCallsPtr(e.Tools)
		out.Messages = append(out.Messages, v)
	}
	if th.Active != nil {
		out.Active = chatTurnView(*th.Active)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) askTaskChat(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req AskTaskChatRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	got, err := h.Service.AskTaskChat(r.Context(), p, r.PathValue("id"), req.Text, req.RequestKey)
	if err != nil {
		h.chatFail(w, err)
		return
	}
	code := http.StatusAccepted
	if got.Replayed {
		code = http.StatusOK
	}
	httpx.WriteJSON(w, code, TaskChatPostedView{Message: chatMessageView(got.Message, &got.Turn), Wait: chatWaitView(got.Wait, got.WaitDetail)})
}

func (h *Handler) retryTaskChat(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	got, err := h.Service.RetryTaskChat(r.Context(), p, r.PathValue("id"), r.PathValue("msg"))
	if err != nil {
		h.chatFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, TaskChatPostedView{Message: chatMessageView(got.Message, &got.Turn), Wait: chatWaitView(got.Wait, got.WaitDetail)})
}

func (h *Handler) cancelTaskChat(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	turn, err := h.Service.CancelTaskChat(r.Context(), p, r.PathValue("id"), r.PathValue("msg"))
	if err != nil {
		h.chatFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, chatTurnView(turn))
}
