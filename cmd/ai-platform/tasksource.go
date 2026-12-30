package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// newTaskReads is what agents read the projects' trackers with (KIN-647), and registers the reader of an article. Call
// it before msg.start. The tools themselves are registered by whoever offers them: TaskReads.Operations.
func newTaskReads(msg *messagingModule, integ *integrationsModule, trk *trackerModule, boards *integrationsapp.Boards) *integrationsapp.TaskReads {
	articles := &integrationsapp.ArticleReads{Integrations: integ.Service, Source: &youtrack.Client{}}
	msg.Outbox.Handle(integrationsapp.TopicYouTrackArticle, articles.HandleArticle)
	reads := ratelimit.New(ratelimit.Config{Burst: 30, Every: 2 * time.Second, MaxKeys: 10_000}, time.Now)
	return &integrationsapp.TaskReads{Integrations: integ.Service, Viewers: boards.Viewers, Allow: reads.Allow,
		YouTrack: &integrationsapp.YouTrackTasks{Boards: boards, Articles: articles}, Local: builtInTasks{trk.Service}}
}

// builtInTasks is the built-in board as a TaskSource: the tracker's own use cases, so its access checks apply.
type builtInTasks struct{ svc *trackerapp.Service }

var _ integrationsapp.TaskSource = builtInTasks{}

func trackerActor(p auth.Principal) projects.Actor {
	return projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}
}

// sourceError words the tracker's refusals as the port does.
func sourceError(err error) error {
	if errors.Is(err, tracker.ErrNotFound) {
		return integrations.ErrIssueNotFound
	}
	return err
}

func stageName(cols []tracker.Column, id string) (name string, done bool) {
	for _, c := range cols {
		if c.ID == id {
			return c.Name, c.Category == tracker.CategoryDone
		}
	}
	return "", false
}

func agentWork(t *trackerapp.TaskSummary) *integrationsapp.TaskAgentWork {
	if t == nil {
		return nil
	}
	return &integrationsapp.TaskAgentWork{TaskID: t.TaskID, State: t.State, BlockReason: t.BlockReason}
}

// linkRelation words a card's link for an agent: a bare "parent" would read as "the other card is the parent".
func linkRelation(kind string) string {
	switch kind {
	case "parent":
		return "parent_of"
	case "subtask":
		return "subtask_of"
	}
	return kind
}

func labelNames(labels []tracker.Label, ids []string) []string {
	var out []string
	for _, l := range labels {
		if slices.Contains(ids, l.ID) {
			out = append(out, l.Name)
		}
	}
	return out
}

func (b builtInTasks) Task(ctx context.Context, p auth.Principal, projectID, key string) (integrationsapp.TaskView, error) {
	a := trackerActor(p)
	var none integrationsapp.TaskView
	st, err := b.svc.Settings(ctx, a, projectID)
	if errors.Is(err, tracker.ErrNotFound) {
		return none, integrations.ErrNotFound
	}
	if err != nil {
		return none, err
	}
	// Refused before the lookup: a key of another project the person sees would be found.
	k, err := tracker.ParseIssueKey(strings.ToUpper(strings.TrimSpace(key)))
	if err != nil {
		return none, integrations.ErrIssueNotFound
	}
	if k.Key != st.Settings.Key {
		return none, integrations.ErrOtherProject
	}
	d, err := b.svc.Issue(ctx, a, k.String())
	if err != nil {
		return none, sourceError(err)
	}
	if d.Issue.ProjectID != projectID {
		return none, integrations.ErrOtherProject
	}
	labels, err := b.svc.Labels(ctx, a, projectID)
	if err != nil {
		return none, err
	}
	stage, done := stageName(st.Columns, d.Issue.ColumnID)
	out := integrationsapp.TaskView{TaskBrief: integrationsapp.TaskBrief{Key: d.Key, Title: d.Issue.Title, Stage: stage, Resolved: done,
		Priority: string(d.Issue.Priority), Assignee: d.Names[d.Issue.Assignee.UserID()], Tags: labelNames(labels, d.Issue.Labels),
		Agent: agentWork(d.Task)}, Description: d.Issue.Description, Reporter: d.Names[d.Issue.CreatedBy]}
	if d.Issue.Assignee != "" && out.Assignee == "" {
		out.Assignee = string(d.Issue.Assignee)
	}
	for _, l := range d.Links {
		link := integrationsapp.TaskLink{Relation: linkRelation(l.Kind), Key: l.Key, Title: l.Issue.Title, Resolved: l.Done}
		if l.Issue.ProjectID != projectID {
			link.Title = ""
		}
		out.Links = append(out.Links, link)
	}
	total, err := b.svc.Repo.CountComments(ctx, d.Issue.ID)
	if err != nil {
		return none, err
	}
	skip := max(total-integrationsapp.MaxAgentComments, 0)
	list, err := b.svc.Comments(ctx, a, d.Key, skip, integrationsapp.MaxAgentComments)
	if err != nil {
		return none, sourceError(err)
	}
	out.CommentsOmitted = skip
	for _, c := range list.Comments {
		if c.DeletedAt != nil {
			continue
		}
		author := list.Names[c.AuthorID]
		if c.AuthorKind != tracker.AuthorUser {
			author = string(c.AuthorKind)
		}
		out.Comments = append(out.Comments, integrationsapp.TaskComment{Author: author, At: c.CreatedAt, Text: c.Body})
	}
	files, err := b.svc.LiveFiles(ctx, d.Issue.ID)
	if err != nil {
		return none, err
	}
	for _, f := range files {
		out.Files = append(out.Files, f.Name)
	}
	return out, nil
}

// List reads the board: it holds every open card and the newest done ones.
func (b builtInTasks) List(ctx context.Context, p auth.Principal, projectID string, q integrationsapp.TaskQuery) (integrationsapp.TaskList, error) {
	board, err := b.svc.Board(ctx, trackerActor(p), projectID, trackerapp.BoardQuery{Query: q.Query})
	var invalid *tracker.ValidationError
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		return integrationsapp.TaskList{}, integrations.ErrNotFound
	case errors.As(err, &invalid):
		return integrationsapp.TaskList{}, &integrations.ValidationError{Field: invalid.Field, Code: invalid.Code}
	case err != nil:
		return integrationsapp.TaskList{}, err
	}
	out := integrationsapp.TaskList{Offset: q.Offset, Truncated: board.DoneTruncated}
	for _, c := range board.Columns {
		out.Stages = append(out.Stages, c.Name)
		if c.Category == tracker.CategoryDone {
			out.Closing = append(out.Closing, c.Name)
		}
	}
	cards := slices.DeleteFunc(board.Issues, func(i tracker.Issue) bool {
		stage, _ := stageName(board.Columns, i.ColumnID)
		return q.Stage != "" && !strings.EqualFold(stage, q.Stage)
	})
	slices.SortStableFunc(cards, func(x, y tracker.Issue) int { return y.UpdatedAt.Compare(x.UpdatedAt) })
	out.Total = len(cards)
	cards = cards[min(q.Offset, len(cards)):]
	for _, i := range cards[:min(len(cards), integrationsapp.BoardListPage)] {
		stage, done := stageName(board.Columns, i.ColumnID)
		t := integrationsapp.TaskBrief{Key: i.Key(board.Settings.Key).String(), Title: i.Title, Stage: stage, Resolved: done,
			Priority: string(i.Priority), Assignee: board.Names[i.Assignee.UserID()], Tags: labelNames(board.Labels, i.Labels)}
		if task, ok := board.Tasks[i.ID]; ok {
			t.Agent = agentWork(&task)
		}
		if t.Agent != nil {
			for _, x := range board.Blockers[i.ID] {
				t.Agent.WaitsFor = append(t.Agent.WaitsFor, strings.TrimSpace(string(x.Action)+" "+x.Who.Label))
			}
		}
		out.Tasks = append(out.Tasks, t)
	}
	return out, nil
}

// Article: the built-in board has no Knowledge Base.
func (builtInTasks) Article(context.Context, auth.Principal, string, string) (integrationsapp.ArticleView, error) {
	return integrationsapp.ArticleView{}, integrations.ErrLocalTracker
}
