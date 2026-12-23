package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KindTaskInterrupted is the audit kind of an interrupt of a working task (KIN-532).
const KindTaskInterrupted = "task.interrupted"

// CancelReasonInterrupted: the Owner interrupted the attempt (KIN-532). The runner stops the AI CLI at a safe point and
// reports the attempt cancelled with this reason; the step runs again at once and resumes the CLI's session.
const CancelReasonInterrupted = "interrupted"

// ErrNotInterruptible: the task does not work (not running, not blocked), so nothing would read the message. The message
// is not stored.
var ErrNotInterruptible = domain.ErrNotInterruptible

// ErrNoDispatcher: the process has no way to reach runners, so an attempt cannot be stopped.
var ErrNoDispatcher = errors.New("workflow: no runner dispatcher to stop the attempt")

// The status of an interrupt: its attempts are asked to stop at a safe point, or none runs at this moment and the
// message waits for the task's next work attempt (a step between attempts, waiting for a decision or a runner, paused).
const (
	InterruptStopping = "stopping"
	InterruptQueued   = "queued"
	// InterruptQueuedForImplementer: only a reviewer or a publisher runs, which cannot read a message; the next
	// implementation attempt does.
	InterruptQueuedForImplementer = "queued_for_implementer"
)

// Interrupted is what InterruptTask did: the note that carries the message and the attempts it asked to stop.
type Interrupted struct {
	Note     domain.AgentNote
	Status   string   // InterruptStopping | InterruptQueued
	Steps    []string // the keys of the steps whose attempts were asked to stop
	Replayed bool     // the same submission (request key) was already stored: nothing was sent again
}

// InterruptTask is the person's message to a working task that is read now (KIN-532, KB KIN-A-14): the message is stored as a
// note to the agent (untrusted fenced text, rules and permissions unchanged, the chat's limits; only who may work on the
// task, audited) and every running implementation attempt of the task is asked to stop at a safe point. When its runner
// reports the stop (workflow.FailStepAt), the attempt is recorded as interrupted, not failed, and the step runs again at
// once with the note in its prompt, resuming the CLI's session. When no attempt runs at this moment (the step is between
// attempts, waits for a decision or a runner, the task is blocked or paused) the note is stored all the same and the
// status is "queued": the next work attempt reads it. Only a task that does not work is ErrNotInterruptible.
func (s *Service) InterruptTask(ctx context.Context, p auth.Principal, taskID, message, requestKey string) (Interrupted, error) {
	if s.Dispatcher == nil {
		return Interrupted{}, ErrNoDispatcher
	}
	if err := s.agentNotesOn(); err != nil {
		return Interrupted{}, err
	}
	if err := validRequestKey(requestKey); err != nil {
		return Interrupted{}, err
	}
	var out Interrupted
	var refused error
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		out, refused, err = s.storeInterrupt(ctx, p, t, message, requestKey)
		return err
	})
	if err == nil && refused != nil {
		return Interrupted{}, refused
	}
	return out, err
}

// storeInterrupt is InterruptTask in the caller's transaction, which has a Dispatcher and notes. A refusal by a limit
// comes back as refused (see storeAgentNote).
func (s *Service) storeInterrupt(ctx context.Context, p auth.Principal, t domain.Task, message, requestKey string) (out Interrupted, refused, err error) {
	if err := s.mayWork(ctx, p, t); err != nil {
		return out, nil, err
	}
	if !domain.TakesAgentNotes(t) {
		return out, nil, fmt.Errorf("task %s is %s: %w", t.ID, t.State, ErrNotInterruptible)
	}
	n, replayed, refused, err := s.storeAgentNote(ctx, p, t, message, requestKey)
	if err != nil || refused != nil {
		return out, refused, err
	}
	out = Interrupted{Note: n, Replayed: replayed, Status: InterruptQueued}
	if replayed {
		return out, nil, nil
	}
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return out, nil, err
	}
	if err == nil && t.State == domain.TaskRunning {
		var targets []domain.AgentReleased
		if err := s.applyExecution(ctx, e, func(_ context.Context, e *domain.Execution, _ time.Time) error {
			targets = e.RequestInterrupt()
			return nil
		}); err != nil {
			return out, nil, err
		}
		for _, tg := range targets {
			if err := s.Dispatcher.Cancel(ctx, tg.RunnerID, tg.StepID, tg.Fence, CancelReasonInterrupted); err != nil {
				return out, nil, fmt.Errorf("queueing the interrupt of step %s: %w", tg.StepID, err)
			}
			if st := e.Step(tg.StepID); st != nil {
				out.Steps = append(out.Steps, st.Key)
			}
		}
		switch {
		case len(targets) > 0:
			out.Status = InterruptStopping
		case e.Working():
			out.Status = InterruptQueuedForImplementer
		}
	}
	return out, nil, s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskInterrupted, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"note": n.ID, "status": out.Status,
			"steps": strings.Join(out.Steps, ",")}})
}
