package domain

import (
	"slices"
	"time"
)

// Agent queues (KIN-243, RFC KB KIN-A-34 §5): the phases a queue shows and the ETA samples.

// Queue phases: the planner, an implementation (a step outside the review loop too), its independent review, and the
// runner's push of the reviewed head.
const (
	QueuePhasePlan      = "plan"
	QueuePhaseImplement = "implement"
	QueuePhaseReview    = "review"
	QueuePhasePublish   = "publish"
)

// ETA samples: the median of the last ETASampleWindow succeeded attempts of a phase and CLI that ended within
// ETASampleAge; fewer than MinETASamples give no estimate.
const (
	MinETASamples   = 5
	ETASampleWindow = 50
	ETASampleAge    = 30 * 24 * time.Hour
)

// QueuePhase is the phase the step's next (or current) attempt runs.
func (s *Step) QueuePhase() string {
	switch s.Phase {
	case PhaseReview:
		return QueuePhaseReview
	case PhasePublish:
		return QueuePhasePublish
	}
	return QueuePhaseImplement
}

// AttemptQueuePhase is the queue phase of an attempt by its recorded role ("" outside the review loop).
func AttemptQueuePhase(role string) string {
	switch role {
	case StepRoleReviewer:
		return QueuePhaseReview
	case StepRolePublisher:
		return QueuePhasePublish
	}
	return QueuePhaseImplement
}

// SucceededWork is the agent time of a succeeded attempt with a complete work period: an ETA sample.
func (a Attempt) SucceededWork() (time.Duration, bool) {
	if a.State != AttemptSucceeded {
		return 0, false
	}
	st, d := a.Work(time.Time{})
	return d, st == WorkComplete
}

// MedianDuration is the median of samples; false with fewer than MinETASamples (no estimate). samples is not changed.
func MedianDuration(samples []time.Duration) (time.Duration, bool) {
	if len(samples) < MinETASamples {
		return 0, false
	}
	s := slices.Clone(samples)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2], true
	}
	return (s[n/2-1] + s[n/2]) / 2, true
}
