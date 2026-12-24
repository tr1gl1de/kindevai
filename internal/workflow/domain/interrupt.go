package domain

import (
	"fmt"
	"slices"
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

// InterruptRequestedMark is the Error of a RUNNING attempt the Control Plane asked to stop for an interrupt. Only the
// Control Plane sets it (never a runner's report), so a runner cannot end an attempt "interrupted" on its own, and it
// covers exactly that attempt: not a plain note, not another step of the task.
const InterruptRequestedMark = "interrupt requested: waiting for the agent to stop"

// RequestInterrupt marks the attempts an interrupt of the execution stops — the RUNNING implementations (a reviewer and a
// publisher have no prompt that could carry the message) — and returns them for the runners' cancel. The attempt ends
// when its runner reports the stop (Interrupted). A CLAIMED implementation, whose prompt was sent but whose attempt has
// not started, is taken back at once: its claim is released (READY again, as TakeBypass does), the token goes stale and
// the next claim's prompt carries the message. Asking again marks (and returns) the same running attempts: the command
// is deduplicated by its id.
//
// The mark is the Error of the RUNNING attempt (the column otherwise holds why an attempt ended); views must not show it
// as an error (InterruptPending).
func (e *Execution) RequestInterrupt() []AgentReleased {
	var out []AgentReleased
	for _, s := range e.InterruptTargets() {
		out = append(out, AgentReleased{StepID: s.ID, RunnerID: s.RunnerID, Fence: s.Fence})
		if s.State == StepClaimed {
			s.move(StepReady)
			s.RunnerID = ""
			continue
		}
		s.lastAttempt().Error = InterruptRequestedMark
	}
	return out
}

// InterruptTargets are the steps whose attempts RequestInterrupt would stop now; it changes nothing (KIN-422: the person
// is told what they are before they confirm).
func (e *Execution) InterruptTargets() []*Step {
	if e.State != ExecutionRunning {
		return nil
	}
	var out []*Step
	for i := range e.Steps {
		s := &e.Steps[i]
		role := s.attemptRole()
		if s.RunnerID == "" || (role != "" && role != StepRoleImplementer) {
			continue
		}
		a := s.lastAttempt()
		if s.State == StepClaimed || s.State == StepRunning && a != nil && a.State == AttemptRunning {
			out = append(out, s)
		}
	}
	return out
}

// Working reports whether a step holds a runner now (claimed or running), whatever its role: with no interrupt target
// among them, the message waits for an implementer's next attempt.
func (e *Execution) Working() bool {
	return e.State == ExecutionRunning && slices.ContainsFunc(e.Steps, func(s Step) bool {
		return s.RunnerID != "" && (s.State == StepClaimed || s.State == StepRunning)
	})
}

// InterruptPending reports an attempt whose Error is the interrupt's mark: the runner has not yet reported the stop.
func (a Attempt) InterruptPending() bool {
	return a.State == AttemptRunning && a.Error == InterruptRequestedMark
}

// InterruptRequested reports an attempt of runnerID under fence that RequestInterrupt marked and that still runs (or whose
// outcome is unknown): the end its runner reports is the interrupt's.
func (e *Execution) InterruptRequested(stepID, runnerID string, fence int64) bool {
	s := e.Step(stepID)
	if s == nil || e.State != ExecutionRunning || s.RunnerID != runnerID || s.Fence != fence || !reportable(s) {
		return false
	}
	a := s.lastAttempt()
	return a != nil && a.Fence == fence && a.Error == InterruptRequestedMark
}

// Interrupted ends the attempt of runnerID under fence, which the runner stopped at an interrupt: it is recorded
// cancelled with InterruptedReason (the retry budget stays), the claim is released and the step is READY at once, pinned to
// the runner that holds its branch and CLI session (a pinned runner that is disabled, revoked or lost for good releases
// the step like any pinned step: it then starts on another runner, without the session). The workspace was finished by
// the runner before it reported. An attempt no interrupt asked to stop is ErrInvalidTransition.
func (e *Execution) Interrupted(stepID, runnerID string, fence int64, now time.Time) error {
	s, err := e.holder(stepID, runnerID, fence, "interrupt")
	if err != nil {
		return err
	}
	if !e.InterruptRequested(stepID, runnerID, fence) {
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

// SessionFree reports whether no implementer works, or may go on, in the CLI session of the step's earlier attempts
// (KIN-422): a next attempt resumes one after an interrupt or an answered question. A reviewer and a publisher never do.
func (s *Step) SessionFree() bool {
	switch s.State {
	case StepSucceeded, StepFailed, StepCancelled:
		return true
	case StepClaimed, StepRunning:
		role := s.attemptRole()
		return role == StepRoleReviewer || role == StepRolePublisher
	}
	return false
}

// ErrNotInterruptible: the task does not work (it is not running or blocked), so nothing would read a message.
var ErrNotInterruptible = fmt.Errorf("the task does not work: nothing to interrupt: %w", ErrInvalidTransition)
