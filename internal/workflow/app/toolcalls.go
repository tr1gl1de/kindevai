package app

import (
	"context"
	"sync"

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

// toolCalls are the calls of the attempt (step, fence); nil when there is no log or no call. A finished attempt's
// (running false) are kept in ToolCache: its events never change, so a polled thread does not read them again.
func (s *Service) toolCalls(ctx context.Context, stepID string, fence int64, running bool) (*domain.ToolCalls, error) {
	if s.Tools == nil || fence < 1 {
		return nil, nil
	}
	key := toolKey{stepID, fence}
	if !running {
		if c, ok := s.ToolCache.get(key); ok {
			return c, nil
		}
	}
	// One more than is used: only then is it known that older events exist.
	evs, err := s.Tools.AttemptTools(ctx, stepID, fence, domain.MaxToolEventsRead+1)
	if err != nil {
		return nil, err
	}
	more := len(evs) > domain.MaxToolEventsRead
	if more {
		evs = evs[len(evs)-domain.MaxToolEventsRead:]
	}
	c := domain.PairToolCalls(evs, running)
	c.Earlier = c.Earlier || more
	var out *domain.ToolCalls
	if len(c.Calls) > 0 {
		out = &c
	}
	if !running {
		s.ToolCache.put(key, out)
	}
	return out, nil
}

// Bounds of ToolCache.
const (
	maxToolCacheEntries = 512
	maxToolCacheBytes   = 4 << 20
)

type toolKey struct {
	step  string
	fence int64
}

// ToolCache keeps the tool calls of finished attempts in memory (KIN-497): at most maxToolCacheEntries attempts and
// maxToolCacheBytes of text, the oldest going first. "No calls" is kept too. Nil: nothing is kept.
type ToolCache struct {
	mu    sync.Mutex
	calls map[toolKey]*domain.ToolCalls
	order []toolKey
	sizes map[toolKey]int
	bytes int
}

func (c *ToolCache) get(k toolKey) (*domain.ToolCalls, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.calls[k]
	return v, ok
}

func (c *ToolCache) put(k toolKey, v *domain.ToolCalls) {
	if c == nil {
		return
	}
	size := len(k.step) + 16
	if v != nil {
		for _, x := range v.Calls {
			size += len(x.ID) + len(x.Tool) + len(x.Summary) + len(x.Input) + len(x.Output) + 64
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.calls == nil {
		c.calls, c.sizes = map[toolKey]*domain.ToolCalls{}, map[toolKey]int{}
	}
	if _, ok := c.calls[k]; ok {
		return
	}
	c.calls[k], c.sizes[k] = v, size
	c.order = append(c.order, k)
	c.bytes += size
	for len(c.order) > 1 && (len(c.order) > maxToolCacheEntries || c.bytes > maxToolCacheBytes) {
		old := c.order[0]
		c.order = c.order[1:]
		c.bytes -= c.sizes[old]
		delete(c.calls, old)
		delete(c.sizes, old)
	}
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
