package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-497: the chats show the agent's tool calls of a turn as an IDE's agent panel does. They are read from the
// attempt's durable execution.agent events, which the attempt log keeps anyway (masked at ingest and again when read,
// gone with the log's retention): no second copy is written, a read is bounded by domain.MaxToolEventsRead per turn
// and MaxToolTurns turns per thread.

// ToolLog is the runners context's record of an attempt's tool calls and results.
type ToolLog interface {
	// AttemptTools returns the attempt's newest limit tool events, in the order the runner sent them.
	AttemptTools(ctx context.Context, stepID string, fence int64, limit int) ([]domain.ToolEvent, error)
}

// MaxToolTurns is how many of a thread's newest answers carry their tool calls.
const MaxToolTurns = 10

// toolCalls are the calls of the attempt (step, fence); nil when there is no log or no call.
func (s *Service) toolCalls(ctx context.Context, stepID string, fence int64, running bool) (*domain.ToolCalls, error) {
	if s.Tools == nil || fence < 1 {
		return nil, nil
	}
	evs, err := s.Tools.AttemptTools(ctx, stepID, fence, domain.MaxToolEventsRead)
	if err != nil {
		return nil, err
	}
	c := domain.PairToolCalls(evs, running)
	if len(evs) >= domain.MaxToolEventsRead {
		c.Earlier = true // older events were not read
	}
	if len(c.Calls) == 0 {
		return nil, nil
	}
	return &c, nil
}

// AttemptTools returns the tool calls of the task's step attempt with fence, for anyone who may see the attempt's log
// (domain.ErrNotFound otherwise): the task talk shows what the agent does now. Nothing is recorded.
func (s *Service) AttemptTools(ctx context.Context, p auth.Principal, taskID, stepID string, fence int64) (domain.ToolCalls, error) {
	running, err := s.attemptRunning(ctx, p, taskID, stepID, fence)
	if err != nil {
		return domain.ToolCalls{}, err
	}
	c, err := s.toolCalls(ctx, stepID, fence, running)
	if err != nil || c == nil {
		return domain.ToolCalls{}, err
	}
	return *c, nil
}
