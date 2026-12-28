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

// The plan discussion API (KIN-43): the thread of a task, a new message (202: the AI answers asynchronously; poll
// the thread), sending a FAILED message again, and the limits (the Owner changes them). Texts are untrusted: the UI
// renders them as text. Error codes, limit codes and notice codes are worded by the UI in English or Russian.

// MessageView is one discussion message.
type MessageView struct {
	ID           string `json:"id"`
	Role         string `json:"role"` // user | assistant | system
	Author       string `json:"author"`
	PlanRevision int    `json:"planRevision"`
	Text         string `json:"text"`
	Status       string `json:"status"` // PENDING | DELIVERED | ANSWERED | FAILED | CANCELLED
	Reason       string `json:"reason,omitempty"`
	Notice       string `json:"notice,omitempty"`   // system: revision_created | plan_rejected | plan_outdated | plan_not_applied
	Revision     int    `json:"revision,omitempty"` // revision_created: the new revision
	// Details of a task notice (conflict_resolved | conflict_stopped, KIN-389): what the UI words in the reader's language.
	Details     map[string]string `json:"details,omitempty"`
	ReplyTo     string            `json:"replyTo,omitempty"`
	Agent       string            `json:"agent,omitempty"`
	Model       string            `json:"model,omitempty"`
	Usage       *UsageView        `json:"usage,omitempty"`
	WorkMs      int64             `json:"workMs,omitempty"`
	DeliveredAt *time.Time        `json:"deliveredAt,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
	// Attachments are the files a user message carries (KIN-123).
	Attachments []AttachmentView `json:"attachments,omitempty"`
	// Artifacts are the files an answer's turn returned (KIN-131).
	Artifacts []ArtifactView `json:"artifacts,omitempty"`
	// Tools are the tool calls of the turn that wrote an answer (KIN-497; the newest answers only).
	Tools *ToolCallsView `json:"tools,omitempty"`
	// RequestKey is the asker's own draft key (KIN-620): with it a client tells that a message whose answer was lost
	// arrived, though the stored text is cleaned. Never another person's.
	RequestKey string `json:"requestKey,omitempty"`
}

// LimitsView is the discussion limits.
type LimitsView struct {
	MaxMessageChars    int   `json:"maxMessageChars"`
	MaxMessagesPerPlan int   `json:"maxMessagesPerPlan"`
	MaxMessagesPerHour int   `json:"maxMessagesPerHour"`
	AnswerTimeoutSec   int64 `json:"answerTimeoutSec"`
	// The task chat's per-answer cap (KIN-417); 0 or absent in a PUT keeps the stored value.
	ChatAnswerTimeoutSec int64 `json:"chatAnswerTimeoutSec"`
	ChatAnswerTokens     int   `json:"chatAnswerTokens"`
	// How long a task chat turn may wait for a runner (KIN-419); 0 or absent in a PUT keeps the stored value.
	ChatQueueTimeoutSec int64 `json:"chatQueueTimeoutSec"`
	// The cap of a project report's run (KIN-701); 0 or absent in a PUT keeps the stored value.
	ReportTimeoutSec int64 `json:"reportTimeoutSec"`
	ReportTokens     int   `json:"reportTokens"`
}

// ThreadView is GET /api/tasks/{id}/discussion.
type ThreadView struct {
	Messages []MessageView `json:"messages"`
	Earlier  bool          `json:"earlier"` // older messages exist: ?before=<id of the first> gives the page before these
	Limits   LimitsView    `json:"limits"`
	CanWrite bool          `json:"canWrite"`
	InFlight bool          `json:"inFlight"`
	// Running is the attempt working on the answer (or the plan) now, absent while none runs (KIN-371).
	Running    *RunningAttemptView `json:"running,omitempty"`
	Used       int                 `json:"used"`
	HasSession bool                `json:"hasSession"`
	// Drafts are the reader's uploaded attachments not sent yet; AttachmentLimits is absent when attachments are off.
	Drafts           []AttachmentView      `json:"drafts"`
	AttachmentLimits *AttachmentLimitsView `json:"attachmentLimits,omitempty"`
	// CanDeleteAttachments: the reader manages the project and may delete sent files (KIN-229), in any task state.
	CanDeleteAttachments bool `json:"canDeleteAttachments,omitempty"`
}

// RunningAttemptView names a running attempt: its thinking is at …/steps/{stepId}/attempts/{fence}/thinking.
type RunningAttemptView struct {
	StepID string `json:"stepId"`
	Fence  int64  `json:"fence"`
	Agent  string `json:"agent,omitempty"`
}

// PostMessageRequest is POST /api/tasks/{id}/discussion/messages.
type PostMessageRequest struct {
	Text        string   `json:"text"`
	Attachments []string `json:"attachments,omitempty"` // ids of the sender's drafts (KIN-123)
	// RequestKey (8–64 of [A-Za-z0-9_-], optional, KIN-430) makes a retry of the same draft return the first message
	// (200) instead of storing a second one (202).
	RequestKey string `json:"requestKey,omitempty"`
}

// LimitErrorBody is a 429: code is the limit (message_too_long | answer_in_flight | plan_message_limit |
// hourly_message_limit), limit its value, retryAfterSec when the next message is allowed (hourly).
type LimitErrorBody struct {
	Error         string `json:"error"` // rate_limited
	Message       string `json:"message"`
	Code          string `json:"code"`
	Limit         int    `json:"limit,omitempty"`
	RetryAfterSec int64  `json:"retryAfterSec,omitempty"`
}

func messageView(m domain.DiscussionMessage) MessageView {
	return MessageView{ID: m.ID, Role: string(m.Role), Author: m.Author, PlanRevision: m.PlanRevision, Text: m.Text,
		Status: string(m.Status), Reason: m.Reason, Notice: m.Notice, Revision: m.Revision, Details: m.Details, ReplyTo: m.ReplyTo, Agent: m.Agent,
		Model: m.Model, Usage: usageView(m.Usage), WorkMs: m.Work.Milliseconds(), DeliveredAt: m.DeliveredAt,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

func limitsView(l domain.DiscussionLimits) LimitsView {
	return LimitsView{MaxMessageChars: l.MaxMessageChars, MaxMessagesPerPlan: l.MaxMessagesPerPlan,
		MaxMessagesPerHour: l.MaxMessagesPerHour, AnswerTimeoutSec: int64(l.AnswerTimeout / time.Second),
		ChatAnswerTimeoutSec: int64(l.ChatAnswerTimeout / time.Second), ChatAnswerTokens: l.ChatAnswerTokens,
		ChatQueueTimeoutSec: int64(l.ChatQueueTimeout / time.Second),
		ReportTimeoutSec:    int64(l.ReportTimeout / time.Second), ReportTokens: l.ReportTokens}
}

func (h *Handler) registerDiscussion(mux httpx.Router) {
	mux.HandleFunc("GET /api/tasks/{id}/discussion", h.thread)
	mux.HandleFunc("POST /api/tasks/{id}/discussion/messages", h.postMessage)
	mux.HandleFunc("POST /api/tasks/{id}/discussion/messages/{msg}/retry", h.retryMessage)
	mux.HandleFunc("POST /api/tasks/{id}/discussion/messages/{msg}/cancel", h.cancelMessage)
	mux.HandleFunc("GET /api/plan-discussion/limits", h.limits)
	mux.HandleFunc("PUT /api/plan-discussion/limits", h.setLimits)
}

// discussionFail maps the discussion's own errors, then the task API's.
func (h *Handler) discussionFail(w http.ResponseWriter, err error) {
	var le *domain.LimitError
	switch {
	case errors.As(err, &le):
		if le.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.FormatInt(int64(le.RetryAfter/time.Second), 10))
		}
		httpx.WriteJSON(w, http.StatusTooManyRequests, LimitErrorBody{Error: "rate_limited", Message: le.Error(), Code: le.Code,
			Limit: le.Limit, RetryAfterSec: int64(le.RetryAfter / time.Second)})
	case errors.Is(err, app.ErrDiscussionUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "discussion_unavailable", "the plan discussion is not configured")
	case errors.Is(err, domain.ErrInvalidTransition):
		httpx.WriteError(w, http.StatusConflict, "invalid_state", "the task has no plan that may change now")
	default:
		h.fail(w, err)
	}
}

func (h *Handler) thread(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	th, err := h.Service.PlanDiscussionPage(r.Context(), p, r.PathValue("id"), r.URL.Query().Get("before"))
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	out := ThreadView{Messages: make([]MessageView, 0, len(th.Messages)), Earlier: th.Earlier, Limits: limitsView(th.Limits), CanWrite: th.CanWrite,
		InFlight: th.InFlight, Used: th.Used, HasSession: th.Session, Drafts: attachmentViews(th.Drafts, h.now()),
		CanDeleteAttachments: th.CanDeleteAttachments}
	if th.Running != nil {
		v := RunningAttemptView(*th.Running)
		out.Running = &v
	}
	for _, m := range th.Messages {
		v := messageView(m)
		if m.Role == domain.RoleUser && m.Author == p.UserID {
			v.RequestKey = m.RequestKey
		}
		if list := th.Attachments[m.ID]; len(list) > 0 {
			v.Attachments = attachmentViews(list, h.now())
		}
		if list := th.Artifacts[m.ID]; len(list) > 0 {
			v.Artifacts = artifactViews(list)
		}
		if c, ok := th.Tools[m.ID]; ok {
			v.Tools = toolCallsPtr(&c)
		}
		out.Messages = append(out.Messages, v)
	}
	if l := th.AttachmentLimits; l != (domain.AttachmentLimits{}) {
		out.AttachmentLimits = &AttachmentLimitsView{MaxFileBytes: l.MaxFileBytes, MaxMessageBytes: l.MaxMessageBytes, MaxFiles: l.MaxFiles}
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) postMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PostMessageRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	m, replayed, err := h.Service.PostMessageKeyed(r.Context(), p, r.PathValue("id"), req.Text, req.RequestKey, req.Attachments...)
	if err != nil {
		h.attachmentFail(w, err)
		return
	}
	v := messageView(m)
	if len(req.Attachments) > 0 || replayed {
		list, err := h.Service.MessageAttachments(r.Context(), m.ID)
		if err != nil {
			h.fail(w, err)
			return
		}
		v.Attachments = attachmentViews(list, h.now())
	}
	status := http.StatusAccepted
	if replayed {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, v)
}

func (h *Handler) retryMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	m, err := h.Service.RetryMessage(r.Context(), p, r.PathValue("id"), r.PathValue("msg"))
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, messageView(m))
}

func (h *Handler) cancelMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	m, err := h.Service.CancelMessage(r.Context(), p, r.PathValue("id"), r.PathValue("msg"))
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, messageView(m))
}

func (h *Handler) limits(w http.ResponseWriter, r *http.Request) {
	if _, ok := principal(w, r); !ok {
		return
	}
	l, err := h.Service.DiscussionLimits(r.Context())
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, limitsView(l))
}

func (h *Handler) setLimits(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req LimitsView
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.AnswerTimeoutSec < 0 || req.AnswerTimeoutSec > 24*3600 {
		req.AnswerTimeoutSec = 0 // out of range (and no overflow): refused by the validation
	}
	if req.ChatAnswerTimeoutSec < 0 || req.ChatAnswerTimeoutSec > 24*3600 {
		req.ChatAnswerTimeoutSec = 1 // out of range (and no overflow): refused by the validation (0 would keep the stored one)
	}
	if req.ChatAnswerTokens < 0 {
		req.ChatAnswerTokens = 1
	}
	if req.ChatQueueTimeoutSec < 0 || req.ChatQueueTimeoutSec > 30*24*3600 {
		req.ChatQueueTimeoutSec = 1 // out of range (and no overflow): refused by the validation
	}
	if req.ReportTimeoutSec < 0 || req.ReportTimeoutSec > 24*3600 {
		req.ReportTimeoutSec = 1 // the same
	}
	if req.ReportTokens < 0 {
		req.ReportTokens = 1
	}
	l, err := h.Service.SetDiscussionLimits(r.Context(), p, domain.DiscussionLimits{MaxMessageChars: req.MaxMessageChars,
		MaxMessagesPerPlan: req.MaxMessagesPerPlan, MaxMessagesPerHour: req.MaxMessagesPerHour,
		AnswerTimeout:     time.Duration(req.AnswerTimeoutSec) * time.Second,
		ChatAnswerTimeout: time.Duration(req.ChatAnswerTimeoutSec) * time.Second, ChatAnswerTokens: req.ChatAnswerTokens,
		ChatQueueTimeout: time.Duration(req.ChatQueueTimeoutSec) * time.Second,
		ReportTimeout:    time.Duration(req.ReportTimeoutSec) * time.Second, ReportTokens: req.ReportTokens})
	if err != nil {
		h.discussionFail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, limitsView(l))
}
