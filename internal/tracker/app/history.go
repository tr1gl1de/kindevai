package app

import (
	"context"
	"slices"
	"strings"
	"time"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// HistoryEntry is a history event with the names behind its ids (KIN-246): the actor's login and, for assignee,
// labels and column events, the old and new values as people know them. A deleted label or person has no name.
type HistoryEntry struct {
	domain.IssueEvent
	ActorName string
	OldText   string
	NewText   string
}

// History is GET /api/issues/{key}/history: the newest limit events, oldest first.
func (s *Service) History(ctx context.Context, a projects.Actor, key string, limit int) ([]HistoryEntry, error) {
	_, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return nil, err
	}
	evs, err := s.Repo.Events(ctx, i.ID, limit)
	if err != nil {
		return nil, err
	}
	var users []string
	for _, e := range evs {
		users = append(users, domain.Assignee(e.Actor).UserID())
		if e.Field == "assignee" {
			users = append(users, domain.Assignee(e.Old).UserID(), domain.Assignee(e.New).UserID())
		}
	}
	names, err := s.People.Names(ctx, uniq(users))
	if err != nil {
		return nil, err
	}
	_, cols, err := s.columnsByID(ctx, i.ProjectID)
	if err != nil {
		return nil, err
	}
	ls, err := s.Repo.Labels(ctx, i.ProjectID)
	if err != nil {
		return nil, err
	}
	labels := make(map[string]string, len(ls))
	for _, l := range ls {
		labels[l.ID] = l.Name
	}
	text := func(actor, field, v string) string {
		switch field {
		case "assignee":
			return names[domain.Assignee(v).UserID()]
		case "column": // the agent's moves name column ids, people's moves their names
			if c, ok := cols[v]; ok {
				return c.Name
			}
			if actor == ActorAgent {
				return "" // the id of a column deleted since
			}
			return v
		case "labels":
			var out []string
			for id := range strings.SplitSeq(v, ",") {
				if n := labels[id]; n != "" {
					out = append(out, n)
				}
			}
			slices.Sort(out)
			return strings.Join(out, ", ")
		}
		return ""
	}
	out := make([]HistoryEntry, len(evs))
	for n, e := range evs {
		out[n] = HistoryEntry{IssueEvent: e, ActorName: names[domain.Assignee(e.Actor).UserID()],
			OldText: text(e.Actor, e.Field, e.Old), NewText: text(e.Actor, e.Field, e.New)}
	}
	return out, nil
}

// maxIssueRuns bounds a card's list of runs (the newest ones).
const maxIssueRuns = 50

// RunDetails is one task the agent ran for a card, with its state now.
type RunDetails struct {
	Task          TaskSummary
	Current       bool // the card's own task; the others let go of the card when it ran again
	StartedAt     time.Time
	StartedBy     string // user id; "" when the start was not recorded
	StartedByName string
}

// IssueRuns is GET /api/issues/{key}/runs (KIN-246): the workflow tasks of the card, newest first. A new run of a
// finished card takes the card from its old task (KIN-242); this keeps the old one reachable.
func (s *Service) IssueRuns(ctx context.Context, a projects.Actor, key string) ([]RunDetails, error) {
	_, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return nil, err
	}
	runs, err := s.Repo.IssueRuns(ctx, i.ID, maxIssueRuns)
	if err != nil {
		return nil, err
	}
	cur, err := s.tasks(ctx, []string{i.ID})
	if err != nil {
		return nil, err
	}
	current, has := cur[i.ID]
	if has && !slices.ContainsFunc(runs, func(r domain.IssueRun) bool { return r.TaskID == current.TaskID }) {
		runs = append([]domain.IssueRun{{TaskID: current.TaskID}}, runs...)
	}
	ids, users := make([]string, len(runs)), make([]string, len(runs))
	for n, r := range runs {
		ids[n], users[n] = r.TaskID, domain.Assignee(r.Actor).UserID()
	}
	tasks := map[string]TaskSummary{}
	if l, ok := s.Workflow.(TaskLookup); ok && len(ids) > 0 {
		if tasks, err = l.TasksByID(ctx, ids); err != nil {
			return nil, err
		}
	}
	if has {
		tasks[current.TaskID] = current
	}
	names, err := s.People.Names(ctx, uniq(users))
	if err != nil {
		return nil, err
	}
	out := make([]RunDetails, 0, len(runs))
	for n, r := range runs {
		t, ok := tasks[r.TaskID]
		if !ok {
			continue // the task is gone
		}
		out = append(out, RunDetails{Task: t, Current: has && r.TaskID == current.TaskID, StartedAt: r.At,
			StartedBy: users[n], StartedByName: names[users[n]]})
	}
	return out, nil
}
