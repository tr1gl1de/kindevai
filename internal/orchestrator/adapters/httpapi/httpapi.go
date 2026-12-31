// Package httpapi exposes the orchestrator's chats and action log (KIN-531) to the Owner and a project's admin:
// GET|POST /api/projects/{id}/orchestrator/messages, GET .../actions, .../commands and .../live, POST .../stop and .../reports/{report}/stop, and the same under
// /api/orchestrator for the caller's own main chat (KIN-652). Actions are
// never posted over HTTP: they come from the model's output and are decided by the app service.
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// Handler serves the orchestrator API.
type Handler struct {
	Service *app.Service
	// Runs starts the orchestrator's run after a message (KIN-539); nil: messages are only stored.
	Runs   *app.Runs
	Logger *slog.Logger
}

// MessageView is one chat message.
type MessageView struct {
	ID        string    `json:"id"`
	Cursor    int64     `json:"cursor"`
	Role      string    `json:"role"`
	AuthorID  string    `json:"authorId,omitempty"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
	// Code and Params (platform messages, KIN-572) are Text as data; without a code the client shows Text. What is under
	// Params.Untrusted is other people's or the agent's text: render as text.
	Code   string               `json:"code,omitempty"`
	Params *domain.NoticeParams `json:"params,omitempty"`
	// RequestKey is the asker's own draft key (KIN-620): with it a client tells that a message whose answer was lost
	// arrived, though the stored text is cleaned. Never another person's.
	RequestKey string `json:"requestKey,omitempty"`
	// Attachments (a user's message) are the files it was sent with, each downloaded at .../orchestrator/attachments/{id}
	// of the same chat (attachments.go).
	Attachments []AttachmentView `json:"attachments,omitempty"`
	// Report and Files (codes report_started, report_done and report_failed, KIN-704): how the report stands now, and the
	// files it ended in, downloaded at /api/projects/{projectId}/files/{id}. The report's title is Params.Untrusted.Title.
	Report *ReportView  `json:"report,omitempty"`
	Files  []ReportFile `json:"files,omitempty"`
	// Command (a user's message) is the name of the command the message is, e.g. "help": the platform answered it with
	// the message that follows (codes command_* and chat_cleared), not the orchestrator. Absent for an ordinary message.
	Command string `json:"command,omitempty"`
}

// CommandView is a command of the chat: "/" + Name at the start of a message. Description is the platform's English
// wording, for a client that has none of its own for the name. Argument: the command needs a text after its name.
type CommandView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Argument    bool   `json:"argument,omitempty"`
}

// CommandsView is GET .../orchestrator/commands: the commands the chat takes, in the order to offer them.
type CommandsView struct {
	Commands []CommandView `json:"commands"`
}

// ReportView is a report of a message. State: queued | running | done | failed | stopped. Error is a code: why it failed
// or, while it is queued, why it waits (no_runner | runners_busy | no_agent | no_reading_agent).
type ReportView struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
	ProjectID string `json:"projectId"`
}

// ReportFile is a file of a report; its name is the model's text.
type ReportFile = domain.ReportFile

// MessagesView is a page of messages, newest first; NextBefore (0: none) is the `before` of the next page.
type MessagesView struct {
	Messages   []MessageView `json:"messages"`
	NextBefore int64         `json:"nextBefore"`
}

// PostMessageRequest is the body of POST .../orchestrator/messages.
type PostMessageRequest struct {
	Text string `json:"text"`
	// RequestKey (8–64 of [A-Za-z0-9_-], optional, KIN-580): a retry of the same draft returns the first message (200)
	// instead of a second (201).
	RequestKey string `json:"requestKey,omitempty"`
	// Attachments are the ids of the caller's uploads to send with the message (POST .../orchestrator/attachments): with
	// at least one, Text may be empty. 400 unknown_attachment when one is not the caller's unsent upload in this chat.
	Attachments []string `json:"attachments,omitempty"`
}

// ActionView is one decided action. The payload is the model's own text: shown, never interpreted by the client.
type ActionView struct {
	ID          string `json:"id"`
	Cursor      int64  `json:"cursor"`
	Type        string `json:"type"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	PayloadHash string `json:"payloadHash"`
	Payload     string `json:"payload"`
	// Result is what the executed action reported (the ids a reorder skipped...): the platform's own text.
	Result    string    `json:"result,omitempty"`
	MessageID string    `json:"messageId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Tasks are the project's tasks the action is about, as the server found them (for create_task: the created one). Only
	// these may become links; an id in Payload may not.
	Tasks []TaskRefView `json:"tasks"`
	// Proposal (KIN-582) is what would be applied, decoded and cleaned by the server: the only part of the model's words a
	// card shows. Absent when the payload could not run.
	Proposal *ProposalView `json:"proposal,omitempty"`
	// Issue (KIN-650) is the tracker task a tracker action is about, as this reader may see it; its key alone when they
	// may not. ProjectID is the project the action acts in.
	Issue     *IssueView `json:"issue,omitempty"`
	ProjectID string     `json:"projectId"`
}

// IssueView is a tracker task; the title is untrusted text.
type IssueView struct {
	Key   string `json:"key"`
	Title string `json:"title,omitempty"`
	URL   string `json:"url,omitempty"`
}

// ProposalView is domain.Proposal on the wire.
type ProposalView struct {
	Title   string                `json:"title,omitempty"`
	Text    string                `json:"text,omitempty"`
	Steps   []domain.PlanStepView `json:"steps,omitempty"`
	Removed []domain.Step         `json:"removed,omitempty"`
	Stage   string                `json:"stage,omitempty"` // of set_stage
	// PlanRevision is the revision the steps were compared with: send it back when confirming.
	PlanRevision int `json:"planRevision,omitempty"`
}

// ConfirmRequest is the body of POST .../confirm: what the person was shown (KIN-582).
type ConfirmRequest struct {
	PayloadHash  string `json:"payloadHash"`
	PlanRevision int    `json:"planRevision,omitempty"`
}

// TaskRefView is a task an action is about.
type TaskRefView struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	State string `json:"state"`
}

// ActionsView is a page of actions, newest first.
type ActionsView struct {
	Actions    []ActionView `json:"actions"`
	NextBefore int64        `json:"nextBefore"`
}

// Register mounts the routes: each under a project's chat and, the same without the project, under the caller's own main
// chat over all of their projects (KIN-652).
func (h *Handler) Register(mux httpx.Router) {
	for _, base := range []string{"/api/projects/{id}/orchestrator", "/api/orchestrator"} {
		mux.HandleFunc("GET "+base+"/messages", h.messages)
		mux.HandleFunc("POST "+base+"/messages", h.post)
		mux.HandleFunc("GET "+base+"/commands", h.commands)
		mux.HandleFunc("GET "+base+"/actions", h.actions)
		mux.HandleFunc("GET "+base+"/live", h.live)
		mux.HandleFunc("POST "+base+"/stop", h.stop)
		mux.HandleFunc("POST "+base+"/reports/{report}/stop", h.stopReport)
		mux.HandleFunc("POST "+base+"/actions/{action}/confirm", h.confirm)
		mux.HandleFunc("POST "+base+"/actions/{action}/dismiss", h.dismiss)
		h.registerAttachments(mux, base)
	}
}

// chat is the key of the conversation the request is about: the project in its path, else the caller's own main chat. No
// path reaches another person's: the key is made from the session alone.
func chat(w http.ResponseWriter, r *http.Request, p auth.Principal) (string, bool) {
	id := r.PathValue("id")
	if id == "" {
		return domain.MainChat(p.UserID), true
	}
	if _, main := domain.MainOwner(id); main {
		httpx.WriteError(w, http.StatusNotFound, "not_found", "project not found")
		return "", false
	}
	return id, true
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func page(r *http.Request) (before int64, limit int, ok bool) {
	q := r.URL.Query()
	if v := q.Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		before = n
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, false
		}
		limit = n
	}
	return before, limit, true
}

func (h *Handler) messages(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	before, limit, ok := page(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_page", "before and limit must be non-negative numbers")
		return
	}
	list, next, err := h.Service.Messages(r.Context(), p, id, before, limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := MessagesView{Messages: make([]MessageView, 0, len(list)), NextBefore: next}
	for _, m := range list {
		v := messageView(m)
		if m.Role == domain.RoleUser && m.AuthorID == p.UserID {
			v.RequestKey = m.RequestKey
		}
		out.Messages = append(out.Messages, v)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) post(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req PostMessageRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	m, replayed, err := h.Service.PostMessageWith(r.Context(), p, id, req.Text, req.RequestKey, req.Attachments)
	if err != nil {
		h.fail(w, err)
		return
	}
	if h.Runs != nil && m.Command == "" { // the platform answered a command itself: no run is started for it
		// The run acts for the caller authenticated here, never for anything in the text. A failure to start does not
		// lose the message: it stays in the chat and the next message starts the run again.
		if err := h.Runs.Kick(r.Context(), p, id); err != nil {
			h.logger().Warn("orchestrator run not started", "project", id, "err", err)
		}
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	httpx.WriteJSON(w, status, messageView(m))
}

// commands is GET .../orchestrator/commands: the catalog of the chat's commands, for whoever may use the chat. 404: no
// such project for the caller.
func (h *Handler) commands(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	list, err := h.Service.Commands(r.Context(), p, id)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := CommandsView{Commands: make([]CommandView, 0, len(list))}
	for _, c := range list {
		out.Commands = append(out.Commands, CommandView{Name: string(c.Name), Description: c.Description, Argument: c.Argument})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// UncoveredView is a project a main chat's run left out; reason: no_runner | no_agent | other_machine.
type UncoveredView struct {
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
}

// LiveView is GET .../orchestrator/live?toolsAfter=&replyAfter= (KIN-539, KIN-540, KIN-700): the project's current (or latest) run and its tool
// calls after the cursor. State is "" when the project has no run in memory, else waiting | running | answered | failed | stopped.
// Wait (waiting only) is why: no_runner | runners_busy | no_agent, absent when not known.
// RunID names the stream (stable per run); ToolsNext is what to send as toolsAfter next (a log place, not a count);
// ToolsCapped: more waits, ask at once. Calls may come again with their result: merge by id. The calls are the CLI's
// untrusted text: render as text.
type LiveView struct {
	RunID   string `json:"runId,omitempty"`
	State   string `json:"state,omitempty"`
	Running bool   `json:"running"`
	Wait    string `json:"wait,omitempty"`
	// Uncovered (the main chat, KIN-653) are the projects the run was not told of. Name is text people wrote.
	Uncovered   []UncoveredView `json:"uncovered,omitempty"`
	Tools       any             `json:"tools,omitempty"`
	ToolsNext   int64           `json:"toolsNext"`
	ToolsCapped bool            `json:"toolsCapped,omitempty"`
	// Reply is the answer while it is written; absent when the run is not running or nothing of it can be shown.
	Reply *LiveReplyView `json:"reply,omitempty"`
}

// LiveReplyView is the running run's reply after replyAfter= (KIN-700): send Next as replyAfter next, 0 for another RunID.
// When From is not the replyAfter that was sent the reply began anew: Text replaces what the client has. It is the
// model's untrusted text, masked: render as text or sanitised Markdown. The chat's message, once the run is answered, is
// the one that counts.
type LiveReplyView struct {
	Text string `json:"text"`
	From int64  `json:"from"`
	Next int64  `json:"next"`
}

func (h *Handler) live(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.Runs == nil {
		httpx.WriteJSON(w, http.StatusOK, LiveView{})
		return
	}
	var cur app.LiveCursors
	for name, to := range map[string]*int64{"toolsAfter": &cur.Tools, "replyAfter": &cur.Reply} {
		v := r.URL.Query().Get(name)
		if v == "" {
			continue
		}
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			httpx.WriteError(w, http.StatusBadRequest, "invalid_page", name+" must be a non-negative number")
			return
		}
		*to = n
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	l, err := h.Runs.Live(r.Context(), p, id, cur)
	if err != nil {
		h.fail(w, err)
		return
	}
	var uncovered []UncoveredView
	for _, u := range l.Uncovered {
		uncovered = append(uncovered, UncoveredView{ProjectID: u.ProjectID, Name: domain.Line(u.Name), Reason: string(u.Reason)})
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, LiveView{Uncovered: uncovered, RunID: l.RunID, State: string(l.State), Running: l.Running, Wait: string(l.Wait), Tools: l.Tools.Calls,
		ToolsNext: l.Tools.Next, ToolsCapped: l.Tools.Capped, Reply: (*LiveReplyView)(l.Reply)})
}

// StopRequest is the body of POST .../orchestrator/stop: the run the caller saw in live.
type StopRequest struct {
	RunID string `json:"runId"`
}

// stop is POST .../orchestrator/stop (KIN-576): it ends the current answer and returns the chat's message about it (code
// stopped). 404: no such project for the caller; 409 not_running: runId is not the current run (over already, or another).
func (h *Handler) stop(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req StopRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if h.Runs == nil { // messages are only stored: there is never a run
		h.fail(w, domain.ErrRunOver)
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	m, err := h.Runs.Stop(r.Context(), p, id, req.RunID)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, messageView(m))
}

// stopReport is POST .../orchestrator/reports/{report}/stop (KIN-704): it ends a queued or running report and its CLI and
// returns the report. 404: no such report in the chat's projects; 409 report_over: it has ended.
func (h *Handler) stopReport(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	st, err := h.Service.StopReport(r.Context(), p, id, r.PathValue("report"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reportView(st))
}

func reportView(r domain.ReportStatus) *ReportView {
	return &ReportView{ID: r.ID, State: r.State, Error: r.Error, ProjectID: r.ProjectID}
}

func (h *Handler) actions(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	before, limit, ok := page(r)
	if !ok {
		httpx.WriteError(w, http.StatusBadRequest, "invalid_page", "before and limit must be non-negative numbers")
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	list, next, err := h.Service.Actions(r.Context(), p, id, before, limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := ActionsView{Actions: make([]ActionView, 0, len(list)), NextBefore: next}
	for _, a := range list {
		out.Actions = append(out.Actions, actionView(a))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func actionView(a domain.ActionRecord) ActionView {
	tasks := make([]TaskRefView, 0, len(a.Tasks))
	for _, t := range a.Tasks {
		tasks = append(tasks, TaskRefView{ID: t.ID, Title: domain.Line(t.Title), State: t.State})
	}
	var proposal *ProposalView
	if q := a.Proposal; q != nil {
		proposal = &ProposalView{Title: q.Title, Text: q.Text, Stage: q.Stage, Steps: q.Steps, Removed: q.Removed, PlanRevision: q.PlanRevision}
	}
	var issue *IssueView
	if i := a.Issue; i != nil {
		issue = &IssueView{Key: i.Key, Title: domain.Line(i.Title), URL: i.URL}
	}
	return ActionView{Issue: issue, ProjectID: a.ProjectID, Proposal: proposal, ID: a.ID, Cursor: a.Seq, Type: a.Type, Status: string(a.Status), Reason: a.Reason,
		PayloadHash: a.PayloadHash, Payload: a.Payload, Result: a.Result, MessageID: a.MessageID, CreatedAt: a.CreatedAt, Tasks: tasks}
}

// confirm is POST .../orchestrator/actions/{action}/confirm: one tap runs a held action under the caller's own rights
// (KIN-539). 404: no such action or project; 409: it is not waiting (decided already). Dismiss is the same route shape.
func (h *Handler) confirm(w http.ResponseWriter, r *http.Request) {
	var req ConfirmRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	h.decide(w, r, func(ctx context.Context, p auth.Principal, project, action string) (domain.ActionRecord, error) {
		return h.Service.Confirm(ctx, p, project, action, app.Seen{PayloadHash: req.PayloadHash, PlanRevision: req.PlanRevision})
	})
}

func (h *Handler) dismiss(w http.ResponseWriter, r *http.Request) {
	h.decide(w, r, h.Service.Dismiss)
}

func (h *Handler) decide(w http.ResponseWriter, r *http.Request, f func(context.Context, auth.Principal, string, string) (domain.ActionRecord, error)) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	id, ok := chat(w, r, p)
	if !ok {
		return
	}
	rec, err := f(r.Context(), p, id, r.PathValue("action"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, actionView(rec))
}

func messageView(m domain.Message) MessageView {
	v := MessageView{ID: m.ID, Cursor: m.Seq, Role: string(m.Role), AuthorID: m.AuthorID, Text: m.Text, CreatedAt: m.CreatedAt, Command: m.Command}
	if m.Notice.Code != "" {
		params := m.Notice.Params
		if ref := params.Report; ref != nil {
			v.Files, params.Report = ref.Files, nil
		}
		v.Code, v.Params = string(m.Notice.Code), &params
	}
	if m.Report != nil {
		v.Report = reportView(*m.Report)
	}
	v.Attachments = attachmentViews(m.Attachments)
	return v
}

func principal(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
	}
	return p, ok
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "project not found")
	case errors.Is(err, domain.ErrChanged):
		httpx.WriteError(w, http.StatusConflict, "changed", "what was shown is no longer what would be applied")
	case errors.Is(err, domain.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "not_waiting", "the action expired or was already decided")
	case errors.Is(err, domain.ErrReportOver):
		httpx.WriteError(w, http.StatusConflict, "report_over", "the report has already ended")
	case errors.Is(err, domain.ErrRunOver):
		httpx.WriteError(w, http.StatusConflict, "not_running", "this answer is already over")
	case errors.Is(err, requestkey.ErrInvalid):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_request_key", "the request key is not 8-64 letters, digits, '-' or '_'")
	case errors.Is(err, domain.ErrInvalidMessage):
		httpx.WriteError(w, http.StatusBadRequest, "invalid_message", "the message is empty or too long")
	case attachmentFail(w, err):
	default:
		h.logger().Error("orchestrator request failed", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}
