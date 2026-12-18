package app

import (
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Interrupting an attempt (KIN-532): the Owner sent a message while the AI CLI works. The CLI is not killed in the middle
// of a tool call (a half-run command or a half-written file): the runner waits for the call in flight to have its
// result, then stops the process group like any cancel. The workspace is finished as for every ending (leftover work
// committed to the step's branch), and the attempt is reported cancelled with the reason "interrupted" and the CLI's
// session, so that the Control Plane resumes it with the message.

// safePoint counts the tool calls in flight of a CLI run from its events (observed from the follower's goroutine).
type safePoint struct {
	mu      sync.Mutex
	open    int
	asked   bool
	unknown bool          // the run was adopted after a restart: the calls in flight before it are not known
	reached chan struct{} // closed once asked and no call is in flight
}

func (s *safePoint) observe(e domain.AgentEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch e.Kind {
	case domain.EventToolUse:
		s.open++
	case domain.EventToolResult:
		if s.open > 0 {
			s.open--
		}
	default:
		return
	}
	s.signalLocked()
}

// ask returns a channel that is closed when no tool call is in flight: at once when none is.
func (s *safePoint) ask() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reached == nil {
		s.reached = make(chan struct{})
	}
	s.asked = true
	s.signalLocked()
	return s.reached
}

func (s *safePoint) signalLocked() {
	if !s.asked || s.open > 0 || s.unknown {
		return
	}
	select {
	case <-s.reached:
	default:
		close(s.reached)
	}
}

// DefaultInterruptWait bounds the wait for the safe point: a tool call that runs for long, or whose result never comes
// (a killed command), must not hold an interrupt for ever.
const DefaultInterruptWait = 2 * time.Minute

func (x *Executor) interruptWait() time.Duration {
	if x.InterruptWait > 0 {
		return x.InterruptWait
	}
	return DefaultInterruptWait
}

// Interrupt stops the attempt at its next safe point (see above); an unknown or already ending attempt is ignored. It
// returns at once: the stop follows when the tool call in flight has its result.
func (x *Executor) Interrupt(step string, fence int64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	r, ok := x.runs[key{step, fence}]
	if !ok || r.cancelled != "" || r.interrupting || ended(r) {
		return
	}
	r.interrupting = true
	reached := r.safe.ask()
	life := x.lifetime()
	select {
	case <-reached:
	default: // the owner sees in the attempt's log that the stop waits for the tool call in flight
		x.emitAgent(r, domain.AgentEvent{Kind: "interrupt_pending",
			Text: "waiting for the tool call in flight to finish before stopping (at most " + x.interruptWait().String() + ")"})
	}
	timer := time.NewTimer(x.interruptWait())
	x.wg.Go(func() {
		defer timer.Stop()
		select {
		case <-reached:
		case <-timer.C:
			x.logger().Warn("no safe point before the deadline; interrupting anyway", "step", step, "fence", fence)
		case <-r.done:
			return
		case <-life.Done():
			return
		}
		x.mu.Lock()
		defer x.mu.Unlock()
		if x.closed.Load() || ended(r) || r.cancelled != "" {
			return
		}
		x.logger().Info("interrupting the attempt at a safe point", "step", step, "fence", fence)
		x.terminate(r, protocol.CancelInterrupted)
	})
}
