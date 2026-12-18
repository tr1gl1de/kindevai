package app

import (
	"context"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Per-task pause and resume (KIN-533, KB KIN-A-14). A pause is a flag beside the task's state: the task keeps its state,
// its worktree and its place in the queue, and the scheduler hands it nothing - a queued (READY) task does not start,
// a running one gets no new step claim. The safe point is the end of the attempt that already runs: it finishes and
// reports as usual, and the step after it waits. Resume clears the flag; the task takes a free slot in the normal start
// order, and an attempt a runner held (decision, CLI limit) continues its CLI session as it does without a pause.
const (
	KindTaskPaused  = "task.paused"  // a person paused a task
	KindTaskResumed = "task.resumed" // a person resumed a paused task
)

// PauseTaskAs pauses a queued or running task (domain.Task.CanPause) (the managers, or the member who created it). Pausing a paused task
// changes nothing and is not audited again.
func (s *Service) PauseTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayStop(ctx, p, t); err != nil {
		return domain.Task{}, err
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if t, err = s.Repo.Task(ctx, taskID); err != nil {
			return err
		}
		if paused, err := s.Repo.TaskPaused(ctx, t.ID); err != nil || paused {
			t.Paused = paused
			return err
		}
		if !t.CanPause() {
			return fmt.Errorf("task %s is %s: pause: %w", t.ID, t.State, domain.ErrInvalidTransition)
		}
		changed, err := s.Repo.SetTaskPaused(ctx, t.ID, true, p.UserID, s.now())
		if err != nil {
			return err
		}
		t.Paused = true
		if !changed {
			return nil
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskPaused, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID})
	})
	return t, err
}

// ResumeTaskAs is POST /api/tasks/{id}/resume: it lifts a task's pause; a task that is not paused is resumed as one
// BLOCKED on CI (KIN-105), as before. Resuming a task that is neither is domain.ErrInvalidTransition.
func (s *Service) ResumeTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayWork(ctx, p, t); err != nil {
		return domain.Task{}, err
	}
	paused, err := s.Repo.TaskPaused(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if !paused {
		return s.ResumeCIAs(ctx, p, taskID)
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if t, err = s.Repo.Task(ctx, taskID); err != nil {
			return err
		}
		changed, err := s.Repo.SetTaskPaused(ctx, t.ID, false, p.UserID, s.now())
		t.Paused = false
		if err != nil || !changed {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskResumed, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID})
	})
	return t, err
}
