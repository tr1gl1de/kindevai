package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// The board and the list of a project's YouTrack issues (KIN-378), from the copy: no request here reaches YouTrack.

// How many of a column's issues a board carries, the most recently changed first; the list has all of them.
const (
	BoardColumnLimit = 200
	BoardDoneLimit   = 50
	BoardListPage    = 50
	maxBoardQuery    = 200
	maxBoardFacets   = 200
)

// ErrBoardClosed: the project's member may not see the YouTrack issues, because the Owner has not opened them.
var ErrBoardClosed = errors.New("the owner has not opened the youtrack issues to the project's members")

// NoAssignee selects the issues nobody is assigned to.
const NoAssignee = "none"

// BoardFilter narrows a board or a list; empty fields do not.
type BoardFilter struct {
	Assignee string // a YouTrack login, or NoAssignee
	Priority string
	Tag      string
	State    string
	Agent    bool   // only issues an agent has worked on
	Query    string // an id, a number or a part of the title
}

// BoardSelect is the filter as the store applies it.
type BoardSelect struct {
	BoardFilter
	Number     int64    // the issue with this number, or with Query in its title; 0: any
	IDs        []string // with ByID: only these
	ByID       bool
	Restricted bool // include the issues that only some people see in YouTrack
}

// StateCount is how many issues have a state.
type StateCount struct {
	State    string
	Resolved bool
	Count    int
}

// BoardFacets are the values there are to filter by.
type BoardFacets struct {
	Assignees  []BoardPerson
	Priorities []string
	Tags       []string
	States     []string
	Closing    []string // the states of the columns that resolve an issue
}

// BoardPerson is a YouTrack user.
type BoardPerson struct{ Login, Name string }

// BoardReader reads the copies.
type BoardReader interface {
	Binding(ctx context.Context, projectID string) (domain.Binding, error)
	BoardAccess(ctx context.Context, projectID string) (domain.BoardAccess, error)
	BoardSync(ctx context.Context, projectID string) (domain.BoardSync, error) // domain.ErrNotFound before the first attempt
	CountBoardIssues(ctx context.Context, projectID string, s BoardSelect) ([]StateCount, error)
	// BoardIssuesByState returns up to limit issues of each state, the newest change first.
	BoardIssuesByState(ctx context.Context, projectID string, s BoardSelect, limit int) ([]domain.BoardIssue, error)
	BoardIssueList(ctx context.Context, projectID string, s BoardSelect, offset, limit int) ([]domain.BoardIssue, error)
	StoredBoardIssue(ctx context.Context, projectID, issueID string) (domain.BoardIssue, error) // domain.ErrNotFound
	BoardFacets(ctx context.Context, projectID string, restricted bool, limit int) (BoardFacets, error)
	// LinkStates returns the links of the issues to issues the reader may see (owner: all of the copy).
	LinkStates(ctx context.Context, keys []domain.IssueKey, owner bool) ([]domain.LinkState, error)
	// BoardMoves returns the cards whose move is on its way or was refused, by issue id (KIN-381).
	BoardMoves(ctx context.Context, projectID string) (map[string]domain.IssueMove, error)
	// HurryBoard has the board read at the next tick, unless YouTrack asked for a pause.
	HurryBoard(ctx context.Context, projectID string) error
}

// IssueTask is the workflow task of an issue.
type IssueTask struct {
	ID          string
	State       string
	BlockReason string
}

// IssueBlocker is what holds an issue's task and who must act.
type IssueBlocker struct {
	Kind, Action             string
	WhoKind, WhoID, WhoLabel string
	Since                    time.Time
}

// IssueWork is what the agents do with an issue.
type IssueWork struct {
	Task     IssueTask
	Blockers []IssueBlocker
}

// BoardWork tells the agents' work on a project's YouTrack issues, by issue id. Trusted: the caller checked access.
type BoardWork interface {
	IssueWork(ctx context.Context, projectID string) (map[string]IssueWork, error)
}

// Viewers is the projects context's check: may the account see the project?
type Viewers interface {
	CanView(ctx context.Context, projectID, userID string) (bool, error)
}

// Boards answers what people see of the copies.
type Boards struct {
	Integrations *Service
	Store        BoardReader
	Viewers      Viewers
	Work         BoardWork
	Details      *IssueDetails
}

// BoardStatus says how far the copy can be trusted.
type BoardStatus struct {
	ShortName string
	BaseURL   string
	Access    domain.BoardAccess
	Reading   bool // the first reading is not over
	Read      int  // issues in the copy so far
	SyncedAt  *time.Time
	Problem   domain.BoardProblem
	RetryAt   *time.Time
	Truncated bool
	Source    domain.BoardSource
	AgileName string
}

// BoardColumnView is a column with its issues counted under the filter.
type BoardColumnView struct {
	domain.BoardColumn
	Count int
	Shown int
}

// BoardPageView is a board.
type BoardPageView struct {
	Status  BoardStatus
	Columns []BoardColumnView
	Issues  []BoardCard // in column order
	Facets  BoardFacets
}

// BoardCard is an issue with its column and the agents' work.
type BoardCard struct {
	domain.BoardIssue
	ColumnID  string
	Work      *IssueWork
	Move      *domain.IssueMove
	Relations domain.Relations // its links in numbers, on the board and the list
}

// BoardList is a page of the list.
type BoardList struct {
	Status BoardStatus
	Issues []BoardCard
	Total  int
	Facets BoardFacets
}

// opened is a board the actor may look at.
type opened struct {
	projectID string
	owner     bool
	status    BoardStatus
	sync      domain.BoardSync
	work      map[string]IssueWork
	moves     map[string]domain.IssueMove
}

// open checks that the actor may see the project's YouTrack issues. Somebody outside the project learns nothing.
func (b *Boards) open(ctx context.Context, actor auth.Principal, projectID string) (opened, error) {
	o := opened{projectID: projectID, owner: actor.Owner}
	ok, err := b.Viewers.CanView(ctx, projectID, actor.UserID)
	if err != nil {
		return o, err
	}
	if !ok {
		return o, domain.ErrNotFound
	}
	if ok, err := b.Integrations.usesYouTrack(ctx, projectID); err != nil {
		return o, err
	} else if !ok {
		return o, domain.ErrLocalTracker
	}
	link, err := b.Store.Binding(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return o, domain.ErrNotBound
	}
	if err != nil {
		return o, err
	}
	access, err := b.Store.BoardAccess(ctx, projectID)
	if err != nil {
		return o, err
	}
	if !actor.Owner && access != domain.BoardForMembers {
		return o, ErrBoardClosed
	}
	conn, err := b.Integrations.Store.YouTrack(ctx)
	if err != nil {
		return o, err
	}
	o.status = BoardStatus{ShortName: link.ShortName, BaseURL: conn.BaseURL, Access: access, Reading: true}
	switch o.sync, err = b.Store.BoardSync(ctx, projectID); {
	case errors.Is(err, domain.ErrNotFound):
	case err != nil:
		return o, err
	default:
		s := o.sync
		o.status.Reading, o.status.SyncedAt, o.status.Problem, o.status.RetryAt = s.ReadyAt == nil, s.SyncedAt, s.Problem, s.RetryAt
		o.status.Truncated, o.status.Source, o.status.AgileName = s.Truncated, s.Schema.Source, s.Schema.Board
		if o.status.Reading {
			o.status.Read = s.PassSkip
		}
	}
	if o.work, err = b.Work.IssueWork(ctx, projectID); err != nil {
		return o, err
	}
	if o.moves, err = b.Store.BoardMoves(ctx, projectID); err != nil {
		return o, err
	}
	now := b.Integrations.Now()
	maps.DeleteFunc(o.moves, func(_ string, m domain.IssueMove) bool { return m.Stale(now) }) // KIN-641
	return o, nil
}

func (o opened) sel(f BoardFilter) (BoardSelect, error) {
	s := BoardSelect{BoardFilter: f, Restricted: o.owner}
	s.Query = strings.TrimSpace(f.Query)
	if len(s.Query) > maxBoardQuery {
		return s, &domain.ValidationError{Field: "q", Code: "query_too_long"}
	}
	number, named := strings.CutPrefix(strings.ToUpper(s.Query), o.status.ShortName+"-")
	if n, err := strconv.ParseInt(number, 10, 64); err == nil && n > 0 && number == strconv.FormatInt(n, 10) && len(number) <= 10 {
		if s.Number = n; named {
			s.Query = ""
		}
	}
	if f.Agent {
		s.ByID = true
		for id := range o.work {
			s.IDs = append(s.IDs, id)
		}
	}
	return s, nil
}

func (o opened) card(i domain.BoardIssue, column string) BoardCard {
	c := BoardCard{BoardIssue: i, ColumnID: column}
	if w, ok := o.work[i.ID]; ok {
		c.Work = &w
	}
	if m, ok := o.moves[i.ID]; ok {
		c.Move = &m
	}
	return c
}

// Version identifies what Board and List would answer to this actor, without reading the issues (the ETag).
func (b *Boards) Version(ctx context.Context, actor auth.Principal, projectID string) (string, error) {
	o, err := b.open(ctx, actor, projectID)
	if err != nil {
		return "", err
	}
	return o.version(), nil
}

func (o opened) version() string {
	h := fnv.New64a()
	at := func(t *time.Time) int64 {
		if t == nil {
			return 0
		}
		return t.Unix()
	}
	st := o.status
	_, _ = fmt.Fprintf(h, "%t|%s|%s|%s|%t|%d|%d|%s|%d\n", o.owner, st.ShortName, st.BaseURL, st.Access, st.Reading, st.Read, at(st.SyncedAt),
		st.Problem, at(st.RetryAt))
	ids := make([]string, 0, len(o.work))
	for id := range o.work {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		w := o.work[id]
		_, _ = fmt.Fprintf(h, "%s|%v\n", id, w.Task)
		for _, x := range w.Blockers {
			_, _ = fmt.Fprintf(h, "%s|%s|%s|%s|%q|%d\n", x.Kind, x.Action, x.WhoKind, x.WhoID, x.WhoLabel, x.Since.Unix())
		}
	}
	// A refusal stops being told by the clock alone, so the tag names the ones that are (KIN-641).
	for _, id := range slices.Sorted(maps.Keys(o.moves)) {
		_, _ = fmt.Fprintf(h, "%s|%s\n", id, o.moves[id].Refused)
	}
	return strconv.FormatInt(o.sync.Version, 36) + "-" + strconv.FormatUint(h.Sum64(), 36)
}

// columns are the schema's, plus the states it does not have: all of them when the columns could not be read, one column
// for the rest otherwise.
func (o opened) columns(counts []StateCount) []BoardColumnView {
	var out []BoardColumnView
	if len(o.sync.Schema.Columns) == 0 {
		slices.SortStableFunc(counts, func(a, b StateCount) int {
			return cmp.Or(cmp.Compare(b2i(a.Resolved), b2i(b.Resolved)), strings.Compare(a.State, b.State))
		})
		for _, c := range counts {
			i := slices.IndexFunc(out, func(x BoardColumnView) bool { return x.States[0] == c.State })
			if i < 0 && len(out) < domain.MaxBoardColumns {
				out = append(out, BoardColumnView{BoardColumn: domain.BoardColumn{ID: "s" + strconv.Itoa(len(out)), Name: c.State,
					States: []string{c.State}, Resolved: c.Resolved}})
				i = len(out) - 1
			}
			if i >= 0 {
				out[i].Count += c.Count
			}
		}
		return out
	}
	for _, c := range o.sync.Schema.Columns {
		out = append(out, BoardColumnView{BoardColumn: c})
	}
	rest := BoardColumnView{BoardColumn: domain.BoardColumn{ID: domain.OtherColumn}}
	for _, c := range counts {
		id := o.sync.Schema.ColumnOf(c.State)
		if i := slices.IndexFunc(out, func(x BoardColumnView) bool { return x.ID == id }); i >= 0 {
			out[i].Count += c.Count
			continue
		}
		if !slices.Contains(rest.States, c.State) {
			rest.States = append(rest.States, c.State)
		}
		rest.Count += c.Count
	}
	if rest.Count > 0 {
		out = append(out, rest)
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Board is the project's board.
func (b *Boards) Board(ctx context.Context, actor auth.Principal, projectID string, f BoardFilter) (BoardPageView, string, error) {
	o, err := b.open(ctx, actor, projectID)
	if err != nil {
		return BoardPageView{}, "", err
	}
	s, err := o.sel(f)
	if err != nil {
		return BoardPageView{}, "", err
	}
	counts, err := b.Store.CountBoardIssues(ctx, projectID, s)
	if err != nil {
		return BoardPageView{}, "", err
	}
	v := BoardPageView{Status: o.status, Columns: o.columns(counts), Issues: []BoardCard{}}
	issues, err := b.Store.BoardIssuesByState(ctx, projectID, s, BoardColumnLimit)
	if err != nil {
		return BoardPageView{}, "", err
	}
	byColumn := map[string][]domain.BoardIssue{}
	for _, i := range issues {
		for _, c := range v.Columns {
			if slices.ContainsFunc(c.States, func(x string) bool { return strings.EqualFold(x, i.State) }) {
				byColumn[c.ID] = append(byColumn[c.ID], i)
				break
			}
		}
	}
	for n := range v.Columns {
		c := &v.Columns[n]
		list := byColumn[c.ID]
		slices.SortStableFunc(list, func(x, y domain.BoardIssue) int {
			return cmp.Or(cmp.Compare(y.Updated, x.Updated), cmp.Compare(y.Number(), x.Number()))
		})
		limit := BoardColumnLimit
		if c.Resolved {
			limit = BoardDoneLimit
		}
		list = list[:min(len(list), limit)]
		c.Shown = len(list)
		for _, i := range list {
			v.Issues = append(v.Issues, o.card(i, c.ID))
		}
	}
	if err := b.relate(ctx, o, v.Issues); err != nil {
		return BoardPageView{}, "", err
	}
	v.Facets, err = b.facets(ctx, o)
	return v, o.version(), err
}

// List is a page of the project's issues, the newest change first.
func (b *Boards) List(ctx context.Context, actor auth.Principal, projectID string, f BoardFilter, offset int) (BoardList, error) {
	o, err := b.open(ctx, actor, projectID)
	if err != nil {
		return BoardList{}, err
	}
	s, err := o.sel(f)
	if err != nil {
		return BoardList{}, err
	}
	counts, err := b.Store.CountBoardIssues(ctx, projectID, s)
	if err != nil {
		return BoardList{}, err
	}
	v := BoardList{Status: o.status, Issues: []BoardCard{}}
	for _, c := range counts {
		v.Total += c.Count
	}
	issues, err := b.Store.BoardIssueList(ctx, projectID, s, max(offset, 0), BoardListPage)
	if err != nil {
		return BoardList{}, err
	}
	for _, i := range issues {
		v.Issues = append(v.Issues, o.card(i, ""))
	}
	if err := b.relate(ctx, o, v.Issues); err != nil {
		return BoardList{}, err
	}
	v.Facets, err = b.facets(ctx, o)
	return v, err
}

// relate puts the numbers of their links on the cards, with one query.
func (b *Boards) relate(ctx context.Context, o opened, cards []BoardCard) error {
	keys := make([]domain.IssueKey, len(cards))
	for n, c := range cards {
		keys[n] = domain.IssueKey{ProjectID: o.projectID, IssueID: c.ID}
	}
	by, err := b.Relations(ctx, keys, o.owner)
	for n := range cards {
		cards[n].Relations = by[keys[n]]
	}
	return err
}

// Relations counts the links of the copies' issues as the reader may see them. Trusted: the caller checked that the reader
// sees the projects; owner says it is the Owner, who also sees restricted issues and closed boards.
func (b *Boards) Relations(ctx context.Context, keys []domain.IssueKey, owner bool) (map[domain.IssueKey]domain.Relations, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	states, err := b.Store.LinkStates(ctx, keys, owner)
	if err != nil {
		return nil, err
	}
	return domain.SummarizeLinks(states), nil
}

// facets lists the states in the order of the columns.
func (b *Boards) facets(ctx context.Context, o opened) (BoardFacets, error) {
	f, err := b.Store.BoardFacets(ctx, o.projectID, o.owner, maxBoardFacets)
	if err != nil {
		return f, err
	}
	var order []string
	for _, c := range o.sync.Schema.Columns {
		order = append(order, c.States...)
		if c.Resolved {
			f.Closing = append(f.Closing, c.States...)
		}
	}
	place := func(s string) int {
		if i := slices.Index(order, s); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(f.States, func(x, y string) int { return cmp.Compare(place(x), place(y)) })
	return f, nil
}

// BoardIssueView is the page of an issue.
type BoardIssueView struct {
	Status  BoardStatus
	Card    BoardCard
	Detail  *domain.IssueDetail // nil until YouTrack has answered
	ReadAt  *time.Time          // when the details were read
	Loading bool
	Problem domain.BoardProblem // why the last reading of the details failed
}

// Issue is the page of an issue: the copy's fields at once, the rest as soon as it is read. fresh asks YouTrack again.
func (b *Boards) Issue(ctx context.Context, actor auth.Principal, projectID, issueID string, fresh bool) (BoardIssueView, error) {
	o, i, err := b.issue(ctx, actor, projectID, issueID)
	if err != nil {
		return BoardIssueView{}, err
	}
	v := BoardIssueView{Status: o.status, Card: o.card(i, "")}
	r, err := b.Details.Get(ctx, actor.UserID, projectID, i.ID, fresh)
	if err != nil {
		return v, err
	}
	v.Loading, v.Problem, v.ReadAt = r.Loading, r.Problem, r.ReadAt
	if r.Detail != nil {
		d := *r.Detail
		if !o.owner {
			d = d.ForMember(o.status.ShortName)
		}
		v.Detail = &d
	}
	return v, nil
}

// issue finds an issue the actor may see in the copy; domain.ErrIssueNotFound otherwise, also for a restricted one.
func (b *Boards) issue(ctx context.Context, actor auth.Principal, projectID, issueID string) (opened, domain.BoardIssue, error) {
	o, err := b.open(ctx, actor, projectID)
	if err != nil {
		return o, domain.BoardIssue{}, err
	}
	id, err := domain.NewIssueID(issueID)
	if err != nil {
		return o, domain.BoardIssue{}, domain.ErrIssueNotFound
	}
	i, err := b.Store.StoredBoardIssue(ctx, projectID, id)
	if errors.Is(err, domain.ErrNotFound) || err == nil && i.Restricted && !o.owner {
		return o, domain.BoardIssue{}, domain.ErrIssueNotFound
	}
	return o, i, err
}

// CheckSetAccess answers SetAccess's refusals without changing anything and reports whether it would open the board
// to the project's members (KIN-452: only a loosening asks for a step-up).
func (b *Boards) CheckSetAccess(ctx context.Context, actor auth.Principal, projectID, access string) (bool, error) {
	if err := ownerOnly(actor); err != nil {
		return false, err
	}
	if access == "" {
		return false, &domain.ValidationError{Field: "boardAccess", Code: "required"}
	}
	link, err := b.Store.Binding(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, domain.ErrNotBound
	}
	if err != nil {
		return false, err
	}
	l, err := b.Integrations.CheckBindYouTrackProject(ctx, actor, projectID, link.ShortName, access)
	return l != BindNothing, err
}

// SetAccess says who sees the project's YouTrack issues (Owner only).
func (b *Boards) SetAccess(ctx context.Context, actor auth.Principal, projectID, access string) (domain.BoardAccess, error) {
	if err := ownerOnly(actor); err != nil {
		return "", err
	}
	if access == "" {
		return "", &domain.ValidationError{Field: "boardAccess", Code: "required"}
	}
	link, err := b.Store.Binding(ctx, projectID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", domain.ErrNotBound
	}
	if err != nil {
		return "", err
	}
	pi, err := b.Integrations.BindYouTrackProject(ctx, actor, projectID, link.ShortName, access)
	return pi.BoardAccess, err
}

// Refresh has the project's issues read again at once.
func (b *Boards) Refresh(ctx context.Context, actor auth.Principal, projectID string) error {
	if _, err := b.open(ctx, actor, projectID); err != nil {
		return err
	}
	return b.Store.HurryBoard(ctx, projectID)
}
