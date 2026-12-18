package domain

import (
	"fmt"
	"time"
)

// Interrupting a running task (KIN-532, epic KIN-530). The Owner (or a member who works on the task) sends a message while an
// agent works and wants it read now, not at the attempt's end. The message is stored as a note to the agent (KIN-398:
// untrusted, fenced, rules and permissions unchanged); the runner stops the AI CLI at a safe point (after the tool call
// in flight) with its work kept on the step's branch; the attempt is recorded as cancelled-interrupted, not failed (the
// retry budget is untouched); the step is READY at once on the runner that holds the branch and the next attempt
// resumes the CLI's session, its prompt carrying the note.

// InterruptedReason is the attempt's Error of an attempt the Owner interrupted.
const InterruptedReason = "interrupted by the owner"

// interruptedReport is what the runner reports as the reason of an attempt it stopped for an interrupt: the failure
// "cancelled: " + protocol.CancelInterrupted (the domain does not import the protocol).
const interruptedReport = "cancelled: interrupted"

// InterruptedReport reports the runner's end reason of an attempt it stopped at an interrupt.
func InterruptedReport(reason string) bool { return reason == interruptedReport }

// Interrupted reports an attempt that ended as an interrupt.
func (a Attempt) Interrupted() bool {
	return a.State == AttemptCancelled && a.Error == InterruptedReason
}

// InterruptTargets are the attempts an interrupt of the execution stops: the RUNNING implementations (a reviewer and a
// publisher have no prompt that could carry the message). Nothing changes yet: the attempt ends when its runner
// reports the stop (Interrupted).
func (e *Execution) InterruptTargets() []AgentReleased {
	if e.State != ExecutionRunning {
		return nil
	}
	var out []AgentReleased
	for i := range e.Steps {
		s := &e.Steps[i]
		if role := s.attemptRole(); s.State == StepRunning && s.RunnerID != "" && (role == "" || role == StepRoleImplementer) {
			out = append(out, AgentReleased{StepID: s.ID, RunnerID: s.RunnerID, Fence: s.Fence})
		}
	}
	return out
}

// Interrupted ends the attempt of runnerID under fence, which the runner stopped at an interrupt: it is recorded
// cancelled with InterruptedReason (the retry budget stays), the claim is released and the step is READY at once, pinned to
// the runner that holds its branch and CLI session. The workspace was finished by the runner before it reported.
func (e *Execution) Interrupted(stepID, runnerID string, fence int64, now time.Time) error {
	s, err := e.holder(stepID, runnerID, fence, "interrupt")
	if err != nil {
		return err
	}
	if !reportable(s) {
		return invalidStep(s, "interrupt")
	}
	s.finishAttempt(AttemptCancelled, InterruptedReason, now)
	s.move(StepReady)
	s.RunnerID, s.PinnedRunner = "", runnerID
	return nil
}

// InterruptedSession is the CLI session the step's next attempt resumes: that of its latest attempt when the owner
// interrupted it, with the runner that holds it and the CLI that wrote it (a session is resumed only by the same CLI).
// ok is false when the latest attempt ended otherwise or reported no session (the next attempt then starts a fresh
// session and the prompt carries the note).
func (s *Step) InterruptedSession() (session, runnerID, agent string, ok bool) {
	a := s.lastAttempt()
	if a == nil || !a.Interrupted() || a.Report.Session == "" || a.RunnerID == "" {
		return "", "", "", false
	}
	return a.Report.Session, a.RunnerID, a.Agent, true
}

// ErrNotInterruptible: the task has no attempt of an agent that can be interrupted now.
var ErrNotInterruptible = fmt.Errorf("no running attempt to interrupt: %w", ErrInvalidTransition)
