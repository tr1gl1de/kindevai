package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Purging finished tasks' CLI sessions (KIN-239): a transcript on a runner may hold what the planner read from a chat
// attachment, so it follows the attachments' retention periods (KIN-229, KIN-256).

// SessionPurges is the storage of the session purge.
type SessionPurges interface {
	// FinishedTasksWithSessions returns at most limit tasks in one of states, unchanged since before, that ran on a
	// runner and whose sessions were not purged in their present version, oldest first.
	FinishedTasksWithSessions(ctx context.Context, states []domain.TaskState, before time.Time, limit int) ([]string, error)
	// ForgetSessions records the purge of t's present version, removes the native session ids of its planning runs (a
	// retry starts a new session instead of resuming one that is gone) and returns the runners its attempts ran on.
	ForgetSessions(ctx context.Context, t domain.Task, at time.Time) ([]string, error)
}

// RunnerSessions tells runners to remove a task's CLI sessions; it joins the caller's transaction. ranOn are the
// runners known to have worked on the task.
type RunnerSessions interface {
	PurgeSessions(ctx context.Context, t domain.Task, ranOn []string) error
}

// SweepSessions has the runners remove the CLI sessions of tasks that are COMPLETED or CANCELLED for the terminal
// grace, or FAILED for the failed grace (such a task may be retried: a retry within it keeps its session). It returns
// how many tasks it purged; one pass takes at most sweepBatch tasks of each kind, the next one goes on.
func (s *Service) SweepSessions(ctx context.Context) (int, error) {
	if s.SessionPurges == nil || s.RunnerSessions == nil {
		return 0, nil
	}
	now, lim := s.now(), s.attachmentLimits()
	purged := 0
	var failed []error
	for _, g := range lim.FinishedGraces() {
		before := now.Add(-g.Grace)
		ids, err := s.SessionPurges.FinishedTasksWithSessions(ctx, g.States, before, sweepBatch)
		if err != nil {
			return purged, errors.Join(append(failed, err)...)
		}
		for _, id := range ids {
			done := false
			err := s.Tx.InTx(ctx, func(ctx context.Context) error {
				done = false
				t, err := s.Repo.Task(ctx, id)
				if errors.Is(err, domain.ErrNotFound) {
					return nil // deleted with its project
				}
				if err != nil {
					return err
				}
				if !slices.Contains(g.States, t.State) || !t.UpdatedAt.Before(before) {
					return nil // retried meanwhile
				}
				ranOn, err := s.SessionPurges.ForgetSessions(ctx, t, now)
				if err != nil {
					return err
				}
				done = true
				return s.RunnerSessions.PurgeSessions(ctx, t, ranOn)
			})
			if err != nil {
				failed = append(failed, fmt.Errorf("purging the CLI sessions of task %s: %w", id, err))
				continue // it is tried again with the next sweep and holds up no other task
			}
			if done {
				purged++
			}
		}
	}
	return purged, errors.Join(failed...)
}
