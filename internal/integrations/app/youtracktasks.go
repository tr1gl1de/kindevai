package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// The linked YouTrack project as a TaskSource. Lists come from the panel's copy, a task's texts and articles are read by
// outbox deliveries: no call here reaches YouTrack. Who may see what is what Boards decides for the screens.

const taskPollEvery = 100 * time.Millisecond

// YouTrackTasks is the TaskSource of the projects linked to YouTrack.
type YouTrackTasks struct {
	Boards   *Boards
	Articles *ArticleReads
	// Pause waits between two looks at a reading under way; nil: a short sleep.
	Pause func(ctx context.Context) error
}

var _ TaskSource = (*YouTrackTasks)(nil)

// until repeats look while it reports a reading under way and the call's time is not up.
func (y *YouTrackTasks) until(ctx context.Context, look func(ctx context.Context) (bool, error)) error {
	pause := y.Pause
	if pause == nil {
		pause = func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(taskPollEvery):
				return nil
			}
		}
	}
	for ctx.Err() == nil {
		if err := pause(ctx); err != nil {
			break
		}
		loading, err := look(ctx)
		if err != nil || !loading {
			return err
		}
	}
	return nil
}

// ownKey normalizes a task key and refuses one of another YouTrack project.
func ownKey(shortName, key string) (string, error) {
	id, err := domain.NewIssueID(key)
	if err != nil {
		return "", domain.ErrIssueNotFound
	}
	if prefix, _, _ := strings.Cut(id, "-"); !strings.EqualFold(prefix, shortName) {
		return "", domain.ErrOtherProject
	}
	return id, nil
}

// Task implements TaskSource.
func (y *YouTrackTasks) Task(ctx context.Context, actor auth.Principal, projectID, key string) (TaskView, error) {
	o, err := y.Boards.open(ctx, actor, projectID)
	if err != nil {
		return TaskView{}, err
	}
	id, err := ownKey(o.status.ShortName, key)
	if err != nil {
		return TaskView{}, err
	}
	v, err := y.Boards.Issue(ctx, actor, projectID, id, false)
	if errors.Is(err, domain.ErrIssueNotFound) {
		// Not in the copy: maybe created a moment ago, so have the project read again.
		if err := y.Boards.Store.HurryBoard(ctx, projectID); err != nil {
			return TaskView{}, err
		}
		if o.status.Reading {
			return TaskView{TaskBrief: TaskBrief{Key: id}, Reading: true, Problem: o.status.Problem}, nil
		}
	}
	if err != nil {
		return TaskView{}, err
	}
	if v.Loading {
		var moved bool
		// The wait ends with ctx, the answer is put together without its deadline.
		if err := y.until(ctx, func(ctx context.Context) (bool, error) {
			r, err := y.Boards.Details.Get(ctx, actor.UserID, projectID, id, false)
			moved = r.Moved
			return r.Loading, err
		}); err != nil && ctx.Err() == nil {
			return TaskView{}, err
		}
		if moved {
			return TaskView{}, domain.ErrOtherProject
		}
		// Asked again: access may have been closed, or the issue gone, while it was read.
		if v, err = y.Boards.Issue(context.WithoutCancel(ctx), actor, projectID, id, false); err != nil {
			return TaskView{}, err
		}
	}
	out := TaskView{TaskBrief: briefOf(v.Card), Reading: v.Loading, Problem: v.Problem, ReadAt: v.ReadAt}
	if d := v.Detail; d != nil {
		out.Description, out.DescriptionCut, out.Reporter, out.CommentsOmitted = d.Description, d.DescriptionCut, d.Reporter, d.CommentsOmitted
		for _, c := range d.Comments {
			out.Comments = append(out.Comments, TaskComment{Author: c.Author, At: c.At, Text: c.Text, Cut: c.Cut, Restricted: c.Restricted})
		}
		for _, a := range d.Attachments {
			out.Files = append(out.Files, a.Name)
		}
		for _, l := range d.Links {
			link := TaskLink{Relation: l.Relation, Key: l.IssueID, Title: l.Summary, Resolved: l.Resolved}
			if _, err := ownKey(o.status.ShortName, l.IssueID); err != nil {
				link.Title = "" // also for the Owner: the agent reads the linked project alone
			}
			out.Links = append(out.Links, link)
		}
	}
	return out, nil
}

func briefOf(c BoardCard) TaskBrief {
	b := TaskBrief{Key: c.ID, Title: c.Summary, Stage: c.State, Priority: c.Priority, Assignee: c.AssigneeName,
		Tags: slices.Clone(c.Tags), Resolved: c.Resolved, Restricted: c.Restricted}
	if b.Assignee == "" {
		b.Assignee = c.AssigneeLogin
	}
	if w := c.Work; w != nil {
		b.Agent = &TaskAgentWork{TaskID: w.Task.ID, State: w.Task.State, BlockReason: w.Task.BlockReason}
		for _, x := range w.Blockers {
			b.Agent.WaitsFor = append(b.Agent.WaitsFor, strings.TrimSpace(x.Action+" "+x.WhoLabel))
		}
	}
	return b
}

// List implements TaskSource.
func (y *YouTrackTasks) List(ctx context.Context, actor auth.Principal, projectID string, q TaskQuery) (TaskList, error) {
	f := BoardFilter{Query: q.Query, State: q.Stage}
	l, err := y.Boards.List(ctx, actor, projectID, f, q.Offset)
	if err != nil {
		return TaskList{}, err
	}
	// The copy compares states exactly.
	if i := slices.IndexFunc(l.Facets.States, func(s string) bool { return strings.EqualFold(s, q.Stage) }); l.Total == 0 && i >= 0 && l.Facets.States[i] != q.Stage {
		f.State = l.Facets.States[i]
		if l, err = y.Boards.List(ctx, actor, projectID, f, q.Offset); err != nil {
			return TaskList{}, err
		}
	}
	out := TaskList{Total: l.Total, Offset: q.Offset, Stages: l.Facets.States, Closing: l.Facets.Closing, Reading: l.Status.Reading, Problem: l.Status.Problem,
		SyncedAt: l.Status.SyncedAt, Truncated: l.Status.Truncated}
	for _, c := range l.Issues {
		out.Tasks = append(out.Tasks, briefOf(c))
	}
	return out, nil
}

// Article implements TaskSource: an article of the linked project alone. One that only some people see is the Owner's.
func (y *YouTrackTasks) Article(ctx context.Context, actor auth.Principal, projectID, articleID string) (ArticleView, error) {
	o, err := y.Boards.open(ctx, actor, projectID)
	if err != nil {
		return ArticleView{}, err
	}
	id := strings.ToUpper(strings.TrimSpace(articleID))
	if ids := domain.ArticleIDs(id, 1); len(ids) != 1 || ids[0] != id {
		return ArticleView{}, domain.ErrIssueNotFound
	}
	if !domain.ArticleOfProject(id, o.status.ShortName) {
		return ArticleView{}, domain.ErrOtherProject
	}
	var r ArticleReading
	look := func(ctx context.Context) (bool, error) {
		var err error
		r, err = y.Articles.Get(ctx, projectID, id)
		return r.Loading, err
	}
	loading, err := look(ctx)
	if err == nil && loading {
		err = y.until(ctx, look)
	}
	if err != nil && ctx.Err() == nil {
		return ArticleView{}, err
	}
	// Asked again: access may have been closed, or the project linked elsewhere, while it was read.
	after, err := y.Boards.open(context.WithoutCancel(ctx), actor, projectID)
	if err != nil {
		return ArticleView{}, err
	}
	if after.status.ShortName != o.status.ShortName {
		return ArticleView{}, domain.ErrOtherProject
	}
	out := ArticleView{ID: id, Reading: r.Loading, Problem: r.Problem}
	if a := r.Article; a != nil {
		switch {
		case a.Moved:
			return ArticleView{}, domain.ErrOtherProject
		case a.Restricted && !actor.Owner:
			return ArticleView{}, domain.ErrIssueNotFound
		}
		out.Title, out.Content, out.Restricted = a.Title, a.Content, a.Restricted
	} else if r.Problem == domain.ProblemIssueMissing {
		return ArticleView{}, domain.ErrIssueNotFound
	}
	return out, nil
}
