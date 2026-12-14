package app

import (
	"context"
	"strings"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Comment pages (GET /api/issues/{key}/comments?limit=&offset=).
const (
	DefaultCommentLimit = 200
	MaxCommentLimit     = 500
)

// CommentList is a page of a card's comments with the authors' logins.
type CommentList struct {
	Comments []domain.Comment
	Names    map[string]string
}

// Comments lists a card's comments oldest first.
func (s *Service) Comments(ctx context.Context, a projects.Actor, key string, offset, limit int) (CommentList, error) {
	_, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return CommentList{}, err
	}
	if limit <= 0 || limit > MaxCommentLimit {
		limit = DefaultCommentLimit
	}
	cs, err := s.Repo.CommentsPage(ctx, i.ID, max(offset, 0), limit)
	if err != nil {
		return CommentList{}, err
	}
	var ids []string
	for _, c := range cs {
		if c.AuthorKind == domain.AuthorUser {
			ids = append(ids, c.AuthorID)
		}
	}
	names, err := s.People.Names(ctx, uniq(ids))
	return CommentList{Comments: cs, Names: names}, err
}

// AddComment is POST /api/issues/{key}/comments: any project member writes a user comment.
func (s *Service) AddComment(ctx context.Context, a projects.Actor, key, body string) (domain.Comment, error) {
	var c domain.Comment
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, i, err := s.issueByKey(ctx, a, key)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		c = domain.Comment{ID: s.NewID(), IssueID: i.ID, AuthorKind: domain.AuthorUser, AuthorID: a.UserID, Body: body,
			CreatedAt: s.Now()}
		if err := c.Validate(); err != nil {
			return err
		}
		if n, err := s.Repo.CountComments(ctx, i.ID); err != nil {
			return err
		} else if n >= domain.MaxCommentsPerIssue {
			return &domain.ValidationError{Field: "body", Code: "too_many_comments"}
		}
		if err := s.Repo.SaveComment(ctx, c); err != nil {
			return err
		}
		return s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: i.ID, At: c.CreatedAt, Actor: actorRef(a),
			Field: "comment", New: "added"}})
	})
	return c, err
}

// EditComment is PATCH /api/issues/{key}/comments/{id}: the author edits their own comment.
func (s *Service) EditComment(ctx context.Context, a projects.Actor, key, id, body string) (domain.Comment, error) {
	var c domain.Comment
	err := s.inTx(ctx, func(ctx context.Context) error {
		var err error
		c, err = s.ownComment(ctx, a, key, id, false)
		if err != nil {
			return err
		}
		now := s.Now()
		c.Body, c.EditedAt = body, &now
		if err := c.Validate(); err != nil {
			return err
		}
		if err := s.Repo.SaveComment(ctx, c); err != nil {
			return err
		}
		return s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: c.IssueID, At: now, Actor: actorRef(a),
			Field: "comment", New: "edited"}})
	})
	return c, err
}

// DeleteComment is DELETE /api/issues/{key}/comments/{id}: the author, the Owner or the project admin; the
// comment keeps its place without its body.
func (s *Service) DeleteComment(ctx context.Context, a projects.Actor, key, id string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.ownComment(ctx, a, key, id, true)
		if err != nil {
			return err
		}
		now := s.Now()
		c.DeletedAt = &now
		if err := s.Repo.SaveComment(ctx, c); err != nil {
			return err
		}
		if err := s.Repo.AppendEvents(ctx, []domain.IssueEvent{{IssueID: c.IssueID, At: now, Actor: actorRef(a),
			Field: "comment", New: "deleted"}}); err != nil {
			return err
		}
		k, _ := domain.ParseIssueKey(strings.ToUpper(key))
		st, err := s.Repo.SettingsByKey(ctx, k.Key)
		if err != nil {
			return err
		}
		return s.audit(ctx, a, KindCommentDeleted, st.ProjectID, "issue:"+k.String(),
			map[string]string{"comment": c.ID, "author": c.AuthorID})
	})
}

// ownComment loads a live comment of the card that the actor may change: their own (members), or any when
// managers may (delete).
func (s *Service) ownComment(ctx context.Context, a projects.Actor, key, id string, managersToo bool) (domain.Comment, error) {
	p, i, err := s.issueByKey(ctx, a, key)
	if err != nil {
		return domain.Comment{}, err
	}
	c, err := s.Repo.Comment(ctx, id)
	if err != nil {
		return domain.Comment{}, err
	}
	if c.IssueID != i.ID || c.DeletedAt != nil {
		return domain.Comment{}, domain.ErrNotFound
	}
	own := c.AuthorKind == domain.AuthorUser && c.AuthorID == a.UserID && p.access.CanEditIssues()
	return c, p.change(own || managersToo && p.access.CanManageTracker())
}
