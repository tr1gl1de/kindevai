package httpapi

import (
	"errors"
	"hash/fnv"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Handler serves the local tracker API (RFC KB KIN-A-34 §7). Access is checked in the app layer: a project the
// caller does not see is 404, an action their role does not allow is 403.
type Handler struct {
	Service *app.Service
	// CreateLimiter bounds card creation per user (RFC §11: 60 per minute); nil = no limit.
	CreateLimiter *ratelimit.Limiter
	// WriteLimiter bounds all writes per user (KIN-253); nil = no limit.
	WriteLimiter *ratelimit.Limiter
	Logger       *slog.Logger
}

// Register mounts the routes.
func (h *Handler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/projects/{id}/board", h.board)
	mux.HandleFunc("POST /api/projects/{id}/issues", h.write(h.createIssue))
	mux.HandleFunc("GET /api/projects/{id}/tracker", h.settings)
	mux.HandleFunc("PUT /api/projects/{id}/tracker", h.write(h.updateSettings))
	mux.HandleFunc("GET /api/projects/{id}/labels", h.labels)
	mux.HandleFunc("POST /api/projects/{id}/labels", h.write(h.saveLabel))
	mux.HandleFunc("PATCH /api/projects/{id}/labels/{labelId}", h.write(h.saveLabel))
	mux.HandleFunc("DELETE /api/projects/{id}/labels/{labelId}", h.write(h.deleteLabel))
	mux.HandleFunc("GET /api/issues/{key}", h.issue)
	mux.HandleFunc("PATCH /api/issues/{key}", h.write(h.patchIssue))
	mux.HandleFunc("DELETE /api/issues/{key}", h.write(h.deleteIssue))
	mux.HandleFunc("POST /api/issues/{key}/move", h.write(h.moveIssue))
	mux.HandleFunc("GET /api/issues/{key}/history", h.history)
	mux.HandleFunc("GET /api/issues/{key}/runs", h.runs)
	mux.HandleFunc("POST /api/issues/{key}/links", h.write(h.addLink))
	mux.HandleFunc("DELETE /api/issues/{key}/links", h.write(h.removeLink))
	mux.HandleFunc("GET /api/issues/{key}/comments", h.comments)
	mux.HandleFunc("POST /api/issues/{key}/comments", h.write(h.addComment))
	mux.HandleFunc("PATCH /api/issues/{key}/comments/{commentId}", h.write(h.editComment))
	mux.HandleFunc("DELETE /api/issues/{key}/comments/{commentId}", h.write(h.deleteComment))
	h.registerAttachments(mux)
}

// write puts a user's writes under WriteLimiter.
func (h *Handler) write(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a, ok := auth.FromContext(r.Context()); ok && h.WriteLimiter != nil && !h.WriteLimiter.Allow(a.UserID) {
			httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many changes; try again later")
			return
		}
		next(w, r)
	}
}

func (h *Handler) logger() *slog.Logger {
	if h.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return h.Logger
}

func actor(w http.ResponseWriter, r *http.Request) (projects.Actor, bool) {
	p, ok := auth.FromContext(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthenticated", "login required")
		return projects.Actor{}, false
	}
	return projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}, true
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, projects.ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, domain.ErrForbidden), errors.Is(err, projects.ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "not allowed")
	case errors.Is(err, domain.ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "changed by someone else; reload and retry")
	case errors.Is(err, domain.ErrNotLocalTracker):
		httpx.WriteError(w, http.StatusConflict, "not_local_tracker", "the project uses YouTrack; its built-in board is read-only")
	case errors.Is(err, domain.ErrActiveTask):
		httpx.WriteError(w, http.StatusConflict, "active_task", "the card's agent task is active")
	case errors.Is(err, domain.ErrActiveTasks):
		httpx.WriteError(w, http.StatusConflict, "active_tasks", "the project has active agent tasks")
	case errors.Is(err, domain.ErrColumnNotEmpty):
		httpx.WriteError(w, http.StatusConflict, "column_not_empty", "only an empty column can be deleted")
	case errors.Is(err, domain.ErrKeyLocked):
		httpx.WriteError(w, http.StatusConflict, "key_locked", "the key changes only while the project has no cards")
	case errors.Is(err, domain.ErrKeyTaken):
		httpx.WriteError(w, http.StatusConflict, "key_taken", "another project uses this key")
	case errors.Is(err, domain.ErrLinkExists):
		httpx.WriteError(w, http.StatusConflict, "link_exists", "the cards are already linked")
	case errors.Is(err, domain.ErrTooManyIssues):
		httpx.WriteError(w, http.StatusConflict, "too_many_issues", "the project has too many cards")
	case errors.Is(err, domain.ErrWorkflowUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "workflow_unavailable", "agent tasks are not available")
	case errors.As(err, &ve):
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: ve.Code, Field: ve.Field})
	default:
		h.logger().Error("tracker API", "err", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func intParam(r *http.Request, name string, def int) int {
	if n, err := strconv.Atoi(r.URL.Query().Get(name)); err == nil {
		return n
	}
	return def
}

// ---- board

// etag is the board's validator: its version, the stamp of the workflow's blockers (KIN-244) and the filter, so each
// filtered view has its own.
func etag(version int64, blockers string, r *http.Request) string {
	q := r.URL.Query()
	h := fnv.New32a()
	_, _ = h.Write([]byte("blockers=" + blockers + "&"))
	for _, k := range []string{"assignee", "label", "priority", "blocked", "q"} {
		_, _ = h.Write([]byte(k + "=" + q.Get(k) + "&"))
	}
	return `"b` + strconv.FormatInt(version, 10) + "-" + strconv.FormatUint(uint64(h.Sum32()), 36) + `"`
}

// matches reports whether an If-None-Match list names the tag (weak comparison, RFC 9110 §13.1.2).
func matches(header, tag string) bool {
	for _, v := range strings.Split(header, ",") {
		v = strings.TrimPrefix(strings.TrimSpace(v), "W/")
		if v == tag || v == "*" {
			return true
		}
	}
	return false
}

func (h *Handler) board(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	w.Header().Set("Cache-Control", "private, no-cache")
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		v, stamp, err := h.Service.BoardVersion(r.Context(), a, id)
		if err != nil {
			h.fail(w, err)
			return
		}
		if tag := etag(v, stamp, r); matches(inm, tag) {
			w.Header().Set("ETag", tag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	q := r.URL.Query()
	b, err := h.Service.Board(r.Context(), a, id, app.BoardQuery{Assignee: q.Get("assignee"), LabelID: q.Get("label"),
		Priority: q.Get("priority"), Blocked: q.Get("blocked") == "true", Query: q.Get("q")})
	if err != nil {
		h.fail(w, err)
		return
	}
	out := BoardView{ProjectID: id, Provider: string(b.Settings.Provider), Version: b.Settings.BoardVersion,
		Columns: columnViews(b.Columns, b.Counts), Issues: make([]IssueCardView, 0, len(b.Issues)),
		Labels: labelViews(b.Labels), DoneTruncated: b.DoneTruncated, YouTrackProject: linkedView(b.Linked)}
	for _, i := range b.Issues {
		var t *app.TaskSummary
		if ts, ok := b.Tasks[i.ID]; ok {
			t = &ts
		}
		v := cardView(i, i.Key(b.Settings.Key).String(), b.BlockedBy[i.ID], t, b.Names)
		v.Blocks = b.Blocks[i.ID]
		v.Relations = relationsView(b.Relations[i.ID])
		v.Blockers = cardBlockers(b.Blockers[i.ID])
		out.Issues = append(out.Issues, v)
	}
	w.Header().Set("ETag", etag(b.Settings.BoardVersion, b.BlockersStamp, r))
	httpx.WriteJSON(w, http.StatusOK, out)
}

func linkedView(p *domain.ImportProject) *LinkedProjectView {
	if p == nil {
		return nil
	}
	return &LinkedProjectView{Key: p.Key, Href: p.URL()}
}

func columnViews(cols []domain.Column, counts map[string]int) []ColumnView {
	out := make([]ColumnView, 0, len(cols))
	for _, c := range cols {
		out = append(out, ColumnView{ID: c.ID, Name: c.Name, Position: c.Position, Category: string(c.Category),
			WIPLimit: c.WIPLimit, Count: counts[c.ID]})
	}
	return out
}

func labelViews(ls []domain.Label) []LabelView {
	out := make([]LabelView, 0, len(ls))
	for _, l := range ls {
		out = append(out, LabelView{ID: l.ID, Name: l.Name, Color: l.Color})
	}
	return out
}

func cardView(i domain.Issue, key string, blockedBy []string, t *app.TaskSummary, names map[string]string) IssueCardView {
	labels := i.Labels
	if labels == nil {
		labels = []string{}
	}
	v := IssueCardView{ID: i.ID, Key: key, Number: i.Number, ColumnID: i.ColumnID, Rank: string(i.Rank), Title: i.Title,
		Priority: string(i.Priority), Assignee: string(i.Assignee), AssigneeName: names[i.Assignee.UserID()],
		LabelIDs: labels, EstimateMinutes: i.EstimateMinutes, BlockedNote: i.BlockedNote, Repository: i.Repository, BlockedBy: blockedBy,
		UpdatedAt: i.UpdatedAt, Version: i.Version}
	if t != nil {
		v.Task = &IssueTaskView{ID: t.TaskID, State: t.State, BlockReason: t.BlockReason}
	}
	return v
}

// ---- issues

func (h *Handler) createIssue(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	if h.CreateLimiter != nil && !h.CreateLimiter.Allow(a.UserID) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many cards created; try again later")
		return
	}
	var in CreateIssueRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	d, err := h.Service.CreateIssue(r.Context(), a, app.CreateIssue{ProjectID: r.PathValue("id"), ColumnID: in.ColumnID,
		Input: domain.IssueInput{Title: in.Title, Description: in.Description, Priority: domain.Priority(in.Priority),
			Assignee: domain.Assignee(in.Assignee), Labels: in.LabelIDs, EstimateMinutes: in.EstimateMinutes,
			Repository: in.Repository}, RequestKey: in.RequestKey})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, issueView(d))
}

func issueView(d app.IssueDetails) IssueView {
	v := IssueView{IssueCardView: cardView(d.Issue, d.Key, d.BlockedBy, d.Task, d.Names), ProjectID: d.Issue.ProjectID,
		Description: d.Issue.Description, CreatedBy: d.Issue.CreatedBy, CreatedByName: d.Names[d.Issue.CreatedBy],
		CreatedAt: d.Issue.CreatedAt, Links: make([]LinkView, 0, len(d.Links)), CanRun: d.CanRun, CanManage: d.CanManage, RunVersion: d.RunVersion,
		Provider: string(d.Provider), YouTrackProject: linkedView(d.Linked)}
	for _, l := range d.Links {
		v.Links = append(v.Links, LinkView{Kind: l.Kind, Issue: LinkedIssueView{ID: l.Issue.ID, Key: l.Key,
			Title: l.Issue.Title, Done: l.Done}})
	}
	if d.Source != nil {
		v.Source = &IssueRefView{Provider: string(domain.ProviderYouTrack), Key: d.Source.ExternalKey, Href: d.Source.URL()}
	}
	return v
}

func (h *Handler) issue(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	d, err := h.Service.Issue(r.Context(), a, r.PathValue("key"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, issueView(d))
}

func (h *Handler) patchIssue(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in PatchIssueRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	d, err := h.Service.PatchIssue(r.Context(), a, r.PathValue("key"), app.IssuePatch{Version: in.Version,
		Title: in.Title, Description: in.Description, Priority: in.Priority, Assignee: in.Assignee, Labels: in.LabelIDs,
		EstimateMinutes: in.EstimateMinutes, BlockedNote: in.BlockedNote, Repository: in.Repository})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, issueView(d))
}

func (h *Handler) deleteIssue(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil {
		httpx.WriteJSON(w, http.StatusUnprocessableEntity, httpx.ErrorBody{Error: "validation", Message: "version_required", Field: "version"})
		return
	}
	if err := h.Service.DeleteIssue(r.Context(), a, r.PathValue("key"), version); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) moveIssue(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in MoveIssueRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	d, err := h.Service.MoveIssue(r.Context(), a, r.PathValue("key"), app.Move{ColumnID: in.ColumnID, AfterID: in.AfterID,
		BeforeID: in.BeforeID, Version: in.Version, CancelTask: in.CancelTask})
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, issueView(d))
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	limit := min(max(intParam(r, "limit", 200), 1), 1000)
	evs, err := h.Service.History(r.Context(), a, r.PathValue("key"), limit)
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]IssueEventView, 0, len(evs))
	for _, e := range evs {
		out = append(out, IssueEventView{At: e.At, Actor: e.Actor, Field: e.Field, Old: e.Old, New: e.New,
			ActorName: e.ActorName, OldText: e.OldText, NewText: e.NewText})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// runs is GET /api/issues/{key}/runs: the agent's tasks of the card, newest first (KIN-246).
func (h *Handler) runs(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	runs, err := h.Service.IssueRuns(r.Context(), a, r.PathValue("key"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]IssueRunView, 0, len(runs))
	for _, run := range runs {
		v := IssueRunView{TaskID: run.Task.TaskID, State: run.Task.State, BlockReason: run.Task.BlockReason,
			Current: run.Current, StartedBy: run.StartedBy, StartedByName: run.StartedByName}
		if !run.StartedAt.IsZero() {
			v.StartedAt = &run.StartedAt
		}
		out = append(out, v)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

// ---- links

func (h *Handler) link(w http.ResponseWriter, r *http.Request, add bool) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in AddLinkRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	in.IssueKey = strings.ToUpper(strings.TrimSpace(in.IssueKey))
	var err error
	if add {
		err = h.Service.AddLink(r.Context(), a, r.PathValue("key"), in.Kind, in.IssueKey)
	} else {
		err = h.Service.RemoveLink(r.Context(), a, r.PathValue("key"), in.Kind, in.IssueKey)
	}
	if err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) addLink(w http.ResponseWriter, r *http.Request)    { h.link(w, r, true) }
func (h *Handler) removeLink(w http.ResponseWriter, r *http.Request) { h.link(w, r, false) }

// ---- comments

func commentView(c domain.Comment, names map[string]string) CommentView {
	v := CommentView{ID: c.ID, AuthorKind: string(c.AuthorKind), AuthorID: c.AuthorID, TaskID: c.TaskID, Body: c.Body,
		CreatedAt: c.CreatedAt, EditedAt: c.EditedAt, Deleted: c.DeletedAt != nil}
	if c.AuthorKind == domain.AuthorUser {
		v.AuthorName = names[c.AuthorID]
	}
	if v.Deleted {
		v.Body = ""
	}
	return v
}

func (h *Handler) comments(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	l, err := h.Service.Comments(r.Context(), a, r.PathValue("key"), intParam(r, "offset", 0), intParam(r, "limit", 0))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := make([]CommentView, 0, len(l.Comments))
	for _, c := range l.Comments {
		out = append(out, commentView(c, l.Names))
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *Handler) addComment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in CommentRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	c, err := h.Service.AddComment(r.Context(), a, r.PathValue("key"), in.Body)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, commentView(c, map[string]string{a.UserID: a.Login}))
}

func (h *Handler) editComment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in CommentRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	c, err := h.Service.EditComment(r.Context(), a, r.PathValue("key"), r.PathValue("commentId"), in.Body)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, commentView(c, map[string]string{a.UserID: a.Login}))
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	if err := h.Service.DeleteComment(r.Context(), a, r.PathValue("key"), r.PathValue("commentId")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- settings and labels

func stateMapView(m map[string]domain.Category) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = string(v)
	}
	return out
}

func settingsView(s app.TrackerSettings) TrackerSettingsView {
	return TrackerSettingsView{ProjectID: s.Settings.ProjectID, Provider: string(s.Settings.Provider),
		Key: string(s.Settings.Key), KeyLocked: s.KeyLocked, Version: s.Version,
		AutoRunColumnID: s.Settings.AutoRunColumnID, StateMap: stateMapView(s.Settings.StateMap),
		DefaultStateMap: stateMapView(domain.DefaultStateMap), Columns: columnViews(s.Columns, s.Counts)}
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	s, err := h.Service.Settings(r.Context(), a, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settingsView(s))
}

func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in TrackerSettingsRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	up := app.SettingsUpdate{Version: in.Version, Provider: domain.Provider(in.Provider), Key: in.Key,
		AutoRunColumnID: in.AutoRunColumnID, StateMap: map[string]domain.Category{}}
	for k, v := range in.StateMap {
		up.StateMap[k] = domain.Category(v)
	}
	for _, c := range in.Columns {
		up.Columns = append(up.Columns, app.ColumnInput{ID: c.ID, Name: c.Name, Category: domain.Category(c.Category),
			WIPLimit: c.WIPLimit})
	}
	s, err := h.Service.UpdateSettings(r.Context(), a, r.PathValue("id"), up)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, settingsView(s))
}

func (h *Handler) labels(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	ls, err := h.Service.Labels(r.Context(), a, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, labelViews(ls))
}

func (h *Handler) saveLabel(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	var in LabelRequest
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	id := r.PathValue("labelId")
	l, err := h.Service.SaveLabel(r.Context(), a, r.PathValue("id"), id, in.Name, in.Color)
	if err != nil {
		h.fail(w, err)
		return
	}
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, LabelView{ID: l.ID, Name: l.Name, Color: l.Color})
}

func (h *Handler) deleteLabel(w http.ResponseWriter, r *http.Request) {
	a, ok := actor(w, r)
	if !ok {
		return
	}
	if err := h.Service.DeleteLabel(r.Context(), a, r.PathValue("id"), r.PathValue("labelId")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// relationsView is nil when there is nothing to count.
func relationsView(r domain.Relations) *RelationsView {
	if r == (domain.Relations{}) {
		return nil
	}
	v := &RelationsView{BlockedBy: r.BlockedBy, Blocks: r.Blocks, Parent: r.Parent}
	if r.Subtasks > 0 {
		v.Subtasks = &SubtasksView{Done: r.SubtasksDone, Total: r.Subtasks}
	}
	return v
}
