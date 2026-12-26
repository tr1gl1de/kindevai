package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// DefaultDoneLimit is how many of the newest cards a done column shows (RFC §6).
const DefaultDoneLimit = 50

// BoardQuery is GET /api/projects/{id}/board's filter as the client sends it.
type BoardQuery struct {
	Assignee string // "agent", "user:<id>", "none" or ""
	LabelID  string
	Priority string
	Blocked  bool
	Query    string
}

// Board is a project's board: columns with counts, the filtered cards in column and rank order, and what each
// card shows of its blockers, task and assignee. Version is the ETag.
type Board struct {
	Settings      domain.Settings
	Columns       []domain.Column
	Counts        map[string]int
	Issues        []domain.Issue
	BlockedBy     map[string][]string         // card id -> keys of open cards blocking it
	Blocks        map[string][]string         // card id -> keys of the open cards it blocks while it is open (KIN-278)
	Relations     map[string]domain.Relations // card id -> its links in numbers (KIN-688)
	Tasks         map[string]TaskSummary
	Labels        []domain.Label
	Names         map[string]string
	DoneTruncated bool
	Blockers      map[string][]Blocker  // card id -> what holds it (KIN-244)
	BlockersStamp string                // changes with what is not in the version: blockers, the link (BoardVersion)
	Linked        *domain.ImportProject // an archive: the YouTrack project the tasks come from now, if linked
}

// BoardVersion returns the board's current version and blockers stamp (together its ETag) for a conditional GET,
// without loading the cards.
func (s *Service) BoardVersion(ctx context.Context, a projects.Actor, projectID string) (int64, string, error) {
	p, err := s.open(ctx, a, projectID)
	if err != nil {
		return 0, "", err
	}
	linked, err := s.linkedProject(ctx, p)
	if err != nil || s.Blockers == nil {
		return p.settings.BoardVersion, linkStamp(linked), err
	}
	work, err := s.Blockers.Work.WorkBlockers(ctx, []string{projectID})
	return p.settings.BoardVersion, stamp(work) + linkStamp(linked), err
}

// linkedProject is the YouTrack project an archived board points to; nil for a local board, and while the project is
// not linked or YouTrack is not connected.
func (s *Service) linkedProject(ctx context.Context, p project) (*domain.ImportProject, error) {
	if !p.archived() || s.Linked == nil {
		return nil, nil
	}
	l, err := s.Linked.LinkedProject(ctx, p.settings.ProjectID)
	if errors.Is(err, domain.ErrImportUnlinked) || errors.Is(err, ErrSourceNotConnected) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

func linkStamp(l *domain.ImportProject) string {
	if l == nil {
		return ""
	}
	return "|" + l.URL()
}

// Board is GET /api/projects/{id}/board. It runs a fixed number of queries whatever the number of cards.
func (s *Service) Board(ctx context.Context, a projects.Actor, projectID string, q BoardQuery) (Board, error) {
	p, err := s.open(ctx, a, projectID)
	if err != nil {
		return Board{}, err
	}
	f := BoardFilter{ProjectID: projectID, LabelID: q.LabelID, BlockedOnly: q.Blocked, DoneLimit: DefaultDoneLimit}
	switch q.Assignee {
	case "":
	case "none":
		f.Unassigned = true
	default:
		f.Assignee = domain.Assignee(q.Assignee)
		if err := f.Assignee.Validate(); err != nil {
			return Board{}, err
		}
	}
	if q.Priority != "" {
		if f.Priority = domain.Priority(q.Priority); !f.Priority.Valid() {
			return Board{}, &domain.ValidationError{Field: "priority", Code: "priority"}
		}
	}
	text := strings.TrimSpace(q.Query)
	if len(text) > 200 {
		return Board{}, &domain.ValidationError{Field: "q", Code: "query_too_long"}
	}
	if k, err := domain.ParseIssueKey(strings.ToUpper(text)); err == nil && k.Key == p.settings.Key {
		f.Number = k.Number
	} else {
		f.Query = text
	}
	b := Board{Settings: p.settings}
	if b.Columns, err = s.Repo.Columns(ctx, projectID); err != nil {
		return Board{}, err
	}
	if b.Counts, err = s.Repo.ColumnCounts(ctx, projectID); err != nil {
		return Board{}, err
	}
	if b.Issues, err = s.Repo.Board(ctx, f); err != nil {
		return Board{}, err
	}
	if b.Labels, err = s.Repo.Labels(ctx, projectID); err != nil {
		return Board{}, err
	}
	shown := map[string]int{}
	ids := make([]string, len(b.Issues))
	users := []string{}
	for n, i := range b.Issues {
		ids[n] = i.ID
		shown[i.ColumnID]++
		if u := i.Assignee.UserID(); u != "" {
			users = append(users, u)
		}
	}
	for _, c := range b.Columns {
		if c.Category == domain.CategoryDone && shown[c.ID] >= DefaultDoneLimit && b.Counts[c.ID] > shown[c.ID] {
			b.DoneTruncated = true
		}
	}
	if b.BlockedBy, err = s.blockerKeys(ctx, p.settings.Key, ids); err != nil {
		return Board{}, err
	}
	if b.Blocks, err = s.blockedKeys(ctx, p.settings, b.Columns, b.Issues); err != nil {
		return Board{}, err
	}
	if b.Relations, err = s.CardRelations(ctx, ids); err != nil {
		return Board{}, err
	}
	if b.Tasks, err = s.tasks(ctx, ids); err != nil {
		return Board{}, err
	}
	if s.Blockers != nil {
		if b.Blockers, b.BlockersStamp, err = s.Blockers.onCards(ctx, projectID); err != nil {
			return Board{}, err
		}
	}
	if b.Linked, err = s.linkedProject(ctx, p); err != nil {
		return Board{}, err
	}
	b.BlockersStamp += linkStamp(b.Linked)
	b.Names, err = s.People.Names(ctx, uniq(users))
	return b, err
}

// CardRelations counts the links of the cards with the ids, in one query; a card with nothing to count has no entry.
// Trusted: the caller checked that its user sees the cards.
func (s *Service) CardRelations(ctx context.Context, ids []string) (map[string]domain.Relations, error) {
	ends, err := s.Repo.LinkEnds(ctx, ids)
	if err != nil {
		return nil, err
	}
	return domain.SummarizeLinks(ends), nil
}

// blockerKeys maps cards onto the keys of the open cards blocking them (one query for the blockers' numbers).
func (s *Service) blockerKeys(ctx context.Context, key domain.Key, ids []string) (map[string][]string, error) {
	open, err := s.Repo.OpenBlockers(ctx, ids)
	if err != nil || len(open) == 0 {
		return map[string][]string{}, err
	}
	var all []string
	for _, bs := range open {
		all = append(all, bs...)
	}
	blockers, err := s.Repo.IssuesByIDs(ctx, all)
	if err != nil {
		return nil, err
	}
	keys := make(map[string]string, len(blockers))
	for _, b := range blockers {
		keys[b.ID] = b.Key(key).String()
	}
	out := make(map[string][]string, len(open))
	for id, bs := range open {
		for _, b := range bs {
			out[id] = append(out[id], keys[b])
		}
	}
	return out, nil
}

// blockedKeys maps the open cards among issues onto the keys of the open cards they block, in number order. The other
// end may be a card the filter hides (two queries whatever the number of cards).
func (s *Service) blockedKeys(ctx context.Context, set domain.Settings, cols []domain.Column, issues []domain.Issue) (map[string][]string, error) {
	out := map[string][]string{}
	graph, err := s.Repo.BlocksGraph(ctx, set.ProjectID)
	if err != nil || len(graph) == 0 {
		return out, err
	}
	done := map[string]bool{}
	for _, c := range cols {
		done[c.ID] = c.Category == domain.CategoryDone
	}
	var ids []string
	for _, i := range issues {
		if !done[i.ColumnID] {
			ids = append(ids, graph[i.ID]...)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	ends, err := s.Repo.IssuesByIDs(ctx, uniq(ids))
	if err != nil {
		return nil, err
	}
	open := make(map[string]domain.Issue, len(ends))
	for _, e := range ends {
		if !done[e.ColumnID] {
			open[e.ID] = e
		}
	}
	for _, i := range issues {
		if done[i.ColumnID] {
			continue
		}
		var blocked []domain.Issue
		for _, id := range graph[i.ID] {
			if e, ok := open[id]; ok {
				blocked = append(blocked, e)
			}
		}
		slices.SortFunc(blocked, func(a, b domain.Issue) int { return a.Number - b.Number })
		for _, e := range blocked {
			out[i.ID] = append(out[i.ID], e.Key(set.Key).String())
		}
	}
	return out, nil
}
