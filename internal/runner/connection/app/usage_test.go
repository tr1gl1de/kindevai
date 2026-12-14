package app

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type beatSender struct {
	mu   sync.Mutex
	got  []protocol.Heartbeat
	next chan struct{}
}

func (s *beatSender) Send(_ context.Context, typ string, p any) error {
	if typ == protocol.TypeHeartbeat {
		s.mu.Lock()
		s.got = append(s.got, p.(protocol.Heartbeat))
		s.mu.Unlock()
		select {
		case s.next <- struct{}{}:
		default:
		}
	}
	return nil
}

func (s *beatSender) beats() []protocol.Heartbeat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]protocol.Heartbeat(nil), s.got...)
}

// TestHeartbeatCarriesUsageWhenItChanged (KIN-141): the CLI usage rides on the link's first heartbeat and then only
// when its version changed.
func TestHeartbeatCarriesUsageWhenItChanged(t *testing.T) {
	t.Parallel()
	var version atomic.Uint64
	version.Store(1)
	usage := func() ([]protocol.UsageSnapshot, uint64) {
		return []protocol.UsageSnapshot{{CLI: "codex", Source: "rollout"}}, version.Load()
	}
	r := &Reporter{Probe: &fakeProbe{}, HeartbeatEvery: time.Millisecond, StorageEvery: time.Hour, Usage: usage}
	s := &beatSender{next: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- r.Report(ctx, s) }()
	wait := func(n int) {
		deadline := time.Now().Add(10 * time.Second)
		for len(s.beats()) < n {
			if time.Now().After(deadline) {
				t.Fatalf("only %d heartbeats", len(s.beats()))
			}
			<-s.next
		}
	}
	wait(3)
	version.Store(2)
	n := len(s.beats())
	wait(n + 3)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	with := 0
	for _, b := range s.beats() {
		if len(b.Usage) > 0 {
			with++
		}
	}
	if b := s.beats(); len(b[0].Usage) != 1 || with != 2 {
		t.Fatalf("heartbeats with usage: %d of %d (first %+v)", with, len(b), b[0])
	}
}
