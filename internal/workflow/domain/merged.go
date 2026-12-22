package domain

import "time"

// EndedRound is a round EndRound ended. Held: RunnerID may have a process for it and must stop it with this token;
// Waited is what the step waited for ("" when it did not).
type EndedRound struct {
	Held     bool
	RunnerID string
	Fence    int64
	Waited   WaitReason
}

// EndRound ends the round (CI fix, rework or conflict resolution) of a published step whose pull request was merged
// meanwhile (KIN-611): nothing the round makes can reach that pull request any more. The attempt that runs is cancelled
// with why, not failed, and its token is released, so every later report of it is stale; the step goes back to its
// published work and the execution succeeds when nothing else is left. nil: the step has no round.
func (e *Execution) EndRound(stepID, why string, now time.Time) *EndedRound {
	s := e.Step(stepID)
	if s == nil || e.State != ExecutionRunning || s.State == StepSucceeded || s.State == StepCancelled ||
		s.PublishedHead() == "" {
		return nil
	}
	ended := &EndedRound{Held: s.Holding(), RunnerID: s.RunnerID, Fence: s.Fence, Waited: s.WaitReason}
	s.finishAttempt(AttemptCancelled, reasonText(why), now)
	s.AttemptBase = s.publishedBase()
	s.Phase, s.Round, s.RunnerID, s.Reason = PhasePublish, 0, "", ""
	s.Resolving, s.ConflictAllowed, s.ConflictStop = false, false, ""
	if !StepTransitionAllowed(s.State, StepSucceeded) {
		s.move(StepFailed) // as a stopped conflict resolution: the round ends first
	}
	s.move(StepSucceeded)
	e.promote()
	if e.State == ExecutionSucceeded {
		e.Reason, e.FinishedAt = "", &now
	}
	return ended
}

// publishedBase is where the attempts of the step's latest publication start: after the publication before it.
func (s *Step) publishedBase() int {
	found := false
	for i := len(s.Attempts) - 1; i >= 0; i-- {
		if a := s.Attempts[i]; a.Role != StepRolePublisher || a.State != AttemptSucceeded {
			continue
		}
		if found {
			return i + 1
		}
		found = true
	}
	return 0
}
