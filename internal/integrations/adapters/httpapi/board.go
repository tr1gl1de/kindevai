package httpapi

import (
	"errors"
	"hash/fnv"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// BoardHandler serves the issues of a project's YouTrack (KIN-378) under /api/projects/{id}/youtrack/.
type BoardHandler struct {
	Boards *app.Boards
	// StepUp guards opening the board to the project's members (KIN-452); nil: that is refused.
	StepUp StepUpFunc
	// ReadLimiter bounds the refreshes per user. nil = unlimited.
	ReadLimiter *ratelimit.Limiter
	// Runs starts the agent (KIN-379); RunLimiter bounds the runs per user, nil = unlimited.
	Runs       *app.IssueRuns
	RunLimiter *ratelimit.Limiter
	// Moves moves cards (KIN-381); MoveLimiter bounds them per user, nil = unlimited.
	Moves       *app.IssueMoves
	MoveLimiter *ratelimit.Limiter
	Logger      *slog.Logger
}

// YouTrackRunChoices is GET …/youtrack/run-choices: what may be chosen before a run.
type YouTrackRunChoices struct {
	Agents []YouTrackAgentOffer `json:"agents"`
	Plans  bool                 `json:"plans"` // a run starts planning; otherwise a project admin has to
}

// YouTrackAgentOffer is an AI CLI. Reason: not_allowed | no_machine | not_installed | signed_out | limit | address_check.
type YouTrackAgentOffer struct {
	Agent     string `json:"agent"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
}

// YouTrackRunRequest is POST …/youtrack/issues/{issue}/run; both are optional.
type YouTrackRunRequest struct {
	Repository string `json:"repository"`
	Agent      string `json:"agent"`
	// RequestKey is the run's key (KIN-397): a retry with it answers with the task the first try created.
	RequestKey string `json:"requestKey,omitempty"`
}

// YouTrackRunResult is its answer. Active: the issue's task was under way already; Waits: it has one that a project admin has
// to plan. Nothing changed then.
type YouTrackRunResult struct {
	TaskID  string `json:"taskId"`
	Created bool   `json:"created"`
	Planned bool   `json:"planned"`
	Active  bool   `json:"active"`
	Waits   bool   `json:"waits"`
}

// YouTrackBoardStatus says where the issues come from and how old they are.
type YouTrackBoardStatus struct {
	ShortName string `json:"shortName"`
	Href      string `json:"href"`   // the project's issues in YouTrack
	Access    string `json:"access"` // owner | members
	// Reading: the first reading is not over; Read issues are there so far.
	Reading  bool       `json:"reading"`
	Read     int        `json:"read"`
	SyncedAt *time.Time `json:"syncedAt"`
	// Problem: project_missing | unauthorized | rate_limited | unreachable | bad_response; "" while the last reading worked.
	Problem   string     `json:"problem,omitempty"`
	RetryAt   *time.Time `json:"retryAt,omitempty"`
	Truncated bool       `json:"truncated"`       // only the most recently changed issues are here
	Columns   string     `json:"columns"`         // agile | field | issues; "" before the first reading
	Agile     string     `json:"agile,omitempty"` // the agile board's name
}

// YouTrackColumn is a column; Count issues match the filter and Shown of them are in the answer.
type YouTrackColumn struct {
	ID       string   `json:"id"` // "other": the states no column has
	Name     string   `json:"name"`
	States   []string `json:"states"`
	Resolved bool     `json:"resolved"`
	WIPLimit int      `json:"wipLimit,omitempty"`
	Count    int      `json:"count"`
	Shown    int      `json:"shown"`
}

// YouTrackIssue is an issue as the board and the list show it.
type YouTrackIssue struct {
	ID            string                 `json:"id"`
	ColumnID      string                 `json:"columnId,omitempty"`
	Summary       string                 `json:"summary"`
	State         string                 `json:"state"`
	Priority      string                 `json:"priority"`
	AssigneeLogin string                 `json:"assigneeLogin,omitempty"`
	AssigneeName  string                 `json:"assigneeName,omitempty"`
	Tags          []string               `json:"tags"`
	UpdatedAt     time.Time              `json:"updatedAt"`
	Resolved      bool                   `json:"resolved"`
	Restricted    bool                   `json:"restricted,omitempty"` // only some people see it in YouTrack; the Owner alone gets it
	Task          *YouTrackIssueTask     `json:"task,omitempty"`
	Blockers      []YouTrackIssueBlocker `json:"blockers,omitempty"`
	Move          *YouTrackMove          `json:"move,omitempty"`
	Relations     *YouTrackRelations     `json:"relations,omitempty"` // its links in numbers, on the board and the list (KIN-688)
}

// YouTrackRelations has the shape of a board card's relations (the tracker's RelationsView); absent when there is nothing to
// count.
type YouTrackRelations struct {
	BlockedBy int               `json:"blockedBy,omitempty"`
	Blocks    int               `json:"blocks,omitempty"`
	Subtasks  *YouTrackSubtasks `json:"subtasks,omitempty"`
	Parent    bool              `json:"parent,omitempty"`
}

// YouTrackSubtasks is how many of an issue's subtasks are done.
type YouTrackSubtasks struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// YouTrackMove is a card somebody moved (KIN-381): on its way to YouTrack, or refused with the code of the failure and, when
// there is one, YouTrack's own sentence (untrusted).
type YouTrackMove struct {
	To      string `json:"to"`
	Refused string `json:"refused,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// YouTrackMoveRequest is POST …/youtrack/issues/{issue}/move: a state of the board's columns.
type YouTrackMoveRequest struct {
	State string `json:"state"`
}

// YouTrackIssueTask is the agents' task of an issue.
type YouTrackIssueTask struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	BlockReason string `json:"blockReason,omitempty"`
}

// YouTrackIssueBlocker has the shape of a board card's blocker (the tracker's CardBlockerView).
type YouTrackIssueBlocker struct {
	Kind   string           `json:"kind"`
	Since  time.Time        `json:"since"`
	Who    YouTrackBlockWho `json:"who"`
	Action string           `json:"action"`
}

// YouTrackBlockWho is who must act.
type YouTrackBlockWho struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
}

// YouTrackFacets are the values to filter by.
type YouTrackFacets struct {
	Assignees  []YouTrackPerson `json:"assignees"`
	Priorities []string         `json:"priorities"`
	Tags       []string         `json:"tags"`
	States     []string         `json:"states"`
}

// YouTrackPerson is a YouTrack user.
type YouTrackPerson struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

// YouTrackBoard is GET …/youtrack/board.
type YouTrackBoard struct {
	Status  YouTrackBoardStatus `json:"status"`
	Columns []YouTrackColumn    `json:"columns"`
	Issues  []YouTrackIssue     `json:"issues"`
	Facets  YouTrackFacets      `json:"facets"`
}

// YouTrackIssueList is GET …/youtrack/issues?offset=.
type YouTrackIssueList struct {
	Status   YouTrackBoardStatus `json:"status"`
	Issues   []YouTrackIssue     `json:"issues"`
	Total    int                 `json:"total"`
	PageSize int                 `json:"pageSize"`
	Facets   YouTrackFacets      `json:"facets"`
}

// YouTrackIssuePage is GET …/youtrack/issues/{issue}. Detail is null until YouTrack has answered; Loading says whether it
// is being asked, Problem why it did not answer (also issue_missing).
type YouTrackIssuePage struct {
	Status  YouTrackBoardStatus  `json:"status"`
	Issue   YouTrackIssue        `json:"issue"`
	Href    string               `json:"href"`
	Detail  *YouTrackIssueDetail `json:"detail"`
	ReadAt  *time.Time           `json:"readAt"`
	Loading bool                 `json:"loading"`
	Problem string               `json:"problem,omitempty"`
}

// YouTrackIssueDetail is what is read when the issue is opened. Every text is untrusted.
type YouTrackIssueDetail struct {
	Description    string               `json:"description"`
	DescriptionCut bool                 `json:"descriptionCut"`
	Reporter       string               `json:"reporter,omitempty"`
	CreatedAt      *time.Time           `json:"createdAt"`
	Comments       []YouTrackComment    `json:"comments"`
	OlderComments  bool                 `json:"olderComments"` // YouTrack has older ones
	Attachments    []YouTrackAttachment `json:"attachments"`
	Links          []YouTrackLink       `json:"links"`
}

// YouTrackComment is a comment.
type YouTrackComment struct {
	Author     string    `json:"author"`
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
	Cut        bool      `json:"cut"`
	Restricted bool      `json:"restricted,omitempty"`
}

// YouTrackAttachment names a file; it is opened in YouTrack.
type YouTrackAttachment struct {
	Name string `json:"name"`
	Mime string `json:"mime,omitempty"`
	Size int64  `json:"size"`
}

// YouTrackLink is a link to another issue; Summary is empty when the reader need not see it.
type YouTrackLink struct {
	Relation string `json:"relation"` // YouTrack's wording, in the language of the instance
	Kind     string `json:"kind"`     // parent | subtask | blocks | blocked_by | relates, as seen from this issue
	IssueID  string `json:"issueId"`
	Summary  string `json:"summary,omitempty"`
	Resolved bool   `json:"resolved"`
	Href     string `json:"href"`
	Here     bool   `json:"here"` // an issue of this project
}

// BoardAccessRequest is PUT …/youtrack/board/access.
type BoardAccessRequest struct {
	Access string `json:"access"`
}

// Register mounts the routes.
func (h *BoardHandler) Register(mux httpx.Router) {
	mux.HandleFunc("GET /api/projects/{id}/youtrack/board", h.board)
	mux.HandleFunc("PUT /api/projects/{id}/youtrack/board/access", h.access)
	mux.HandleFunc("POST /api/projects/{id}/youtrack/board/refresh", h.refresh)
	mux.HandleFunc("GET /api/projects/{id}/youtrack/issues", h.list)
	mux.HandleFunc("GET /api/projects/{id}/youtrack/issues/{issue}", h.issue)
	mux.HandleFunc("GET /api/projects/{id}/youtrack/run-choices", h.runChoices)
	mux.HandleFunc("POST /api/projects/{id}/youtrack/issues/{issue}/run", h.run)
	mux.HandleFunc("POST /api/projects/{id}/youtrack/issues/{issue}/move", h.move)
	mux.HandleFunc("DELETE /api/projects/{id}/youtrack/issues/{issue}/move", h.dismissMove)
}

func (h *BoardHandler) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrBoardClosed):
		httpx.WriteError(w, http.StatusForbidden, "board_closed", "the Owner has not opened the YouTrack issues to the project's members")
	case errors.Is(err, app.ErrStartLimit):
		httpx.WriteError(w, http.StatusTooManyRequests, "daily_start_limit", "you started the agent as often as a member may within 24 hours")
	case errors.Is(err, app.ErrPlannerUnavailable):
		httpx.WriteError(w, http.StatusServiceUnavailable, "planner_unavailable", "the planner is not available")
	case errors.Is(err, domain.ErrIssueNotFound):
		httpx.WriteError(w, http.StatusNotFound, "issue_not_found", "no such issue")
	default:
		(&IntakeHandler{Logger: h.Logger}).fail(w, err)
	}
}

func statusView(s app.BoardStatus) YouTrackBoardStatus {
	return YouTrackBoardStatus{ShortName: s.ShortName, Href: s.BaseURL + "/issues/" + s.ShortName, Access: string(s.Access), Reading: s.Reading,
		Read: s.Read, SyncedAt: s.SyncedAt, Problem: string(s.Problem), RetryAt: s.RetryAt, Truncated: s.Truncated, Columns: string(s.Source),
		Agile: s.AgileName}
}

func issueHref(s app.BoardStatus, id string) string { return s.BaseURL + "/issue/" + id }

func boardIssueView(c app.BoardCard) YouTrackIssue {
	v := YouTrackIssue{ID: c.ID, ColumnID: c.ColumnID, Summary: c.Summary, State: c.State, Priority: c.Priority, AssigneeLogin: c.AssigneeLogin,
		AssigneeName: c.AssigneeName, Tags: c.Tags, UpdatedAt: time.UnixMilli(c.Updated).UTC(), Resolved: c.Resolved, Restricted: c.Restricted}
	if v.Tags == nil {
		v.Tags = []string{}
	}
	if c.Move != nil {
		v.Move = &YouTrackMove{To: c.Move.To, Refused: c.Move.Refused, Detail: c.Move.Detail}
	}
	if c.Work != nil {
		v.Task = &YouTrackIssueTask{ID: c.Work.Task.ID, State: c.Work.Task.State, BlockReason: c.Work.Task.BlockReason}
		for _, b := range c.Work.Blockers {
			v.Blockers = append(v.Blockers, YouTrackIssueBlocker{Kind: b.Kind, Since: b.Since.UTC(), Action: b.Action,
				Who: YouTrackBlockWho{Kind: b.WhoKind, ID: b.WhoID, Label: b.WhoLabel}})
		}
	}
	v.Relations = relationsView(c.Relations)
	return v
}

// relationsView is nil when there is nothing to count.
func relationsView(r domain.Relations) *YouTrackRelations {
	if r == (domain.Relations{}) {
		return nil
	}
	v := &YouTrackRelations{BlockedBy: r.BlockedBy, Blocks: r.Blocks, Parent: r.Parent}
	if r.Subtasks > 0 {
		v.Subtasks = &YouTrackSubtasks{Done: r.SubtasksDone, Total: r.Subtasks}
	}
	return v
}

func issueViews(cs []app.BoardCard) []YouTrackIssue {
	out := make([]YouTrackIssue, 0, len(cs))
	for _, c := range cs {
		out = append(out, boardIssueView(c))
	}
	return out
}

func facetsView(f app.BoardFacets) YouTrackFacets {
	out := YouTrackFacets{Assignees: make([]YouTrackPerson, 0, len(f.Assignees)), Priorities: f.Priorities, Tags: f.Tags, States: f.States}
	for _, p := range f.Assignees {
		out.Assignees = append(out.Assignees, YouTrackPerson{Login: p.Login, Name: p.Name})
	}
	return out
}

func boardFilter(r *http.Request) app.BoardFilter {
	q := r.URL.Query()
	return app.BoardFilter{Assignee: q.Get("assignee"), Priority: q.Get("priority"), Tag: q.Get("tag"), State: q.Get("state"),
		Agent: q.Get("agent") == "true", Query: q.Get("q")}
}

func boardTag(version, query string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(query))
	return `"y` + version + "-" + strconv.FormatUint(uint64(h.Sum32()), 36) + `"`
}

func noneMatch(header, tag string) bool {
	for v := range strings.SplitSeq(header, ",") {
		if strings.TrimPrefix(strings.TrimSpace(v), "W/") == tag {
			return true
		}
	}
	return false
}

func (h *BoardHandler) board(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	if known := r.Header.Get("If-None-Match"); known != "" {
		version, err := h.Boards.Version(r.Context(), p, r.PathValue("id"))
		if err != nil {
			h.fail(w, err)
			return
		}
		if tag := boardTag(version, r.URL.RawQuery); noneMatch(known, tag) {
			w.Header().Set("ETag", tag)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	v, version, err := h.Boards.Board(r.Context(), p, r.PathValue("id"), boardFilter(r))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := YouTrackBoard{Status: statusView(v.Status), Columns: make([]YouTrackColumn, 0, len(v.Columns)), Issues: issueViews(v.Issues), Facets: facetsView(v.Facets)}
	for _, c := range v.Columns {
		out.Columns = append(out.Columns, YouTrackColumn{ID: c.ID, Name: c.Name, States: c.States, Resolved: c.Resolved, WIPLimit: c.WIPLimit, Count: c.Count, Shown: c.Shown})
	}
	w.Header().Set("ETag", boardTag(version, r.URL.RawQuery))
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *BoardHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || offset < 0 || offset > domain.MaxBoardIssues {
		offset = 0
	}
	v, err := h.Boards.List(r.Context(), p, r.PathValue("id"), boardFilter(r), offset)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, YouTrackIssueList{Status: statusView(v.Status), Issues: issueViews(v.Issues), Total: v.Total, PageSize: app.BoardListPage,
		Facets: facetsView(v.Facets)})
}

func (h *BoardHandler) issue(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.Boards.Issue(r.Context(), p, r.PathValue("id"), r.PathValue("issue"), r.URL.Query().Get("fresh") == "true")
	if err != nil {
		h.fail(w, err)
		return
	}
	out := YouTrackIssuePage{Status: statusView(v.Status), Issue: boardIssueView(v.Card), Href: issueHref(v.Status, v.Card.ID), ReadAt: v.ReadAt,
		Loading: v.Loading, Problem: string(v.Problem)}
	if d := v.Detail; d != nil {
		out.Detail = detailView(v.Status, d)
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func detailView(s app.BoardStatus, d *domain.IssueDetail) *YouTrackIssueDetail {
	out := &YouTrackIssueDetail{Description: d.Description, DescriptionCut: d.DescriptionCut, Reporter: d.Reporter,
		Comments: make([]YouTrackComment, 0, len(d.Comments)), OlderComments: d.CommentsOmitted > 0,
		Attachments: make([]YouTrackAttachment, 0, len(d.Attachments)), Links: make([]YouTrackLink, 0, len(d.Links))}
	if !d.Created.IsZero() {
		out.CreatedAt = &d.Created
	}
	for _, c := range d.Comments {
		out.Comments = append(out.Comments, YouTrackComment{Author: c.Author, At: c.At, Text: c.Text, Cut: c.Cut, Restricted: c.Restricted})
	}
	for _, a := range d.Attachments {
		out.Attachments = append(out.Attachments, YouTrackAttachment{Name: a.Name, Mime: a.Mime, Size: a.Size})
	}
	for _, l := range d.Links {
		out.Links = append(out.Links, YouTrackLink{Relation: l.Relation, Kind: string(l.Kind), IssueID: l.IssueID, Summary: l.Summary, Resolved: l.Resolved,
			Href: issueHref(s, l.IssueID), Here: strings.HasPrefix(l.IssueID, s.ShortName+"-")})
	}
	return out
}

func (h *BoardHandler) runChoices(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	c, err := h.Runs.Choices(r.Context(), p, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	out := YouTrackRunChoices{Agents: make([]YouTrackAgentOffer, 0, len(c.Agents)), Plans: c.Plans}
	for _, a := range c.Agents {
		out.Agents = append(out.Agents, YouTrackAgentOffer{Agent: a.Agent, Available: a.Available, Reason: a.Reason})
	}
	httpx.WriteJSON(w, http.StatusOK, out)
}

func (h *BoardHandler) run(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.RunLimiter != nil && !h.RunLimiter.Allow(p.UserID) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}
	var req YouTrackRunRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	s, err := h.Runs.Run(r.Context(), p, r.PathValue("id"), r.PathValue("issue"), req.Repository, req.Agent, req.RequestKey)
	if err != nil {
		h.fail(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, YouTrackRunResult{TaskID: s.TaskID, Created: s.Created, Planned: s.Planned, Active: s.Active, Waits: s.Waits})
}

// move answers before YouTrack does: the board says what became of it.
func (h *BoardHandler) move(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.MoveLimiter != nil && !h.MoveLimiter.Allow(p.UserID) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}
	var req YouTrackMoveRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if err := h.Moves.Move(r.Context(), p, r.PathValue("id"), r.PathValue("issue"), req.State); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// dismissMove takes the note of a refused move off the card (KIN-641).
func (h *BoardHandler) dismissMove(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if err := h.Moves.Dismiss(r.Context(), p, r.PathValue("id"), r.PathValue("issue")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *BoardHandler) access(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var req BoardAccessRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	id := r.PathValue("id")
	opens, err := h.Boards.CheckSetAccess(r.Context(), p, id, req.Access) // KIN-452: refusals before the step-up
	if err != nil {
		h.fail(w, err)
		return
	}
	confirmIf(w, r, h.StepUp, opens, BoardAccessScope(id), func(w http.ResponseWriter, r *http.Request) {
		a, err := h.Boards.SetAccess(r.Context(), p, id, req.Access)
		if err != nil {
			h.fail(w, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, BoardAccessRequest{Access: string(a)})
	})
}

func (h *BoardHandler) refresh(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	if h.ReadLimiter != nil && !h.ReadLimiter.Allow(p.UserID) {
		httpx.WriteError(w, http.StatusTooManyRequests, "rate_limited", "too many requests, try again later")
		return
	}
	if err := h.Boards.Refresh(r.Context(), p, r.PathValue("id")); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
