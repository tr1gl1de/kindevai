package domain

import "fmt"

// The talk about a task (KIN-435): a person writes in one place, and what a message does depends on where the task
// stands. The server decides it, says it before the message is sent, and refuses a message written for something else.
// A kind never widens a right: each is stored by its own use case with its own checks, and none of them approves,
// merges or starts the task's work.

// TalkKind is what a message about a task does.
type TalkKind string

const (
	TalkNone     TalkKind = ""         // the reader may not write
	TalkQuestion TalkKind = "question" // the agent answers; nothing about the task changes (KIN-417)
	TalkNote     TalkKind = "note"     // an agent reads it at the start of its next attempt (KIN-398)
	TalkPlan     TalkKind = "plan"     // the planner answers and may change the plan (KIN-43)
)

// Valid reports a kind a message can have.
func (k TalkKind) Valid() bool { return k == TalkQuestion || k == TalkNote || k == TalkPlan }

// TalkReason says why a message of someone who may work on the task is only a question now.
type TalkReason string

const (
	TalkPlanLimit  TalkReason = "plan_limit"  // the plan discussion has all its messages
	TalkNoteLimit  TalkReason = "note_limit"  // the task has all the notes an agent can be given
	TalkMergeWaits TalkReason = "merge_waits" // the work is done and its merge waits for a decision: no attempt follows
)

// TalkStand is what the kind of the next message depends on.
type TalkStand struct {
	Task       Task
	MayAsk     bool // a role in the project
	MayWork    bool // may start and steer the agent on this task
	MergeWaits bool
	PlanLeft   int // messages the plan discussion still takes
	NotesLeft  int // notes the task still takes
}

// NextTalk is what the next message does.
func NextTalk(s TalkStand) (TalkKind, TalkReason) {
	switch {
	case !s.MayAsk:
		return TalkNone, ""
	case !s.MayWork:
		return TalkQuestion, ""
	case s.Task.PlanRevision > 0 && (s.Task.State == TaskReady || s.Task.State == TaskAwaitingApproval):
		if s.PlanLeft <= 0 {
			return TalkQuestion, TalkPlanLimit
		}
		return TalkPlan, ""
	case TakesAgentNotes(s.Task):
		if s.MergeWaits {
			return TalkQuestion, TalkMergeWaits
		}
		if s.NotesLeft <= 0 {
			return TalkQuestion, TalkNoteLimit
		}
		return TalkNote, ""
	}
	return TalkQuestion, ""
}

// TalkMoved refuses a message written for another kind than it would have now: nothing of it was stored.
type TalkMoved struct {
	Now     TalkKind
	Because TalkReason
}

func (e *TalkMoved) Error() string {
	return fmt.Sprintf("the task moved on: a message is now %q", string(e.Now))
}
