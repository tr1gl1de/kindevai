package app

import (
	"context"
	"errors"
	"slices"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// linkBetween resolves a link request seen from the card key: kind blocks, blocked_by, parent, subtask or relates, the
// other card by its key in the same project.
func (s *Service) linkBetween(ctx context.Context, a projects.Actor, key, kind, otherKey string) (project, domain.Issue,
	domain.Issue, domain.Link, error) {
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return project{}, domain.Issue{}, domain.Issue{}, domain.Link{}, err
	}
	if err := p.change(p.access.CanEditIssues()); err != nil {
		return project{}, domain.Issue{}, domain.Issue{}, domain.Link{}, err
	}
	ok, err := domain.ParseIssueKey(otherKey)
	if err != nil || ok.Key != p.settings.Key {
		return project{}, domain.Issue{}, domain.Issue{}, domain.Link{},
			&domain.ValidationError{Field: "issueKey", Code: "link_issue_unknown"}
	}
	o, err := s.Repo.IssueByNumber(ctx, i.ProjectID, ok.Number)
	if errors.Is(err, domain.ErrNotFound) {
		return project{}, domain.Issue{}, domain.Issue{}, domain.Link{},
			&domain.ValidationError{Field: "issueKey", Code: "link_issue_unknown"}
	}
	if err != nil {
		return project{}, domain.Issue{}, domain.Issue{}, domain.Link{}, err
	}
	l, err := domain.NewLinkFrom(i.ID, o.ID, kind)
	return p, i, o, l, err
}

// AddLink is POST /api/issues/{key}/links: any project member; a blocks link that closes a cycle is refused
// (domain.ErrLinkCycle, a validation error of field "to"), and so is a parent link that gives a card a second parent or puts
// it above itself.
func (s *Service) AddLink(ctx context.Context, a projects.Actor, key, kind, otherKey string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, i, o, l, err := s.linkBetween(ctx, a, key, kind, otherKey)
		if err != nil {
			return err
		}
		if l.Kind == domain.LinkBlocks {
			g, err := s.Repo.BlocksGraph(ctx, i.ProjectID)
			if err != nil {
				return err
			}
			if err := domain.CheckBlocksCycle(l.From, l.To, func(id string) []string { return g[id] }); err != nil {
				return &domain.ValidationError{Field: "to", Code: "link_cycle"}
			}
		}
		if l.Kind == domain.LinkParent {
			parents, err := s.Repo.Parents(ctx, i.ProjectID)
			if err != nil {
				return err
			}
			switch err := domain.CheckParent(l.From, l.To, parents); {
			case errors.Is(err, domain.ErrParentCycle):
				return &domain.ValidationError{Field: "to", Code: "parent_cycle"}
			case err != nil:
				return &domain.ValidationError{Field: "issueKey", Code: "has_parent"}
			}
		}
		for _, end := range []string{i.ID, o.ID} {
			links, err := s.Repo.Links(ctx, end)
			if err != nil {
				return err
			}
			if len(links) >= domain.MaxLinksPerIssue && !slices.ContainsFunc(links, func(k domain.Link) bool {
				return k.From == l.From && k.To == l.To && k.Kind == l.Kind // an existing link is domain.ErrLinkExists
			}) {
				return &domain.ValidationError{Field: "issueKey", Code: "too_many_links"}
			}
		}
		l.CreatedBy, l.CreatedAt = actorRef(a), s.Now()
		if err := s.Repo.AddLink(ctx, l); err != nil {
			return err
		}
		if err := s.linkChanged(ctx, a, p, i, o, l, true); err != nil {
			return err
		}
		if l.Kind != domain.LinkBlocks {
			return nil
		}
		if l.From == i.ID {
			return s.notifyDependency(ctx, a, p.settings, o, i)
		}
		return s.notifyDependency(ctx, a, p.settings, i, o)
	})
}

// RemoveLink is DELETE /api/issues/{key}/links: any project member; a missing link is domain.ErrNotFound. Taking away
// what blocks a card opens the way for the agent (§12-5), so it is audited on the blocked card.
func (s *Service) RemoveLink(ctx context.Context, a projects.Actor, key, kind, otherKey string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, i, o, l, err := s.linkBetween(ctx, a, key, kind, otherKey)
		if err != nil {
			return err
		}
		if err := s.Repo.RemoveLink(ctx, l); err != nil {
			return err
		}
		if l.Kind == domain.LinkBlocks {
			blocked, by := o, i
			if l.To == i.ID {
				blocked, by = i, o
			}
			if err := s.audit(ctx, a, KindBlockerRemoved, i.ProjectID, "issue:"+blocked.Key(p.settings.Key).String(),
				map[string]string{"blockedBy": by.Key(p.settings.Key).String()}); err != nil {
				return err
			}
		}
		return s.linkChanged(ctx, a, p, i, o, l, false)
	})
}

// linkChanged records the link on both cards' history and bumps the board (blockedBy changes).
func (s *Service) linkChanged(ctx context.Context, a projects.Actor, p project, i, o domain.Issue, l domain.Link,
	added bool) error {
	now := s.Now()
	ev := func(issue, other domain.Issue) domain.IssueEvent {
		val := l.KindFrom(issue.ID) + " " + other.Key(p.settings.Key).String()
		e := domain.IssueEvent{IssueID: issue.ID, At: now, Actor: actorRef(a), Field: "link"}
		if added {
			e.New = val
		} else {
			e.Old = val
		}
		return e
	}
	if err := s.Repo.AppendEvents(ctx, []domain.IssueEvent{ev(i, o), ev(o, i)}); err != nil {
		return err
	}
	return s.Repo.BumpBoard(ctx, i.ProjectID)
}
