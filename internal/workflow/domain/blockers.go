package domain

import (
	"strings"
	"time"
)

// What the blockers read model (KIN-244, RFC KB KIN-A-34 §4) asks of the aggregates.

// FailedBlockerAge is how long a FAILED task without a local card counts as a blocker: nothing dismisses such a
// task, so an old failure would stay in the list forever. A card's failure lasts until the card is done or run again.
const FailedBlockerAge = 30 * 24 * time.Hour

// ownerActionMark is in every cli_limit detail that only the Owner can lift (PickRoute, HoldStepForCLILimit and
// HoldPlanningForCLILimit write it).
const ownerActionMark = "waiting for the Owner: "

// NeedsOwner reports a wait that does not end by itself: the CLI is logged out or refused by billing on every
// runner, until the Owner marks it ready again (KIN-83), or a runner could not install an SDK the step needs
// (SDKFailure).
func (r Reason) NeedsOwner() bool {
	if _, sdk := SDKFailureFrom(r); sdk {
		return true
	}
	return r.Code == WaitCLILimit && strings.Contains(r.Detail, ownerActionMark)
}

// NetworkRetryAt is when a step WAITING for the network is due again (nil: now, or it does not wait for it).
func (s *Step) NetworkRetryAt() *time.Time {
	a := s.lastAttempt()
	if !s.WaitingForNetwork() || a == nil || a.FinishedAt == nil {
		return nil
	}
	at := a.FinishedAt.Add(NetworkRetryDelayAfter(s.NetworkHolds))
	return &at
}

// ReviewRejected reports a step that FAILED because the reviewer still requests changes after the last fix round
// (its final review itself ended well), as opposed to a failed attempt.
func (s *Step) ReviewRejected() bool {
	a := s.lastAttempt()
	return s.State == StepFailed && s.Review && s.Phase == PhaseReview && s.Round >= MaxFixRounds &&
		a != nil && a.State == AttemptSucceeded
}
