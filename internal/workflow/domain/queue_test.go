package domain

import (
	"testing"
	"time"
)

func TestMedianDurationNeedsEnoughSamples(t *testing.T) {
	t.Parallel()
	m := time.Minute
	cases := []struct {
		name    string
		samples []time.Duration
		want    time.Duration
		ok      bool
	}{
		{"none", nil, 0, false},
		{"four", []time.Duration{m, m, m, m}, 0, false},
		{"five odd", []time.Duration{5 * m, m, 3 * m, 2 * m, 4 * m}, 3 * m, true},
		{"six even", []time.Duration{m, 2 * m, 3 * m, 4 * m, 5 * m, 6 * m}, 3*m + 30*time.Second, true},
	}
	for _, c := range cases {
		got, ok := MedianDuration(c.samples)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: MedianDuration = %v, %v; want %v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
	in := []time.Duration{5 * m, m, 3 * m, 2 * m, 4 * m}
	MedianDuration(in)
	if in[0] != 5*m {
		t.Error("MedianDuration reordered its input")
	}
}

func TestQueuePhases(t *testing.T) {
	t.Parallel()
	for role, want := range map[string]string{"": QueuePhaseImplement, StepRoleImplementer: QueuePhaseImplement,
		StepRoleReviewer: QueuePhaseReview, StepRolePublisher: QueuePhasePublish} {
		if got := AttemptQueuePhase(role); got != want {
			t.Errorf("AttemptQueuePhase(%q) = %q, want %q", role, got, want)
		}
	}
	for phase, want := range map[string]string{PhaseImplement: QueuePhaseImplement, PhaseReview: QueuePhaseReview,
		PhasePublish: QueuePhasePublish} {
		st := Step{Phase: phase}
		if got := st.QueuePhase(); got != want {
			t.Errorf("Step{Phase: %q}.QueuePhase() = %q, want %q", phase, got, want)
		}
	}
}

func TestWorkDurationOfAnAttempt(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	end := start.Add(7 * time.Minute)
	ok := Attempt{State: AttemptSucceeded, WorkStart: &start, WorkEnd: &end}
	if d, good := ok.SucceededWork(); !good || d != 7*time.Minute {
		t.Fatalf("SucceededWork = %v, %v", d, good)
	}
	for name, a := range map[string]Attempt{
		"failed":     {State: AttemptFailed, WorkStart: &start, WorkEnd: &end},
		"incomplete": {State: AttemptSucceeded, WorkStart: &start, WorkEnd: &end, WorkIncomplete: true},
		"no end":     {State: AttemptSucceeded, WorkStart: &start},
		"backwards":  {State: AttemptSucceeded, WorkStart: &end, WorkEnd: &start},
	} {
		if _, good := a.SucceededWork(); good {
			t.Errorf("%s: counted as a sample", name)
		}
	}
}
