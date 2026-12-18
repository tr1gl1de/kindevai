package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KindTaskInterrupted is the audit kind of an interrupt of a working task (KIN-532).
const KindTaskInterrupted = "task.interrupted"

// CancelReasonInterrupted: the Owner interrupted the attempt (KIN-532). The runner stops the AI CLI at a safe point and
// reports the attempt cancelled with this reason; the step runs again at once and resumes the CLI's session.
const CancelReasonInterrupted = "interrupted"

// ErrNotInterruptible: the task has no running agent attempt to interrupt (it does not work, or only a reviewer, a
// publisher or nothing at all runs now). The message is not stored.
var ErrNotInterruptible = domain.ErrNotInterruptible

// Interrupted is what InterruptTask did: the note that carries the message and the attempts it asked to stop.
type Interrupted struct {
	Note     domain.AgentNote
	Steps    []string // the keys of the steps whose attempts were asked to stop
	Replayed bool     // the same submission (request key) was already stored: nothing was sent again
}

// InterruptTask is the person's message to a working task that is read now (KIN-532, KB KIN-A-14): the message is stored as a
// note to the agent (untrusted fenced text, rules and permissions unchanged, the chat's limits; only who may work on the
// task, audited) and every running implementation attempt of the task is asked to stop at a safe point. When its runner
// reports the stop (workflow.FailStepAt), the attempt is recorded as interrupted, not failed, and the step runs again at
// once with the note in its prompt, resuming the CLI's session. A task that does not work, or whose running attempts
// cannot read a message (reviewer, publisher), is ErrNotInterruptible and nothing is stored.
func (s *Service) InterruptTask(ctx context.Context, p auth.Principal, taskID, message, requestKey string) (Interrupted, error) {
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
		if err := s.mayWork(ctx, p, t); err != nil {
			return err
		}
		if t.State != domain.TaskRunning {
			return fmt.Errorf("task %s is %s: %w", t.ID, t.State, ErrNotInterruptible)
		}
		e, err := s.Repo.LatestExecution(ctx, t.ID)
		if err != nil {
			return err
		}
		targets := e.InterruptTargets()
		if len(targets) == 0 {
			return fmt.Errorf("task %s: %w", t.ID, ErrNotInterruptible)
		}
		if s.Dispatcher == nil {
			return errors.New("workflow: no runner dispatcher to stop the attempt")
		}
		n, replayed, limited, err := s.storeAgentNote(ctx, p, t, message, requestKey)
		if err != nil {
			return err
		}
		if limited != nil {
			refused = limited
			return nil
		}
		out = Interrupted{Note: n, Replayed: replayed}
		if replayed {
			return nil
		}
		for _, tg := range targets {
			if err := s.Dispatcher.Cancel(ctx, tg.RunnerID, tg.StepID, tg.Fence, CancelReasonInterrupted); err != nil {
				return fmt.Errorf("queueing the interrupt of step %s: %w", tg.StepID, err)
			}
			if st := e.Step(tg.StepID); st != nil {
				out.Steps = append(out.Steps, st.Key)
			}
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskInterrupted, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"note": n.ID, "steps": strings.Join(out.Steps, ",")}})
	})
	if err == nil && refused != nil {
		return Interrupted{}, refused
	}
	return out, err
}

// interruptEnds reports whether the runner's failure report of the attempt under fence is the end of an interrupt this
// task asked for: the runner's reason says so and a note of the person waits unread that was written after the attempt
// started (an interrupt always stores one). A runner cannot end attempts "interrupted" on its own for ever: each one
// needs a person's unread note, which the next attempt reads.
func (s *Service) interruptEnds(ctx context.Context, e *domain.Execution, stepID, runnerID string, fence int64, msg string) (bool, error) {
	if !domain.InterruptedReport(msg) || s.AgentNotes == nil {
		return false, nil
	}
	st := e.Step(stepID)
	if st == nil {
		return false, nil
	}
	i := slices.IndexFunc(st.Attempts, func(a domain.Attempt) bool { return a.RunnerID == runnerID && a.Fence == fence })
	if i < 0 {
		return false, nil
	}
	started := st.Attempts[i].StartedAt
	notes, err := s.AgentNotes.AgentNotes(ctx, e.TaskID, MaxAgentNotes)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(notes, func(n domain.AgentNote) bool {
		return n.ReadAt == nil && !n.CreatedAt.Before(started)
	}), nil
}
