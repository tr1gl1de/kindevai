package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// webhookConcurrency is how many webhook bodies are read at once (memory bound: MaxWebhookBytes each); further
// deliveries wait for a slot, at most webhookSlotWait (GitHub gives up after 10 s and does not redeliver by itself).
// webhookPerClient leaves a slot free of any one client (an IPv6 /64 is one, as for the rate limit): the signature is only checked once the body is read, so an
// unauthenticated client stalling its bodies must not be able to take them all (KIN-635).
const (
	webhookConcurrency = 4
	webhookPerClient   = webhookConcurrency - 1
	webhookSlotWait    = 5 * time.Second
)

// webhookSlots counts the slots held, in total and by client; the zero value is ready.
type webhookSlots struct {
	mu       sync.Mutex
	total    int
	byClient map[string]int
	freed    chan struct{} // closed and replaced on every release
}

// acquire waits until the client at addr may hold a slot, or ctx ends.
func (s *webhookSlots) acquire(ctx context.Context, addr string) (release func(), ok bool) {
	client := ratelimit.BucketKey(addr)
	for {
		s.mu.Lock()
		if s.byClient == nil {
			s.byClient, s.freed = map[string]int{}, make(chan struct{})
		}
		if s.total < webhookConcurrency && s.byClient[client] < webhookPerClient {
			s.total++
			s.byClient[client]++
			s.mu.Unlock()
			return func() { s.release(client) }, true
		}
		freed := s.freed
		s.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
			return nil, false
		}
	}
}

func (s *webhookSlots) release(client string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.byClient[client]--; s.byClient[client] == 0 {
		delete(s.byClient, client)
	}
	close(s.freed)
	s.freed = make(chan struct{})
}
