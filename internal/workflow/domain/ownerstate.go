package domain

import "slices"

// The owner's states (KIN-590): the words a person reads for the server's states. The browser's badges map them in
// web/src/features/tasks/ownerState.ts; the task list filters and counts by the same rule here (KIN-627), and
// testdata/owner_states.json keeps both equal.

// OwnerState is a group of the task list.
type OwnerState string

const (
	OwnerPreparing OwnerState = "preparing"
	OwnerWaiting   OwnerState = "waiting" // a person has to act
	OwnerWorking   OwnerState = "working"
	OwnerDone      OwnerState = "done"
	OwnerFailed    OwnerState = "failed"
	OwnerClosed    OwnerState = "closed"
)

// AllOwnerStates lists every group.
var AllOwnerStates = []OwnerState{OwnerPreparing, OwnerWaiting, OwnerWorking, OwnerDone, OwnerFailed, OwnerClosed}

// Hold is what the blockers say of a task.
type Hold int

const (
	HoldNone   Hold = iota // nothing is known to hold it
	HoldSystem             // everything that holds it ends by itself
	HoldPerson             // something that holds it waits for a person
)

// OwnerStateOf is the group of a task in state s, with the wait reason of a BLOCKED one and what holds it.
func OwnerStateOf(s TaskState, reason WaitReason, hold Hold) OwnerState {
	switch s {
	case TaskCompleted:
		return OwnerDone
	case TaskFailed:
		return OwnerFailed
	case TaskCancelled:
		return OwnerClosed
	}
	switch {
	case hold == HoldPerson || s == TaskAwaitingApproval:
		return OwnerWaiting
	case s == TaskCreated || s == TaskAnalyzing || s == TaskReady:
		return OwnerPreparing
	case s != TaskBlocked || hold == HoldSystem:
		return OwnerWorking
	}
	switch reason {
	case "", WaitApproval, WaitDecision, WaitCI, WaitAgent:
		return OwnerWaiting
	}
	return OwnerWorking
}

var groupStates = map[OwnerState][]TaskState{
	OwnerPreparing: {TaskCreated, TaskAnalyzing, TaskReady},
	OwnerWaiting:   {TaskCreated, TaskAnalyzing, TaskReady, TaskAwaitingApproval, TaskRunning, TaskVerifying, TaskBlocked},
	OwnerWorking:   {TaskRunning, TaskVerifying, TaskBlocked},
	OwnerDone:      {TaskCompleted},
	OwnerFailed:    {TaskFailed},
	OwnerClosed:    {TaskCancelled},
}

// TaskStates are the server's states a group may hold.
func (g OwnerState) TaskStates() []TaskState { return slices.Clone(groupStates[g]) }

// ByHold reports a group whose tasks the server's state alone does not tell.
func (g OwnerState) ByHold() bool {
	return g == OwnerPreparing || g == OwnerWaiting || g == OwnerWorking
}

// Valid reports a known group.
func (g OwnerState) Valid() bool { return slices.Contains(AllOwnerStates, g) }
