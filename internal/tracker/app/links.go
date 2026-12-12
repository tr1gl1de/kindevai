package app

import (
	"context"
	"errors"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// linkBetween resolves a link request seen from the card key: kind blocks, blocked_by or relates, the other card
// by its key in the same project.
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
	var l domain.Link
	switch kind {
	case "blocked_by":
		l, err = domain.NewLink(o.ID, i.ID, domain.LinkBlocks)
	default:
		l, err = domain.NewLink(i.ID, o.ID, domain.LinkKind(kind))
	}
	return p, i, o, l, err
}

// AddLink is POST /api/issues/{key}/links: any project member; a blocks link that closes a cycle is refused
// (domain.ErrLinkCycle, a validation error of field "to").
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
		l.CreatedBy, l.CreatedAt = actorRef(a), s.Now()
		if err := s.Repo.AddLink(ctx, l); err != nil {
			return err
		}
		if err := s.linkChanged(ctx, a, p, i, o, kind, true); err != nil {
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

// RemoveLink is DELETE /api/issues/{key}/links: any project member; a missing link is domain.ErrNotFound.
func (s *Service) RemoveLink(ctx context.Context, a projects.Actor, key, kind, otherKey string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, i, o, l, err := s.linkBetween(ctx, a, key, kind, otherKey)
		if err != nil {
			return err
		}
		if err := s.Repo.RemoveLink(ctx, l); err != nil {
			return err
		}
		return s.linkChanged(ctx, a, p, i, o, kind, false)
	})
}

// linkChanged records the link on both cards' history and bumps the board (blockedBy changes).
func (s *Service) linkChanged(ctx context.Context, a projects.Actor, p project, i, o domain.Issue, kind string,
	added bool) error {
	now := s.Now()
	mirror := map[string]string{"blocks": "blocked_by", "blocked_by": "blocks", "relates": "relates"}[kind]
	ev := func(issue domain.Issue, k string, other domain.Issue) domain.IssueEvent {
		val := k + " " + other.Key(p.settings.Key).String()
		e := domain.IssueEvent{IssueID: issue.ID, At: now, Actor: actorRef(a), Field: "link"}
		if added {
			e.New = val
		} else {
			e.Old = val
		}
		return e
	}
	if err := s.Repo.AppendEvents(ctx, []domain.IssueEvent{ev(i, kind, o), ev(o, mirror, i)}); err != nil {
		return err
	}
	return s.Repo.BumpBoard(ctx, i.ProjectID)
}
