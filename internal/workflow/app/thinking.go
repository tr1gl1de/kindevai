package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// What is known of a running attempt's thinking (KIN-371).
const (
	ThinkingOff     = "off"     // this installation does not show it
	ThinkingEnded   = "ended"   // the attempt is over: nothing was kept
	ThinkingNone    = "none"    // the runner sends none (an older agent, not connected, or not started yet)
	ThinkingWaiting = "waiting" // nothing yet
	ThinkingHidden  = "hidden"  // the model thinks, its CLI does not show what
	ThinkingText    = "text"
)

// LiveThinking is the runners context's window of what the agents of running attempts think: in memory only.
type LiveThinking interface {
	// Thinking returns what is held after the position; ok false when the attempt's runner sends nothing.
	Thinking(stepID string, fence, after int64) (t AttemptThinking, ok bool)
	// Forget deletes it.
	Forget(stepID string, fence int64)
}

// AttemptThinking is the thinking of an attempt after a position. Text begins at From: later than asked when the older
// part is gone. It is the model's untrusted text, masked like the attempt's log.
type AttemptThinking struct {
	State      string
	Text       string
	From, Next int64
	Active     bool // the agent is thinking now
}

// AttemptThinking returns the live thinking of the task's step attempt with fence, for anyone who may see the attempt's
// log (domain.ErrNotFound otherwise). Nothing is recorded.
func (s *Service) AttemptThinking(ctx context.Context, p auth.Principal, taskID, stepID string, fence, after int64) (AttemptThinking, error) {
	running, err := s.attemptRunning(ctx, p, taskID, stepID, fence)
	switch {
	case err != nil:
		return AttemptThinking{}, err
	case s.Thinking == nil:
		return AttemptThinking{State: ThinkingOff}, nil
	case !running:
		s.Thinking.Forget(stepID, fence)
		return AttemptThinking{State: ThinkingEnded}, nil
	}
	t, ok := s.Thinking.Thinking(stepID, fence, after)
	if !ok {
		return AttemptThinking{State: ThinkingNone}, nil
	}
	return t, nil
}
