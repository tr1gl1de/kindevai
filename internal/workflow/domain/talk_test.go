package domain

import "testing"

func TestNextTalk(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state   TaskState
		plan    int
		change  func(*TalkStand)
		kind    TalkKind
		because TalkReason
	}{
		"a new task":                          {state: TaskCreated, kind: TalkQuestion},
		"a plan being made":                   {state: TaskAnalyzing, kind: TalkQuestion},
		"a ready task without a plan":         {state: TaskReady, kind: TalkQuestion},
		"a plan that may change":              {state: TaskReady, plan: 1, kind: TalkPlan},
		"a plan that waits for approval":      {state: TaskAwaitingApproval, plan: 2, kind: TalkPlan},
		"the plan discussion is full":         {state: TaskAwaitingApproval, plan: 2, change: func(s *TalkStand) { s.PlanLeft = 0 }, kind: TalkQuestion, because: TalkPlanLimit},
		"an agent works":                      {state: TaskRunning, plan: 1, kind: TalkNote},
		"checks run":                          {state: TaskVerifying, plan: 1, kind: TalkNote},
		"the task stands still":               {state: TaskBlocked, plan: 1, kind: TalkNote},
		"the notes are full":                  {state: TaskRunning, plan: 1, change: func(s *TalkStand) { s.NotesLeft = 0 }, kind: TalkQuestion, because: TalkNoteLimit},
		"the merge waits: no attempt follows": {state: TaskVerifying, plan: 1, change: func(s *TalkStand) { s.MergeWaits = true }, kind: TalkQuestion, because: TalkMergeWaits},
		"done":                                {state: TaskCompleted, plan: 1, kind: TalkQuestion},
		"failed":                              {state: TaskFailed, plan: 1, kind: TalkQuestion},
		"cancelled":                           {state: TaskCancelled, plan: 1, kind: TalkQuestion},
		"a member while an agent works":       {state: TaskRunning, plan: 1, change: func(s *TalkStand) { s.MayWork = false }, kind: TalkQuestion},
		"a member while the plan may change":  {state: TaskReady, plan: 1, change: func(s *TalkStand) { s.MayWork = false }, kind: TalkQuestion},
		"a reader without a role":             {state: TaskReady, plan: 1, change: func(s *TalkStand) { s.MayAsk, s.MayWork = false, false }, kind: TalkNone},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := TalkStand{Task: Task{State: c.state, PlanRevision: c.plan}, MayAsk: true, MayWork: true, PlanLeft: 1, NotesLeft: 1}
			if c.change != nil {
				c.change(&s)
			}
			if kind, because := NextTalk(s); kind != c.kind || because != c.because {
				t.Fatalf("got %q %q, want %q %q", kind, because, c.kind, c.because)
			}
		})
	}
}
