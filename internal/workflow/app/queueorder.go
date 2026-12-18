package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Queue order from the API (KIN-538, KB KIN-A-14): a manager raises a queued task to the front of its priority class
// or pins it ahead of everything. Both only change who gets the next free slot: a step a runner already holds is never
// taken back. The order is stored beside the task (task_queue_order), so it survives a restart.
const (
	KindTaskRaised   = "task.raised"   // a manager raised a task to the front of its priority class
	KindTaskPinned   = "task.pinned"   // a manager pinned a task to the head of the queue
	KindTaskUnpinned = "task.unpinned" // a manager lifted a pin
)

// raiseStep is how far ahead of the earliest same-priority arrival a raised task is placed.
const raiseStep = time.Millisecond

// queued reports whether the task waits for a slot: READY, or RUNNING with steps still to be claimed.
func queued(t domain.Task) bool { return t.State == domain.TaskReady || t.State == domain.TaskRunning }

// RaiseTaskAs is POST /api/tasks/{id}/raise (Owner or project manager): the task takes the front of its priority
// class. Its arrival time in the order becomes just before the earliest one of the same priority, so later raises go
// in front of earlier ones and the priority rules of the start order stay intact. Raising the task already at the
// front changes nothing and is not audited.
func (s *Service) RaiseTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	var t domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if t, err = s.queueTask(ctx, p, taskID); err != nil {
			return err
		}
		self, others, err := s.sameClass(ctx, t)
		if err != nil {
			return err
		}
		front := self.Since
		for _, o := range others {
			if o.Since.Compare(front) <= 0 {
				front = o.Since.Add(-raiseStep)
			}
		}
		if front.Equal(self.Since) {
			return nil
		}
		if err := s.Repo.SetTaskRaise(ctx, t.ID, front); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskRaised, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID})
	})
	return t, err
}

// PinTaskAs is POST /api/tasks/{id}/pin; UnpinTaskAs is /unpin. Pinned tasks start before all others, the earlier pin
// first. Repeating either changes nothing and is not audited again.
func (s *Service) PinTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	return s.setPin(ctx, p, taskID, true)
}

// UnpinTaskAs lifts the pin; the task is ordered by its priority and arrival again.
func (s *Service) UnpinTaskAs(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	return s.setPin(ctx, p, taskID, false)
}

func (s *Service) setPin(ctx context.Context, p auth.Principal, taskID string, pinned bool) (domain.Task, error) {
	var t domain.Task
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		if t, err = s.queueTask(ctx, p, taskID); err != nil {
			if !pinned && t.ID != "" && err != nil && isInvalid(err) {
				// A task that left the queue may still carry a pin: unpinning it is always allowed.
				return s.unpinGone(ctx, p, t)
			}
			return err
		}
		changed, err := s.Repo.SetTaskPin(ctx, t.ID, pinned, s.now())
		if err != nil {
			return err
		}
		t.Pinned = pinned
		if !changed {
			return nil
		}
		kind := KindTaskPinned
		if !pinned {
			kind = KindTaskUnpinned
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: kind, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID})
	})
	return t, err
}

func (s *Service) unpinGone(ctx context.Context, p auth.Principal, t domain.Task) error {
	changed, err := s.Repo.SetTaskPin(ctx, t.ID, false, s.now())
	if err != nil || !changed {
		return err
	}
	return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskUnpinned, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID})
}

func isInvalid(err error) bool { return errors.Is(err, domain.ErrInvalidTransition) }

// queueTask loads the task and checks that the caller manages its project and that it is in the queue. A task that is
// not queued comes back with domain.ErrInvalidTransition (and the task, for unpinning).
func (s *Service) queueTask(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayManage(ctx, p, t.ProjectID); err != nil {
		return domain.Task{}, err
	}
	if !queued(t) {
		return t, fmt.Errorf("task %s is %s: queue order: %w", t.ID, t.State, domain.ErrInvalidTransition)
	}
	return t, nil
}

// sameClass returns the queue entry of the task and the other entries of the same priority.
// It compares across the ready and the execution queues, although the scheduler claims them in separate loops
// (starts first, then steps): that is intended, a raise means "ahead of everything of its priority that waits".
func (s *Service) sameClass(ctx context.Context, t domain.Task) (StartEntry, []StartEntry, error) {
	ready, err := s.Repo.ReadyQueue(ctx)
	if err != nil {
		return StartEntry{}, nil, err
	}
	running, err := s.Repo.ExecutionQueue(ctx)
	if err != nil {
		return StartEntry{}, nil, err
	}
	selfID := t.ID
	if t.State == domain.TaskRunning {
		e, err := s.Repo.LatestExecution(ctx, t.ID)
		if err != nil {
			return StartEntry{}, nil, err
		}
		selfID = e.ID
	}
	var self StartEntry
	found := false
	all := append(ready, running...)
	for _, e := range all {
		if e.ID == selfID {
			self, found = e, true
		}
	}
	if !found {
		return StartEntry{}, nil, fmt.Errorf("task %s is not in the queue: %w", t.ID, domain.ErrInvalidTransition)
	}
	var others []StartEntry
	for _, e := range all {
		if e.ID != selfID && e.Priority == self.Priority && e.Pinned.IsZero() {
			others = append(others, e)
		}
	}
	return self, others, nil
}
