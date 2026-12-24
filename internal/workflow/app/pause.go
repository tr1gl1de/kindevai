package app

import (
	"context"
	"errors"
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

// TaskWithPause reads a task with its pause flag (KIN-582), for a caller that has already checked the rights.
func (s *Service) TaskWithPause(ctx context.Context, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	t.Paused, err = s.Repo.TaskPaused(ctx, taskID)
	return t, err
}

// ResumeTaskAs is POST /api/tasks/{id}/resume: it lifts a task's pause (the managers, or the member who created it, as
// for the pause: a member whose starts were turned off still lifts their own pause); a task that is not paused is
// resumed as one BLOCKED on CI (KIN-105), as before. Resuming a task that is neither is domain.ErrInvalidTransition.
// Whether the task is paused is decided in the transaction that lifts the pause. A task whose last step finished while
// it was paused moves on to verification now.
func (s *Service) ResumeTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	var t domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if t, err = s.Repo.Task(ctx, taskID); err != nil {
			return err
		}
		paused, err := s.Repo.TaskPaused(ctx, taskID)
		if err != nil {
			return err
		}
		if !paused {
			t, err = s.ResumeCIAs(ctx, p, taskID)
			return err
		}
		if err := s.mayStop(ctx, p, t); err != nil {
			return err
		}
		changed, err := s.Repo.SetTaskPaused(ctx, t.ID, false, p.UserID, s.now())
		t.Paused = false
		if err != nil || !changed {
			return err
		}
		if err := s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskResumed, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID}); err != nil {
			return err
		}
		return s.syncFinishedWhilePaused(ctx, t)
	})
	if err == nil {
		t, err = s.Repo.Task(ctx, taskID)
	}
	return t, err
}

// LiftPauseAs is ResumeTaskAs for a paused task only (KIN-644): a task that is not paused is domain.ErrInvalidTransition,
// never resumed as one blocked on CI, which could merge.
func (s *Service) LiftPauseAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		switch paused, err := s.Repo.TaskPaused(ctx, taskID); {
		case err != nil:
			return err
		case !paused:
			return fmt.Errorf("task %s is not paused: %w", taskID, domain.ErrInvalidTransition)
		}
		_, err := s.ResumeTaskAs(ctx, p, taskID)
		return err
	})
	if err != nil {
		return domain.Task{}, err
	}
	return s.Repo.Task(ctx, taskID)
}

// syncFinishedWhilePaused moves a running task whose execution finished during the pause on to verification (syncTask
// held it back).
func (s *Service) syncFinishedWhilePaused(ctx context.Context, t domain.Task) error {
	if t.State != domain.TaskRunning && (t.State != domain.TaskBlocked || t.BlockedFrom != domain.TaskRunning) {
		return nil
	}
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.syncTask(ctx, &e, s.now())
}
