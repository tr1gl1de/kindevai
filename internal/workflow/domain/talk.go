package domain

import (
	"fmt"
	"maps"
)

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
	// TalkInterrupt stops the running attempts at a safe point; the agent goes on with the message (KIN-532). It is stored
	// as a note.
	TalkInterrupt TalkKind = "interrupt"
)

// Valid reports a kind a message can have.
func (k TalkKind) Valid() bool {
	return k == TalkQuestion || k == TalkNote || k == TalkPlan || k == TalkInterrupt
}

// TalkReason says why a message cannot be of a kind now.
type TalkReason string

const (
	TalkPlanLimit  TalkReason = "plan_limit"  // the plan discussion has all its messages
	TalkNoteLimit  TalkReason = "note_limit"  // the task has all the notes an agent can be given
	TalkMergeWaits TalkReason = "merge_waits" // the work is done and its merge waits for a decision: no attempt follows
	TalkNoRight    TalkReason = "no_right"    // the person may ask, not steer the agent on this task
	TalkNoPlan     TalkReason = "no_plan"     // there is no plan yet
	TalkOver       TalkReason = "over"        // the task has ended: no agent works on it any more
	TalkNothing    TalkReason = "nothing"     // no attempt that an interrupt would stop runs at this moment
)

// TalkMode is one thing a message could be now: Because "" when it may, else why not (KIN-422).
type TalkMode struct {
	Kind    TalkKind
	Because TalkReason
}

// TalkStand is what the kind of the next message depends on.
type TalkStand struct {
	Task       Task
	MayAsk     bool // a role in the project
	MayWork    bool // may start and steer the agent on this task
	MergeWaits bool
	PlanLeft   int  // messages the plan discussion still takes
	NotesLeft  int  // notes the task still takes
	Stoppable  bool // an interrupt would stop an attempt now
}

// TalkModes are the kinds the person can choose from where the task stands (KIN-422), a question first: it changes
// nothing and is open to everyone who may write. Empty for a reader who may not. The person's choice never widens
// anything: a mode with a reason is refused, whoever asks for it.
func TalkModes(s TalkStand) []TalkMode {
	if !s.MayAsk {
		return nil
	}
	out := []TalkMode{{Kind: TalkQuestion}}
	add := func(k TalkKind, why TalkReason) {
		if !s.MayWork {
			why = TalkNoRight
		}
		out = append(out, TalkMode{Kind: k, Because: why})
	}
	switch {
	case s.Task.PlanRevision > 0 && (s.Task.State == TaskReady || s.Task.State == TaskAwaitingApproval):
		add(TalkPlan, when(s.PlanLeft <= 0, TalkPlanLimit))
	case TakesAgentNotes(s.Task):
		why := when(s.NotesLeft <= 0, TalkNoteLimit)
		if s.MergeWaits {
			why = TalkMergeWaits
		}
		add(TalkNote, why)
		if why == "" {
			why = when(!s.Stoppable, TalkNothing)
		}
		add(TalkInterrupt, why)
	case s.Task.State == TaskCompleted || s.Task.State == TaskFailed || s.Task.State == TaskCancelled:
		add(TalkNote, TalkOver)
	default:
		add(TalkPlan, TalkNoPlan)
	}
	return out
}

func when(is bool, why TalkReason) TalkReason {
	if is {
		return why
	}
	return ""
}

// NextTalk is what the next message does unless the person chooses otherwise: what steers the work where that is possible,
// else a question. An interrupt is always the person's own choice.
func NextTalk(s TalkStand) (TalkKind, TalkReason) {
	modes := TalkModes(s)
	if len(modes) == 0 {
		return TalkNone, ""
	}
	if len(modes) > 1 {
		steer := modes[1]
		if steer.Because == "" {
			return steer.Kind, ""
		}
		if s.MayWork && steer.Because != TalkOver && steer.Because != TalkNoPlan {
			return TalkQuestion, steer.Because
		}
	}
	return TalkQuestion, ""
}

// TalkMoved refuses a message written for a kind it cannot have now: nothing of it was stored. Now is what it would be.
// An interrupt whose confirmed attempts are not the ones it would stop now has Now = TalkInterrupt and those in Stops.
type TalkMoved struct {
	Now     TalkKind
	Because TalkReason
	Stops   []TalkStop
}

// TalkStop is a step whose attempt an interrupt stops; the fence tells the attempt.
type TalkStop struct {
	StepID string
	Title  string // untrusted
	Fence  int64
}

// SameStops reports whether what a person confirmed is what would stop now: the same attempts, in any order (their
// titles do not count).
func SameStops(confirmed, now []TalkStop) bool {
	type attempt struct {
		step  string
		fence int64
	}
	set := func(stops []TalkStop) map[attempt]bool {
		out := map[attempt]bool{}
		for _, s := range stops {
			out[attempt{s.StepID, s.Fence}] = true
		}
		return out
	}
	return maps.Equal(set(confirmed), set(now))
}

func (e *TalkMoved) Error() string {
	return fmt.Sprintf("the task moved on: a message is now %q", string(e.Now))
}
