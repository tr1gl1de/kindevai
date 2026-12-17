package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TaskTrackerActions lists what became of the task's tracker actions (KIN-487) to anyone who sees the task
// (domain.ErrNotFound otherwise). Without the integrations context it is an empty list.
func (s *Service) TaskTrackerActions(ctx context.Context, p auth.Principal, taskID string) ([]domain.TrackerOutcome, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return nil, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return nil, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return nil, domain.ErrNotFound
	}
	return s.trackerOutcomes(ctx, t.ID)
}

func (s *Service) trackerOutcomes(ctx context.Context, taskID string) ([]domain.TrackerOutcome, error) {
	if s.TrackerOutcomes == nil {
		return nil, nil
	}
	return s.TrackerOutcomes(ctx, taskID)
}
