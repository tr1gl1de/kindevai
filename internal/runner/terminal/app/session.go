package app

import (
	"context"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/terminal/domain"
)

// session is one open terminal.
type session struct {
	h        *Handler
	id, user string
	grant    protocol.TerminalGrant
	conn     connapp.Conn
	shell    Shell
	opened   time.Time
	deadline time.Time
	base     context.Context // the link handler's context without its cancellation: sends terminal.exit
	ctx      context.Context // ends with the session
	cancel   context.CancelFunc
	acked    chan struct{} // an ACK moved the window
	in       chan []byte
	stop     chan string

	mu           sync.Mutex
	lastInput    time.Time
	sent, acks   int64
	bytesIn      int64
	droppedInput int
	stopOnce     sync.Once
}

func (s *session) touch() {
	s.mu.Lock()
	s.lastInput = s.h.Now()
	s.mu.Unlock()
}

func (s *session) input(b []byte) {
	s.mu.Lock()
	s.lastInput = s.h.Now()
	s.bytesIn += int64(len(b))
	s.mu.Unlock()
	select {
	case s.in <- b:
	default: // the shell does not read its input; never block the link's read loop
		s.mu.Lock()
		s.droppedInput++
		s.mu.Unlock()
	}
}

// over reports whether a limit ends the session now. The clock is read under the same lock as the last input: read
// after it, a check held up in between would compare a newer clock with an older input and call a busy session idle.
func (s *session) over() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.h.Limits.End(s.h.Now(), s.lastInput, s.deadline)
}

func (s *session) ack(off int64) {
	s.mu.Lock()
	ok := off > s.acks && off <= s.sent
	if ok {
		s.acks = off
	}
	s.mu.Unlock()
	if ok {
		select {
		case s.acked <- struct{}{}:
		default:
		}
	}
}

// end asks the session to finish with reason (the first reason wins).
func (s *session) end(reason string) {
	s.stopOnce.Do(func() { s.stop <- reason })
}

func (s *session) run() {
	defer s.h.wg.Done()
	waited := make(chan struct{})
	code := -1
	go func() { code = s.shell.Wait(); close(waited) }()
	pumped := make(chan struct{})
	go s.pump(pumped)
	go s.write()
	tick := time.NewTicker(s.h.Tick)
	defer tick.Stop()
	var reason string
loop:
	for {
		select {
		case <-waited:
			reason = protocol.TerminalExited
			break loop
		case reason = <-s.stop:
			break loop
		case <-tick.C:
			if r, ok := s.over(); ok {
				reason = r
				break loop
			}
		}
	}
	if reason != protocol.TerminalExited { // SIGHUP, then SIGKILL after the grace period
		_ = s.shell.Hangup()
		t := time.NewTimer(s.h.Limits.Grace)
		select {
		case <-waited:
		case <-t.C:
			_ = s.shell.Kill()
			<-waited
		}
		t.Stop()
	}
	_ = s.shell.Kill() // whatever the shell left behind in its session (background jobs)
	if reason == protocol.TerminalExited {
		t := time.NewTimer(s.h.Drain) // the shell's last output, while the window allows
		select {
		case <-pumped:
		case <-t.C:
		}
		t.Stop()
	} else {
		code = -1
	}
	s.cancel()
	_ = s.shell.Close()
	<-pumped
	s.h.mu.Lock()
	delete(s.h.sessions, s.id)
	s.h.mu.Unlock()
	s.mu.Lock()
	in, out, dropped := s.bytesIn, s.sent, s.droppedInput
	s.mu.Unlock()
	s.h.Logger.Info("terminal session closed", "session", s.id, "user", s.user, "reason", reason, "code", code,
		"duration", s.h.Now().Sub(s.opened).Round(time.Second), "bytes_in", in, "bytes_out", out,
		"dropped_input", dropped)
	if reason != protocol.TerminalLinkLost {
		ctx, cancel := context.WithTimeout(s.base, 10*time.Second)
		exit(ctx, s.conn, s.id, reason, code)
		cancel()
	}
}

// write feeds queued input to the shell until the session ends.
func (s *session) write() {
	for {
		select {
		case <-s.ctx.Done():
			return
		case b := <-s.in:
			if _, err := s.shell.Write(b); err != nil {
				return
			}
		}
	}
}

// pump sends the shell's output, keeping at most protocol.TerminalWindow bytes unacknowledged: without ACKs it
// stops reading, so the shell blocks on its PTY and the link stays free for attempt events.
func (s *session) pump(done chan<- struct{}) {
	defer close(done)
	buf := make([]byte, protocol.TerminalChunk)
	bucket := &domain.Bucket{Rate: s.h.Rate, Burst: protocol.TerminalWindow}
	for {
		s.mu.Lock()
		free := protocol.TerminalWindow - int(s.sent-s.acks)
		s.mu.Unlock()
		if free <= 0 {
			select {
			case <-s.acked:
				continue
			case <-s.ctx.Done():
				return
			}
		}
		n, err := s.shell.Read(buf[:min(len(buf), free)])
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			s.mu.Lock()
			off := s.sent
			s.sent += int64(n)
			s.mu.Unlock()
			if s.conn.Send(s.ctx, protocol.TypeTerminalOutput, protocol.TerminalOutput{Session: s.id, Offset: off,
				Data: data}) != nil {
				s.end(protocol.TerminalLinkLost) // output can no longer reach the Owner: do not leave a blind shell
				return
			}
			if d := bucket.Take(int64(n), time.Now()); d > 0 {
				t := time.NewTimer(d)
				select {
				case <-t.C:
				case <-s.ctx.Done():
					t.Stop()
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}
