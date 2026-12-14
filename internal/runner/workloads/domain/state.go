package domain

import (
	"errors"
	"fmt"
	"time"
)

// State is a managed runner's actual state on this node (KB KIN-A-31 §3.8). The values are the wire values of
// protocol.Actual*, except Removing, which the agent reports as stopping.
type State string

// Actual states.
const (
	Provisioning State = "provisioning" // creating containers, pulling images, registering with GitHub
	Starting     State = "starting"     // containers started, the listener not confirmed yet
	Idle         State = "idle"         // the listener runs, no job
	Busy         State = "busy"         // a job runs (a Runner.Worker process exists)
	Draining     State = "draining"     // labels removed: no new job; waiting for the running one
	Stopping     State = "stopping"     // containers stopping
	Suspended    State = "suspended"    // stopped by the resource governor (KIN-215) or a host shutdown
	Disabled     State = "disabled"     // stopped on purpose (desired disabled, manual off, a stop action)
	Updating     State = "updating"     // containers being recreated from a new image (same registration)
	Offline      State = "offline"      // the containers are gone or Docker is unreachable, not on purpose
	Failed       State = "failed"       // an operation failed; retried with backoff or by an action
	Removing     State = "removing"     // container, volumes and the GitHub registration being deleted
)

// States lists every state.
var States = []State{Provisioning, Starting, Idle, Busy, Draining, Stopping, Suspended, Disabled, Updating, Offline,
	Failed, Removing}

// Running reports whether the runner's listener is (meant to be) up.
func (s State) Running() bool { return s == Starting || s == Idle || s == Busy || s == Draining }

// Event is what happened to a runner.
type Event string

// Events.
const (
	EvProvision   Event = "provision"    // (re)create containers / registration
	EvStart       Event = "start"        // containers started
	EvReady       Event = "ready"        // the listener runs without a job
	EvJobStarted  Event = "job_started"  // a Runner.Worker appeared
	EvJobFinished Event = "job_finished" // the Runner.Worker exited
	EvDrain       Event = "drain"        // labels removed
	EvStop        Event = "stop"         // stopping the containers
	EvDisabled    Event = "disabled"     // stopped on purpose
	EvSuspended   Event = "suspended"    // stopped by the governor or a host shutdown
	EvUpdate      Event = "update"       // recreating from a new spec
	EvLost        Event = "lost"         // the containers went away without the agent
	EvFail        Event = "fail"         // an operation failed
	EvRemove      Event = "remove"       // deleting the runner
)

// Events lists every event.
var Events = []Event{EvProvision, EvStart, EvReady, EvJobStarted, EvJobFinished, EvDrain, EvStop, EvDisabled,
	EvSuspended, EvUpdate, EvLost, EvFail, EvRemove}

// ErrTransition: the event is not valid in the runner's state.
var ErrTransition = errors.New("invalid runner state transition")

var transitions = map[State]map[Event]State{
	Provisioning: {EvProvision: Provisioning, EvStart: Starting, EvStop: Stopping, EvFail: Failed, EvLost: Offline},
	Starting:     {EvReady: Idle, EvJobStarted: Busy, EvDrain: Draining, EvStop: Stopping, EvFail: Failed, EvLost: Offline},
	Idle: {EvReady: Idle, EvJobStarted: Busy, EvDrain: Draining, EvStop: Stopping, EvUpdate: Updating, EvFail: Failed,
		EvLost: Offline},
	Busy: {EvJobStarted: Busy, EvJobFinished: Idle, EvDrain: Draining, EvStop: Stopping, EvFail: Failed,
		EvLost: Offline},
	// A drained runner stays without labels until it is stopped or started again (labels restored).
	Draining: {EvDrain: Draining, EvStart: Starting, EvStop: Stopping, EvFail: Failed, EvLost: Offline},
	Stopping: {EvStart: Starting, EvDisabled: Disabled, EvSuspended: Suspended, EvUpdate: Updating, EvFail: Failed},
	Suspended: {EvProvision: Provisioning, EvStart: Starting, EvUpdate: Updating, EvDisabled: Disabled,
		EvSuspended: Suspended, EvFail: Failed},
	Disabled: {EvProvision: Provisioning, EvStart: Starting, EvUpdate: Updating, EvDisabled: Disabled,
		EvSuspended: Suspended, EvFail: Failed},
	Updating: {EvStart: Starting, EvStop: Stopping, EvDisabled: Disabled, EvSuspended: Suspended, EvFail: Failed},
	Offline: {EvProvision: Provisioning, EvStart: Starting, EvReady: Idle, EvJobStarted: Busy, EvStop: Stopping,
		EvDisabled: Disabled, EvSuspended: Suspended, EvLost: Offline, EvFail: Failed},
	Failed: {EvProvision: Provisioning, EvStart: Starting, EvStop: Stopping, EvUpdate: Updating, EvDisabled: Disabled,
		EvSuspended: Suspended, EvFail: Failed},
	Removing: {EvRemove: Removing, EvFail: Failed},
}

func init() {
	// Every state but Removing can start a removal.
	for s, m := range transitions {
		if s != Removing {
			m[EvRemove] = Removing
		}
	}
}

// Next is the state after ev in s; an invalid event leaves s and returns ErrTransition.
func Next(s State, ev Event) (State, error) {
	if to, ok := transitions[s][ev]; ok {
		return to, nil
	}
	return s, fmt.Errorf("%w: %s on %s", ErrTransition, ev, s)
}

// Backoff of a runner whose operations keep failing: the reconcile loop retries after FailureBackoff(failures).
const (
	BackoffMin = 30 * time.Second
	BackoffMax = 30 * time.Minute
)

// FailureBackoff is the wait before retrying after n consecutive failures (0: none), doubling up to BackoffMax.
func FailureBackoff(n int) time.Duration {
	if n <= 0 {
		return 0
	}
	d := BackoffMin
	for i := 1; i < n && d < BackoffMax; i++ {
		d *= 2
	}
	return min(d, BackoffMax)
}
