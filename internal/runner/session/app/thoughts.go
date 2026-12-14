package app

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

const (
	// maxPendingThoughts is how much of an attempt's thinking waits for the link; the oldest is dropped beyond it.
	maxPendingThoughts = 16 << 10
	// maxThoughtsTake bounds the messages of one Take.
	maxThoughtsTake = 4
	// thoughtsGap stands where thinking was dropped.
	thoughtsGap = "\n[…]\n"
)

// Thoughts holds what the running attempts' CLIs think until it is sent (KIN-371): in memory only, a few KiB per
// attempt, gone with the attempt. Nothing here is ever logged.
type Thoughts struct {
	Now func() time.Time // default time.Now

	on   atomic.Bool
	mu   sync.Mutex
	runs map[key]*thoughtsRun
	next []key // the order of the next Take: each attempt gets its turn
}

// thoughtsRun is one attempt's thinking on its way out.
type thoughtsRun struct {
	mask *redact.Stream // masks like the attempt's output (KIN-77), then writes to buf

	mu     sync.Mutex
	begun  bool
	buf    []byte
	hidden bool
	ended  bool
	sentAt time.Time // zero: to be announced
}

// Want says whether the Control Plane takes thinking: only then the CLIs are asked for it.
func (t *Thoughts) Want(on bool) { t.on.Store(on) }

// Wanted: see Want. A nil receiver wants nothing.
func (t *Thoughts) Wanted() bool { return t != nil && t.on.Load() }

// begin starts holding the attempt's thinking; known are the secret values masked in it.
func (t *Thoughts) begin(k key, known []string) func(thoughts.Piece) {
	r := &thoughtsRun{}
	r.mask = redact.NewStream(r, outputIdle, known...)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.runs == nil {
		t.runs = map[key]*thoughtsRun{}
	}
	if _, ok := t.runs[k]; !ok {
		t.next = append(t.next, k)
	}
	t.runs[k] = r
	return r.add
}

// end drops the attempt's thinking, also what was not sent.
func (t *Thoughts) end(k key) {
	if t == nil {
		return
	}
	t.mu.Lock()
	r := t.runs[k]
	delete(t.runs, k)
	for i, n := range t.next {
		if n == k {
			t.next = append(t.next[:i:i], t.next[i+1:]...)
			break
		}
	}
	t.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		r.buf, r.ended = nil, true
		r.mu.Unlock()
	}
}

func (r *thoughtsRun) add(p thoughts.Piece) {
	r.mu.Lock()
	r.hidden = r.hidden || p.Hidden
	begun := r.begun
	r.begun = begun || p.Text != ""
	r.mu.Unlock()
	if p.Text == "" {
		return
	}
	if p.Start && begun {
		p.Text = "\n\n" + p.Text
	}
	_, _ = r.mask.Write([]byte(p.Text)) // the next writer never fails
}

// Write takes the masked text.
func (r *thoughtsRun) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ended {
		return len(p), nil
	}
	r.buf = append(r.buf, p...)
	if over := len(r.buf) - maxPendingThoughts; over > 0 {
		over += len(thoughtsGap)
		for over < len(r.buf) && !utf8.RuneStart(r.buf[over]) {
			over++
		}
		r.buf = append([]byte(thoughtsGap), r.buf[min(over, len(r.buf)):]...)
	}
	return len(p), nil
}

// Announce makes the next Take name every attempt again: a new link's Control Plane may not know them.
func (t *Thoughts) Announce() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.runs {
		r.mu.Lock()
		r.sentAt = time.Time{}
		r.mu.Unlock()
	}
}

// Take returns the next messages to send, a bounded number of bounded ones, and forgets them.
func (t *Thoughts) Take() []protocol.Thinking {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []protocol.Thinking
	for range len(t.next) {
		if len(out) == maxThoughtsTake {
			break
		}
		k := t.next[0]
		t.next = append(t.next[1:len(t.next):len(t.next)], k)
		if m, ok := t.runs[k].take(now()); ok {
			m.Step, m.Fence = k.step, k.fence
			out = append(out, m)
		}
	}
	return out
}

func (r *thoughtsRun) take(now time.Time) (protocol.Thinking, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	quiet := !r.sentAt.IsZero() && now.Sub(r.sentAt) < protocol.ThinkingKeepaliveSeconds*time.Second
	if len(r.buf) == 0 && !r.hidden && quiet {
		return protocol.Thinking{}, false
	}
	n := cutThoughts(r.buf)
	m := protocol.Thinking{Text: strings.ToValidUTF8(string(r.buf[:n]), "?"), Hidden: r.hidden}
	r.buf, r.hidden, r.sentAt = append([]byte(nil), r.buf[n:]...), false, now
	return m, true
}

// cutThoughts is how much of b one message takes: cut after a line, else after a word, else between characters (the
// Control Plane masks every message on its own).
func cutThoughts(b []byte) int {
	if len(b) <= protocol.MaxThinkingText {
		return len(b)
	}
	head := string(b[:protocol.MaxThinkingText])
	if i := strings.LastIndexByte(head, '\n'); i > 0 {
		return i + 1
	}
	if i := strings.LastIndexAny(head, " \t"); i > 0 {
		return i + 1
	}
	n := protocol.MaxThinkingText
	for n > 1 && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
}
