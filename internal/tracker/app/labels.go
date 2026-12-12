package app

import (
	"context"
	"strconv"
	"strings"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// MaxLabelsPerProject bounds a project's labels.
const MaxLabelsPerProject = 200

// Labels is GET /api/projects/{id}/labels.
func (s *Service) Labels(ctx context.Context, a projects.Actor, projectID string) ([]domain.Label, error) {
	if _, err := s.open(ctx, a, projectID); err != nil {
		return nil, err
	}
	return s.Repo.Labels(ctx, projectID)
}

// SaveLabel is POST /api/projects/{id}/labels (id "") and PATCH …/labels/{id}: any project member; a name taken in
// the project (case-insensitive) is domain.ErrConflict.
func (s *Service) SaveLabel(ctx context.Context, a projects.Actor, projectID, id, name, color string) (domain.Label, error) {
	var l domain.Label
	err := s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanEditIssues()); err != nil {
			return err
		}
		ls, err := s.Repo.Labels(ctx, projectID)
		if err != nil {
			return err
		}
		l = domain.Label{ID: id, ProjectID: projectID, Name: strings.TrimSpace(name), Color: strings.ToLower(color)}
		if id == "" {
			if len(ls) >= MaxLabelsPerProject {
				return &domain.ValidationError{Field: "name", Code: "too_many_labels"}
			}
			l.ID = s.NewID()
		} else if !hasLabel(ls, id) {
			return domain.ErrNotFound
		}
		if err := l.Validate(); err != nil {
			return err
		}
		if err := s.Repo.SaveLabel(ctx, l); err != nil {
			return err
		}
		return s.Repo.BumpBoard(ctx, projectID)
	})
	return l, err
}

func hasLabel(ls []domain.Label, id string) bool {
	for _, l := range ls {
		if l.ID == id {
			return true
		}
	}
	return false
}

// DeleteLabel is DELETE /api/projects/{id}/labels/{labelId}: the Owner and the project admin; the label leaves
// every card.
func (s *Service) DeleteLabel(ctx context.Context, a projects.Actor, projectID, id string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		p, err := s.open(ctx, a, projectID)
		if err != nil {
			return err
		}
		if err := p.change(p.access.CanManageTracker()); err != nil {
			return err
		}
		ls, err := s.Repo.Labels(ctx, projectID)
		if err != nil {
			return err
		}
		var name string
		for _, l := range ls {
			if l.ID == id {
				name = l.Name
			}
		}
		if name == "" {
			return domain.ErrNotFound
		}
		cards, err := s.Repo.LabelIssues(ctx, id)
		if err != nil {
			return err
		}
		if err := s.Repo.DeleteLabel(ctx, projectID, id); err != nil {
			return err
		}
		now := s.Now()
		events := make([]domain.IssueEvent, 0, len(cards))
		for _, c := range cards { // the cards lose the label: their history says so
			events = append(events, domain.IssueEvent{IssueID: c, At: now, Actor: actorRef(a), Field: "labels", Old: name})
		}
		if err := s.Repo.AppendEvents(ctx, events); err != nil {
			return err
		}
		if err := s.Repo.BumpBoard(ctx, projectID); err != nil {
			return err
		}
		return s.audit(ctx, a, KindLabelDeleted, projectID, "label:"+id,
			map[string]string{"name": name, "cards": strconv.Itoa(len(cards))})
	})
}
