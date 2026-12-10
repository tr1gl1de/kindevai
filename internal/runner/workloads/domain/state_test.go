package domain

import (
	"errors"
	"testing"
)

// TestNextCoversEveryTransition pins the whole table: every (state, event) pair either moves to the listed state
// or is refused with ErrTransition.
func TestNextCoversEveryTransition(t *testing.T) {
	t.Parallel()
	want := map[State]map[Event]State{
		Provisioning: {EvStart: Starting, EvStop: Stopping, EvFail: Failed, EvLost: Offline, EvProvision: Provisioning, EvRemove: Removing},
		Starting:     {EvReady: Idle, EvJobStarted: Busy, EvDrain: Draining, EvStop: Stopping, EvFail: Failed, EvLost: Offline, EvRemove: Removing},
		Idle:         {EvJobStarted: Busy, EvDrain: Draining, EvStop: Stopping, EvUpdate: Updating, EvFail: Failed, EvLost: Offline, EvReady: Idle, EvRemove: Removing},
		Busy:         {EvJobFinished: Idle, EvDrain: Draining, EvStop: Stopping, EvFail: Failed, EvLost: Offline, EvJobStarted: Busy, EvRemove: Removing},
		Draining:     {EvDrain: Draining, EvStop: Stopping, EvFail: Failed, EvLost: Offline, EvRemove: Removing, EvStart: Starting},
		Stopping:     {EvDisabled: Disabled, EvSuspended: Suspended, EvUpdate: Updating, EvFail: Failed, EvRemove: Removing, EvStart: Starting},
		Suspended:    {EvProvision: Provisioning, EvStart: Starting, EvUpdate: Updating, EvDisabled: Disabled, EvSuspended: Suspended, EvFail: Failed, EvRemove: Removing},
		Disabled:     {EvProvision: Provisioning, EvStart: Starting, EvUpdate: Updating, EvSuspended: Suspended, EvDisabled: Disabled, EvFail: Failed, EvRemove: Removing},
		Updating:     {EvStart: Starting, EvStop: Stopping, EvFail: Failed, EvRemove: Removing, EvDisabled: Disabled, EvSuspended: Suspended},
		Offline:      {EvReady: Idle, EvJobStarted: Busy, EvProvision: Provisioning, EvStart: Starting, EvStop: Stopping, EvFail: Failed, EvLost: Offline, EvRemove: Removing, EvDisabled: Disabled, EvSuspended: Suspended},
		Failed:       {EvProvision: Provisioning, EvStart: Starting, EvStop: Stopping, EvUpdate: Updating, EvFail: Failed, EvRemove: Removing, EvDisabled: Disabled, EvSuspended: Suspended},
		Removing:     {EvRemove: Removing, EvFail: Failed},
	}
	if len(want) != len(States) {
		t.Fatalf("table covers %d states, there are %d", len(want), len(States))
	}
	for _, s := range States {
		for _, ev := range Events {
			got, err := Next(s, ev)
			to, ok := want[s][ev]
			switch {
			case ok && (err != nil || got != to):
				t.Errorf("Next(%s, %s) = %s, %v; want %s", s, ev, got, err, to)
			case !ok && !errors.Is(err, ErrTransition):
				t.Errorf("Next(%s, %s) = %s, %v; want ErrTransition", s, ev, got, err)
			case !ok && got != s:
				t.Errorf("Next(%s, %s) refused but moved to %s", s, ev, got)
			}
		}
	}
	if _, err := Next("bogus", EvStart); !errors.Is(err, ErrTransition) {
		t.Fatalf("unknown state: %v", err)
	}
}

func TestRunningStates(t *testing.T) {
	t.Parallel()
	for _, s := range States {
		want := s == Starting || s == Idle || s == Busy || s == Draining
		if s.Running() != want {
			t.Errorf("%s.Running() = %v", s, !want)
		}
	}
}

func TestBackoffGrowsAndCaps(t *testing.T) {
	t.Parallel()
	if FailureBackoff(0) != 0 {
		t.Fatal("no failure: no wait")
	}
	prev := FailureBackoff(1)
	if prev != BackoffMin {
		t.Fatalf("first = %v", prev)
	}
	for n := 2; n < 20; n++ {
		b := FailureBackoff(n)
		if b < prev || b > BackoffMax {
			t.Fatalf("FailureBackoff(%d) = %v after %v", n, b, prev)
		}
		prev = b
	}
	if prev != BackoffMax {
		t.Fatalf("not capped: %v", prev)
	}
}
