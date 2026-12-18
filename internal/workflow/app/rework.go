package app

import (
	"context"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ReopenForRework is the Owner's rework of the task's pull request (KIN-516): the task waits VERIFYING on revision
// `revision`; every unmerged published step of its current run implements again on the runner that holds its branch,
// told the Owner's comment (untrusted data, fenced and cut by the domain), and the task returns to RUNNING. When a
// step has no rework round left, domain.ErrReworkBudgetExhausted comes back and nothing changes. It runs in the
// caller's transaction (the approvals use case closes the merge approval in the same one) and never calls out.
func (s *Service) ReopenForRework(ctx context.Context, taskID string, revision int, feedback string) (domain.Task, error) {
	return s.updateTask(ctx, taskID, func(ctx context.Context, t *domain.Task, now time.Time) error {
		if t.PlanRevision != revision {
			return domain.ErrStaleRevision
		}
		if t.State != domain.TaskVerifying || s.ChangeSets == nil {
			return fmt.Errorf("task %s is %s: rework: %w", t.ID, t.State, domain.ErrInvalidTransition)
		}
		e, err := s.Repo.LatestExecution(ctx, t.ID)
		if err != nil {
			return err
		}
		if !currentRun(e, *t) {
			return fmt.Errorf("task %s has no finished current run: rework: %w", t.ID, domain.ErrInvalidTransition)
		}
		all, err := s.ChangeSets.TaskArtifacts(ctx, t.ID)
		if err != nil {
			return err
		}
		var steps []string
		for _, a := range all {
			if a.ExecutionID == e.ID && a.Merge != domain.MergeMerged {
				steps = append(steps, a.StepID)
			}
		}
		if len(steps) == 0 {
			return fmt.Errorf("task %s has no unmerged pull request: rework: %w", t.ID, domain.ErrInvalidTransition)
		}
		if err := s.applyExecution(ctx, e, func(_ context.Context, e *domain.Execution, now time.Time) error {
			return e.ReopenStepsForRework(steps, feedback, now)
		}); err != nil {
			return err
		}
		return t.Transition(domain.TaskRunning, domain.Reason{}, now)
	})
}
