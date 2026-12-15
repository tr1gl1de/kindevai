package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// IssueDetails is a card as GET /api/issues/{key} shows it.
type IssueDetails struct {
	Issue     domain.Issue
	Key       string
	BlockedBy []string // keys of open cards blocking it
	Task      *TaskSummary
	Links     []LinkDetails
	Names     map[string]string // user id -> login (assignee, creator)
	Provider  domain.Provider
	Linked    *domain.ImportProject // an archived card: the YouTrack project the tasks come from now, if linked
	CanRun    bool
	CanManage bool
	Source    *domain.IssueSource // where an imported card came from (KIN-252)
	// RunVersion is the card's run version the viewer sees (domain.CardStamp.Token); a run sends it back (KIN-385).
	RunVersion string
}

// LinkDetails is a link seen from the card.
type LinkDetails struct {
	Kind  string // blocks | blocked_by | relates
	Issue domain.Issue
	Key   string
	Done  bool
}

// CreateIssue is POST /api/projects/{id}/issues: any project member; an empty column means the first backlog
// (then todo) column; the card goes to the end of its column.
type CreateIssue struct {
	ProjectID string
	ColumnID  string
	Input     domain.IssueInput
	// RequestKey is the form submission's key (KIN-397): a retry with it gets the card the first try created.
	RequestKey string
}

// IssuePatch is PATCH /api/issues/{key}: nil fields stay. EstimateMinutes -1 clears the estimate.
type IssuePatch struct {
	Version         int64
	Title           *string
	Description     *string
	Priority        *string
	Assignee        *string
	Labels          *[]string
	EstimateMinutes *int
	BlockedNote     *string
	Repository      *string // "" clears it
}

// Move is POST /api/issues/{key}/move: to the column between AfterID and BeforeID (cards of that column; none =
// the end).
type Move struct {
	ColumnID   string
	AfterID    string
	BeforeID   string
	Version    int64
	CancelTask bool
}

// CreateIssue adds a card with the project's next key.
func (s *Service) CreateIssue(ctx context.Context, a projects.Actor, in CreateIssue) (IssueDetails, error) {
	if requestkey.Valid(in.RequestKey) != nil {
		return IssueDetails{}, &domain.ValidationError{Field: "requestKey", Code: "invalid"}
	}
	var key string
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, in.ProjectID)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		if done, found, err := s.earlierCard(ctx, in.ProjectID, a.UserID, in.RequestKey); err != nil {
			return err
		} else if found {
			key = done.Key(p.settings.Key).String()
			return nil
		}
		cols, byID, err := s.columnsByID(ctx, in.ProjectID)
		if err != nil {
			return err
		}
		col, err := pickColumn(cols, byID, in.ColumnID)
		if err != nil {
			return err
		}
		if err := s.checkRefs(ctx, in.ProjectID, in.Input.Assignee, in.Input.Labels, nil); err != nil {
			return err
		}
		if in.Input.Repository, err = s.repository(ctx, in.ProjectID, in.Input.Repository); err != nil {
			return err
		}
		_, key, err = s.addCard(ctx, a, p.settings, col, in.Input, in.RequestKey)
		return err
	})
	if err != nil {
		return IssueDetails{}, err
	}
	return s.Issue(ctx, a, key)
}

// earlierCard finds the card an earlier try of the same submission created (KIN-397): a retry whose first answer was
// lost gets it instead of a second card. A key past its window is let go of, and the try creates anew. Call it in the
// creating transaction.
func (s *Service) earlierCard(ctx context.Context, projectID, createdBy, key string) (domain.Issue, bool, error) {
	if key == "" || createdBy == "" {
		return domain.Issue{}, false, nil
	}
	i, err := s.Repo.IssueByRequestKey(ctx, projectID, createdBy, key)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.Issue{}, false, nil
	case err != nil:
		return domain.Issue{}, false, err
	case requestkey.Live(i.CreatedAt, s.Now()):
		return i, true, nil
	}
	return domain.Issue{}, false, s.Repo.ForgetIssueRequestKey(ctx, i.ID)
}

// addCard puts a new card at the end of the column with the project's next key, with its history and audit record.
// Call it in a transaction; the caller checked the actor's right, the column and the input's references.
func (s *Service) addCard(ctx context.Context, a projects.Actor, st domain.Settings, col domain.Column,
	in domain.IssueInput, requestKey string) (domain.Issue, string, error) {
	none := domain.Issue{}
	if n, err := s.Repo.CountIssues(ctx, st.ProjectID); err != nil {
		return none, "", err
	} else if n >= domain.MaxIssuesPerProject {
		return none, "", domain.ErrTooManyIssues
	}
	rank, err := s.rankAt(ctx, col.ID, "", "", "")
	if err != nil {
		return none, "", err
	}
	now := s.Now()
	i, err := domain.NewIssue(s.NewID(), st.ProjectID, st.TakeNumber(), col.ID, rank, in, a.UserID, now)
	if err != nil {
		return none, "", err
	}
	i.RequestKey = requestKey
	if err := s.Repo.CreateIssue(ctx, &i); err != nil {
		return none, "", err
	}
	if err := s.Repo.SaveSettings(ctx, &st); err != nil { // the counter; bumps the board version
		return none, "", err
	}
	key := i.Key(st.Key).String()
	if err := s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: i.ID, At: now, Actor: actorRef(a),
		Field: "created", New: key}}); err != nil {
		return none, "", err
	}
	if col.Category == domain.CategoryBlocked {
		if err := s.notifyManual(ctx, a, st, i); err != nil {
			return none, "", err
		}
	}
	return i, key, s.audit(ctx, a, KindIssueCreated, st.ProjectID, "issue:"+key, map[string]string{"title": i.Title})
}

// CardForTask adds the card of a task created outside the board (Tasks -> New task, KIN-296): assigned to the agent,
// in the column the state map gives a new task. It returns "" for a project whose tasks come from another tracker.
// Call it in the transaction that creates the task and links the card to it.
func (s *Service) CardForTask(ctx context.Context, a projects.Actor, projectID string, in domain.IssueInput) (id, key string, err error) {
	err = s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil || p.archived() {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		cols, byID, err := s.columnsByID(ctx, projectID)
		if err != nil {
			return err
		}
		cat, _ := domain.CategoryForTaskState("CREATED", p.settings.StateMap)
		col, ok := domain.FirstColumnOf(cols, cat)
		if !ok {
			if col, err = pickColumn(cols, byID, ""); err != nil {
				return err
			}
		}
		in.Assignee = domain.AssigneeAgent
		var i domain.Issue
		i, key, err = s.addCard(ctx, a, p.settings, col, in, "")
		id = i.ID
		return err
	})
	if err != nil {
		return "", "", err
	}
	return id, key, nil
}

// pickColumn returns the requested column of the project or its default one for new cards.
func pickColumn(cols []domain.Column, byID map[string]domain.Column, id string) (domain.Column, error) {
	if id != "" {
		c, ok := byID[id]
		if !ok {
			return domain.Column{}, &domain.ValidationError{Field: "columnId", Code: "column_unknown"}
		}
		return c, nil
	}
	for _, cat := range []domain.Category{domain.CategoryBacklog, domain.CategoryTodo} {
		for _, c := range cols {
			if c.Category == cat {
				return c, nil
			}
		}
	}
	if len(cols) == 0 {
		return domain.Column{}, domain.ErrNotFound
	}
	return cols[0], nil
}

// checkRefs validates the project-scoped references of a card: an assigned user sees the project, labels belong
// to it. prev holds the values already on the card, which stay valid (a member removed later stays assigned).
func (s *Service) checkRefs(ctx context.Context, projectID string, assignee domain.Assignee, labels []string,
	prev *domain.Issue) error {
	if err := assignee.Validate(); err != nil {
		return err
	}
	if uid := assignee.UserID(); uid != "" && (prev == nil || prev.Assignee != assignee) {
		ok, err := s.People.CanAssign(ctx, projectID, uid)
		if err != nil {
			return err
		}
		if !ok {
			return &domain.ValidationError{Field: "assignee", Code: "assignee_not_member"}
		}
	}
	if len(labels) == 0 {
		return nil
	}
	ls, err := s.Repo.Labels(ctx, projectID)
	if err != nil {
		return err
	}
	for _, id := range labels {
		if !slices.ContainsFunc(ls, func(l domain.Label) bool { return l.ID == id }) {
			return &domain.ValidationError{Field: "labelIds", Code: "label_unknown"}
		}
	}
	return nil
}

// repository checks the repository chosen for a card against the project's ("" stays ""), in the registry's spelling.
func (s *Service) repository(ctx context.Context, projectID, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if s.Repositories != nil {
		names, err := s.Repositories.Repositories(ctx, projectID)
		if err != nil {
			return "", err
		}
		if i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) }); i >= 0 {
			return names[i], nil
		}
	}
	return "", &domain.ValidationError{Field: "repository", Code: "repository_not_in_project"}
}

// rankAt returns a rank in the column between the cards after and before (ids; "" = start/end), ignoring the
// moving card self. Exhausted gaps respread the column once.
func (s *Service) rankAt(ctx context.Context, columnID, self, after, before string) (domain.Rank, error) {
	for attempt := 0; ; attempt++ {
		prev, next, err := s.neighbours(ctx, columnID, self, after, before)
		if err != nil {
			return "", err
		}
		r, err := domain.RankBetween(prev, next)
		if errors.Is(err, domain.ErrRankExhausted) && attempt == 0 {
			if err := s.Repo.Respread(ctx, columnID); err != nil {
				return "", err
			}
			continue
		}
		if errors.Is(err, domain.ErrRankExhausted) { // still no room after a respread: the client's view is stale
			return "", domain.ErrConflict
		}
		if errors.Is(err, domain.ErrRankOrder) {
			return "", &domain.ValidationError{Field: "beforeId", Code: "neighbours_order"}
		}
		return r, err
	}
}

// neighbours resolves the ranks around the target spot.
func (s *Service) neighbours(ctx context.Context, columnID, self, after, before string) (domain.Rank, domain.Rank, error) {
	rankOf := func(id, field string) (domain.Rank, error) {
		if id == self {
			return "", &domain.ValidationError{Field: field, Code: "neighbour_self"}
		}
		i, err := s.Repo.Issue(ctx, id)
		if errors.Is(err, domain.ErrNotFound) || (err == nil && i.ColumnID != columnID) {
			return "", &domain.ValidationError{Field: field, Code: "neighbour_unknown"}
		}
		return i.Rank, err
	}
	if after == "" && before == "" {
		last, err := s.Repo.LastRank(ctx, columnID, self)
		return last, "", err
	}
	var prev, next domain.Rank
	var err error
	if after != "" {
		if prev, err = rankOf(after, "afterId"); err != nil {
			return "", "", err
		}
	}
	if before != "" {
		if next, err = rankOf(before, "beforeId"); err != nil {
			return "", "", err
		}
	}
	if after != "" && before != "" {
		return prev, next, nil
	}
	var selfRank domain.Rank
	if self != "" {
		if i, err := s.Repo.Issue(ctx, self); err == nil && i.ColumnID == columnID {
			selfRank = i.Rank
		}
	}
	ranks, err := s.Repo.ColumnRanks(ctx, columnID)
	if err != nil {
		return "", "", err
	}
	ranks = slices.DeleteFunc(ranks, func(r domain.Rank) bool { return selfRank != "" && r == selfRank })
	if after != "" { // the next card after it
		for _, r := range ranks {
			if r > prev {
				return prev, r, nil
			}
		}
		return prev, "", nil
	}
	var p domain.Rank // the card before it
	for _, r := range ranks {
		if r >= next {
			break
		}
		p = r
	}
	return p, next, nil
}

// Issue is GET /api/issues/{key}.
func (s *Service) Issue(ctx context.Context, a projects.Actor, key string) (IssueDetails, error) {
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return IssueDetails{}, err
	}
	return s.details(ctx, p, i)
}

func (s *Service) details(ctx context.Context, p project, i domain.Issue) (IssueDetails, error) {
	_, cols, err := s.columnsByID(ctx, i.ProjectID)
	if err != nil {
		return IssueDetails{}, err
	}
	d := IssueDetails{Issue: i, Key: i.Key(p.settings.Key).String(), Provider: p.settings.Provider,
		CanRun: p.access.CanStartAgent() && !p.archived(), CanManage: p.access.CanManageTracker() && !p.archived()}
	if d.Linked, err = s.linkedProject(ctx, p); err != nil {
		return IssueDetails{}, err
	}
	links, err := s.Repo.Links(ctx, i.ID)
	if err != nil {
		return IssueDetails{}, err
	}
	others := make([]string, 0, len(links))
	for _, l := range links {
		others = append(others, otherEnd(l, i.ID))
	}
	linked, err := s.Repo.IssuesByIDs(ctx, others)
	if err != nil {
		return IssueDetails{}, err
	}
	byID := make(map[string]domain.Issue, len(linked))
	for _, o := range linked {
		byID[o.ID] = o
	}
	for _, l := range links {
		o, ok := byID[otherEnd(l, i.ID)]
		if !ok {
			continue
		}
		kind := string(l.Kind)
		if l.Kind == domain.LinkBlocks && l.To == i.ID {
			kind = "blocked_by"
		}
		ld := LinkDetails{Kind: kind, Issue: o, Key: o.Key(p.settings.Key).String(),
			Done: cols[o.ColumnID].Category == domain.CategoryDone}
		d.Links = append(d.Links, ld)
		if kind == "blocked_by" && !ld.Done {
			d.BlockedBy = append(d.BlockedBy, ld.Key)
		}
	}
	slices.SortStableFunc(d.Links, func(x, y LinkDetails) int { return x.Issue.Number - y.Issue.Number })
	slices.Sort(d.BlockedBy)
	ts, err := s.tasks(ctx, []string{i.ID})
	if err != nil {
		return IssueDetails{}, err
	}
	if t, ok := ts[i.ID]; ok {
		d.Task = &t
	}
	if src, err := s.Repo.SourceOfIssue(ctx, i.ID); err == nil {
		d.Source = &src
	} else if !errors.Is(err, domain.ErrNotFound) {
		return IssueDetails{}, err
	}
	stamp, err := s.Repo.CardStamp(ctx, i.ID)
	if err != nil {
		return IssueDetails{}, err
	}
	d.RunVersion = stamp.Token()
	d.Names, err = s.People.Names(ctx, nonEmpty(i.Assignee.UserID(), i.CreatedBy))
	return d, err
}

func otherEnd(l domain.Link, id string) string {
	if l.From == id {
		return l.To
	}
	return l.From
}

func nonEmpty(ids ...string) []string { return uniq(ids) }

// uniq returns the distinct non-empty ids, sorted.
func uniq(ids []string) []string {
	out := slices.Compact(slices.Sorted(slices.Values(ids)))
	return slices.DeleteFunc(out, func(s string) bool { return s == "" })
}

// PatchIssue is PATCH /api/issues/{key}: any project member; a stale version is domain.ErrConflict.
func (s *Service) PatchIssue(ctx context.Context, a projects.Actor, key string, in IssuePatch) (IssueDetails, error) {
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, i, err := s.issueByKey(ctx, a, key)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		if i.Version != in.Version {
			return domain.ErrConflict
		}
		next := domain.IssueInput{Title: i.Title, Description: i.Description, Priority: i.Priority,
			Assignee: i.Assignee, Labels: i.Labels, EstimateMinutes: i.EstimateMinutes, BlockedNote: i.BlockedNote,
			Repository: i.Repository}
		apply(in.Title, &next.Title)
		apply(in.Description, &next.Description)
		apply(in.BlockedNote, &next.BlockedNote)
		if in.Repository != nil && *in.Repository != i.Repository { // the old choice stays valid for other edits
			if next.Repository, err = s.repository(ctx, i.ProjectID, *in.Repository); err != nil {
				return err
			}
		}
		if in.Priority != nil {
			next.Priority = domain.Priority(*in.Priority)
			if next.Priority == "" {
				return &domain.ValidationError{Field: "priority", Code: "priority"}
			}
		}
		if in.Assignee != nil {
			next.Assignee = domain.Assignee(*in.Assignee)
		}
		if in.Labels != nil {
			next.Labels = *in.Labels
		}
		if in.EstimateMinutes != nil {
			if *in.EstimateMinutes == -1 {
				next.EstimateMinutes = nil
			} else {
				m := *in.EstimateMinutes
				next.EstimateMinutes = &m
			}
		}
		if err := s.checkRefs(ctx, i.ProjectID, next.Assignee, next.Labels, &i); err != nil {
			return err
		}
		before := i
		now := s.Now()
		if err := i.Edit(next, now); err != nil {
			return err
		}
		events := diff(before, i, now, actorRef(a))
		if len(events) == 0 {
			return nil
		}
		if err := s.Repo.SaveIssue(ctx, &i); err != nil {
			return err
		}
		if err := s.Repo.AppendEvents(ctx, events); err != nil {
			return err
		}
		return s.Repo.BumpBoard(ctx, i.ProjectID)
	})
	if err != nil {
		return IssueDetails{}, err
	}
	return s.Issue(ctx, a, key)
}

func apply(v *string, dst *string) {
	if v != nil {
		*dst = *v
	}
}

func estimate(m *int) string {
	if m == nil {
		return ""
	}
	return strconv.Itoa(*m)
}

// diff is the history of an edit: one event per changed field. A description is not copied into the feed (up to
// 64 KiB each time); its event only says that it changed.
func diff(old, cur domain.Issue, now time.Time, actor string) []domain.IssueEvent {
	var out []domain.IssueEvent
	add := func(field, o, n string) {
		if o != n {
			out = append(out, domain.IssueEvent{IssueID: cur.ID, At: now, Actor: actor, Field: field, Old: o, New: n})
		}
	}
	add("title", old.Title, cur.Title)
	if old.Description != cur.Description {
		out = append(out, domain.IssueEvent{IssueID: cur.ID, At: now, Actor: actor, Field: "description"})
	}
	add("priority", string(old.Priority), string(cur.Priority))
	add("assignee", string(old.Assignee), string(cur.Assignee))
	ol, nl := slices.Sorted(slices.Values(old.Labels)), slices.Sorted(slices.Values(cur.Labels))
	add("labels", strings.Join(ol, ","), strings.Join(nl, ","))
	add("estimate", estimate(old.EstimateMinutes), estimate(cur.EstimateMinutes))
	add("blockedNote", old.BlockedNote, cur.BlockedNote)
	add("repository", old.Repository, cur.Repository)
	return out
}

// DeleteIssue is DELETE /api/issues/{key}: the Owner and the project admin; a card whose agent task is active is
// not deleted (domain.ErrActiveTask).
func (s *Service) DeleteIssue(ctx context.Context, a projects.Actor, key string, version int64) error {
	var issueID string
	var files []domain.Attachment // its files go with it (KIN-250)
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, i, err := s.issueByKey(ctx, a, key)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanManageTracker()); err != nil {
			return err
		}
		if i.Version != version {
			return domain.ErrConflict
		}
		if active, err := s.activeTask(ctx, i.ID); err != nil {
			return err
		} else if active {
			return domain.ErrActiveTask
		}
		if s.AttachmentRows != nil {
			if files, err = s.AttachmentRows.IssueAttachments(ctx, i.ID); err != nil {
				return err
			}
		}
		issueID = i.ID
		if err := s.Repo.DeleteIssue(ctx, i.ID, version); err != nil {
			return err
		}
		if err := s.Repo.BumpBoard(ctx, i.ProjectID); err != nil {
			return err
		}
		return s.audit(ctx, a, KindIssueDeleted, i.ProjectID, "issue:"+key, map[string]string{"title": i.Title})
	})
	if err != nil {
		return err
	}
	s.removeCardFiles(issueID, files)
	return nil
}

// MoveIssue is POST /api/issues/{key}/move: any project member. A card whose agent task is active moves freely
// between in-progress, review and blocked columns; to backlog/todo/done only with CancelTask, which cancels the
// task (RFC §3.5). WIP limits warn on the board, they do not refuse.
func (s *Service) MoveIssue(ctx context.Context, a projects.Actor, key string, m Move) (IssueDetails, error) {
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, i, err := s.issueByKey(ctx, a, key)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		if i.Version != m.Version {
			return domain.ErrConflict
		}
		_, cols, err := s.columnsByID(ctx, i.ProjectID)
		if err != nil {
			return err
		}
		to, ok := cols[m.ColumnID]
		if !ok {
			return &domain.ValidationError{Field: "columnId", Code: "column_unknown"}
		}
		from := cols[i.ColumnID]
		if to.ID != from.ID && !freeForActiveTask(to.Category) {
			if err := s.cancelIfActive(ctx, a, i.ID, m.CancelTask); err != nil {
				return err
			}
		}
		rank, err := s.rankAt(ctx, to.ID, i.ID, m.AfterID, m.BeforeID)
		if err != nil {
			return err
		}
		now := s.Now()
		i.ColumnID, i.Rank, i.UpdatedAt = to.ID, rank, now
		if err := s.Repo.SaveIssue(ctx, &i); err != nil {
			return err
		}
		if err := s.Repo.BumpBoard(ctx, i.ProjectID); err != nil {
			return err
		}
		if to.ID == from.ID {
			return nil
		}
		if err := s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: i.ID, At: now, Actor: actorRef(a),
			Field: "column", Old: from.Name, New: to.Name}}); err != nil {
			return err
		}
		if err := s.audit(ctx, a, KindIssueMoved, i.ProjectID, "issue:"+key,
			map[string]string{"from": from.Name, "to": to.Name}); err != nil {
			return err
		}
		if to.Category == domain.CategoryBlocked && from.Category != domain.CategoryBlocked {
			if err := s.notifyManual(ctx, a, p.settings, i); err != nil {
				return err
			}
		}
		if s.Runs != nil && to.ID == p.settings.AutoRunColumnID {
			return s.Runs.AutoRun(ctx, a, p.settings, i)
		}
		return nil
	})
	if err != nil {
		return IssueDetails{}, err
	}
	return s.Issue(ctx, a, key)
}

func freeForActiveTask(c domain.Category) bool {
	return c == domain.CategoryInProgress || c == domain.CategoryReview || c == domain.CategoryBlocked
}

func (s *Service) cancelIfActive(ctx context.Context, a projects.Actor, issueID string, confirmed bool) error {
	active, err := s.activeTask(ctx, issueID)
	if err != nil || !active {
		return err
	}
	c, ok := s.Workflow.(TaskCanceller)
	if !confirmed || !ok {
		return domain.ErrActiveTask
	}
	return c.CancelForIssue(ctx, issueID, a)
}
