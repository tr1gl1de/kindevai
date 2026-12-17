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

// claimOutcomes reads the task's tracker outcomes for an attempt whose prompt carries them: an implementation or a step
// outside the review loop (a reviewer or publisher claim reads nothing, which keeps the scheduler's transaction short).
// A failed read is logged, with the task id and the error but no agent text, and the prompt goes out without the block:
// it only helps the agent.
func (s *Service) claimOutcomes(ctx context.Context, taskID string, st *domain.Step) []domain.TrackerOutcome {
	if st.Review && st.Phase != domain.PhaseImplement {
		return nil
	}
	out, err := s.trackerOutcomes(ctx, taskID)
	if err != nil && s.Logger != nil {
		s.Logger.Warn("tracker outcomes unreadable; the prompt goes out without them", "task", taskID, "error", err)
	}
	return out
}
