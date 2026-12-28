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

	on        atomic.Bool
	answersOn atomic.Bool // KIN-420
	mu        sync.Mutex
	runs      map[key]*thoughtsRun
	next      []key // the order of the next Take: each attempt gets its turn
	answers   []key // the same for TakeAnswers: the chat turns
}

// maxWholeThought bounds a thought that arrives in parts and is masked as one.
const maxWholeThought = 64 << 10

// thoughtsRun is one attempt's thinking on its way out. It is masked like the attempt's output (KIN-77) before it waits
// here, always in whole lines: no piece, pause or other thought in between can cut a secret in two.
type thoughtsRun struct {
	known []string
	// The follower's goroutine only: the thought being written, masked line by line, and one that arrives in parts.
	mask  *redact.Stream
	whole []byte
	skip  bool // the rest of a whole thought that lost a part or is too long
	// KIN-420: a chat turn's answer while it is written, masked on its own like the output (nil: not a chat turn).
	answer *answerOut

	mu     sync.Mutex
	begun  bool
	buf    []byte
	hidden bool
	ended  bool
	sentAt time.Time // zero: to be announced
}

// answerOut is a chat turn's answer on its way out (KIN-420): masked like the attempt's output (a partial line is
// passed on after a pause, except a word or a key still being written), bounded like the thinking.
type answerOut struct {
	run    *thoughtsRun
	mask   *redact.Stream
	whole  []byte // the follower's goroutine only
	skip   bool
	begun  bool // under run.mu
	buf    []byte
	sentAt time.Time // zero: to be announced
	now    func() time.Time
	passed time.Time // the follower's goroutine only: when the line being written was last passed on
}

// Want says whether the Control Plane takes thinking: only then the CLIs are asked for it.
func (t *Thoughts) Want(on bool) { t.on.Store(on) }

// Wanted: see Want. A nil receiver wants nothing.
func (t *Thoughts) Wanted() bool { return t != nil && t.on.Load() }

// WantAnswers says whether the Control Plane takes chat answers while they are written (KIN-420, GrantAnswer): only
// then the CLIs of chat turns are asked to print them in pieces.
func (t *Thoughts) WantAnswers(on bool) { t.answersOn.Store(on) }

// AnswersWanted: see WantAnswers. A nil receiver wants nothing.
func (t *Thoughts) AnswersWanted() bool { return t != nil && t.answersOn.Load() }

// begin starts holding the attempt's thinking; known are the secret values masked in it.
func (t *Thoughts) begin(k key, known []string) func(thoughts.Piece) {
	return t.start(k, known, false)
}

// beginChat is begin for a chat turn: its answer is held too, while it is written (KIN-420).
func (t *Thoughts) beginChat(k key, known []string) func(thoughts.Piece) {
	return t.start(k, known, true)
}

func (t *Thoughts) start(k key, known []string, answer bool) func(thoughts.Piece) {
	r := &thoughtsRun{known: known}
	r.mask = redact.NewStream(r, 0, known...) // 0: a line waits for its end, however long the model pauses
	if answer {
		r.answer = &answerOut{run: r, now: t.Now}
		if r.answer.now == nil {
			r.answer.now = time.Now
		}
		r.answer.mask = redact.NewStream(r.answer, answerIdle, known...)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.runs == nil {
		t.runs = map[key]*thoughtsRun{}
	}
	if _, ok := t.runs[k]; !ok {
		t.next = append(t.next, k)
		if answer {
			t.answers = append(t.answers, k)
		}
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
	t.next = without(t.next, k)
	t.answers = without(t.answers, k)
	t.mu.Unlock()
	if r != nil {
		r.mu.Lock()
		r.buf, r.ended = nil, true
		if r.answer != nil {
			r.answer.buf = nil
		}
		r.mu.Unlock()
		if r.answer != nil {
			_ = r.answer.mask.Flush() // stops its timer; the text goes nowhere now
		}
	}
}

func without(ks []key, k key) []key {
	for i, n := range ks {
		if n == k {
			return append(ks[:i:i], ks[i+1:]...)
		}
	}
	return ks
}

func (r *thoughtsRun) add(p thoughts.Piece) {
	if p.Answer {
		if r.answer != nil { // another attempt's answer text is not shown
			r.answer.add(p)
		}
		return
	}
	if p.Hidden {
		r.mu.Lock()
		r.hidden = true
		r.mu.Unlock()
	}
	if p.Gap {
		r.skip, r.whole = len(r.whole) > 0, nil
		_ = r.mask.Flush()
		_, _ = r.Write([]byte(thoughtsGap))
	}
	if p.Whole {
		r.addWhole(p)
		return
	}
	if p.Start {
		_ = r.mask.Flush()
		r.paragraph()
	}
	_, _ = r.mask.Write([]byte(p.Text)) // the next writer never fails
	if p.End {
		_ = r.mask.Flush()
	}
}

// addWhole masks a complete thought by itself: it may come while another one is being written.
func (r *thoughtsRun) addWhole(p thoughts.Piece) {
	if r.skip = r.skip || len(r.whole)+len(p.Text) > maxWholeThought; !r.skip {
		r.whole = append(r.whole, p.Text...)
	}
	if p.More {
		return
	}
	text := redact.Lines(string(r.whole), r.known...)
	if r.skip {
		text = thoughtsGap
	}
	r.whole, r.skip = nil, false
	r.paragraph()
	_, _ = r.Write([]byte(text + "\n"))
}

// paragraph sets a new thought apart from the one before.
func (r *thoughtsRun) paragraph() {
	r.mu.Lock()
	begun := r.begun
	r.begun = true
	r.mu.Unlock()
	if begun {
		_, _ = r.Write([]byte("\n\n"))
	}
}

// Write takes the masked text.
func (r *thoughtsRun) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.ended {
		r.buf = bound(append(r.buf, p...))
	}
	return len(p), nil
}

// answerIdle is how long a partial line of the answer waits for its end before it is shown anyway (as the output's).
const answerIdle = time.Second

func (a *answerOut) add(p thoughts.Piece) {
	if p.Gap {
		a.skip, a.whole = len(a.whole) > 0, nil
		_ = a.mask.Flush()
		_, _ = a.Write([]byte(thoughtsGap))
	}
	if p.Whole {
		if a.skip = a.skip || len(a.whole)+len(p.Text) > maxWholeThought; !a.skip {
			a.whole = append(a.whole, p.Text...)
		}
		if p.More {
			return
		}
		text := redact.Lines(string(a.whole), a.run.known...)
		if a.skip {
			text = thoughtsGap
		}
		a.whole, a.skip = nil, false
		_ = a.mask.Flush()
		a.paragraph()
		_, _ = a.Write([]byte(text))
		return
	}
	if p.Start {
		_ = a.mask.Flush()
		a.paragraph()
	}
	_, _ = a.mask.Write([]byte(p.Text))
	// KIN-700: a line that is written for long shows as it grows; the orchestrator's answer is JSON, all in one line.
	switch now := a.now(); {
	case p.Start || a.passed.IsZero():
		a.passed = now
	case now.Sub(a.passed) >= answerIdle:
		a.passed = now
		_ = a.mask.Pass()
	}
	if p.End {
		_ = a.mask.Flush()
	}
}

// paragraph sets a new block of the answer apart from the one before.
func (a *answerOut) paragraph() {
	a.run.mu.Lock()
	begun := a.begun
	a.begun = true
	a.run.mu.Unlock()
	if begun {
		_, _ = a.Write([]byte("\n\n"))
	}
}

// Write takes the masked answer text.
func (a *answerOut) Write(p []byte) (int, error) {
	a.run.mu.Lock()
	defer a.run.mu.Unlock()
	if !a.run.ended {
		a.buf = bound(append(a.buf, p...))
	}
	return len(p), nil
}

// bound keeps the newest maxPendingThoughts bytes of b, marking the gap.
func bound(b []byte) []byte {
	over := len(b) - maxPendingThoughts
	if over <= 0 {
		return b
	}
	over += len(thoughtsGap)
	for over < len(b) && !utf8.RuneStart(b[over]) {
		over++
	}
	return append([]byte(thoughtsGap), b[min(over, len(b)):]...)
}

// Announce makes the next Take name every attempt again: a new link's Control Plane may not know them.
func (t *Thoughts) Announce() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.runs {
		r.mu.Lock()
		r.sentAt = time.Time{}
		if r.answer != nil {
			r.answer.sentAt = time.Time{}
		}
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
	if len(r.buf) == 0 && !r.hidden && quiet(r.sentAt, now) {
		return protocol.Thinking{}, false
	}
	m := protocol.Thinking{Hidden: r.hidden}
	m.Text, r.buf = takeText(r.buf, protocol.MaxThinkingText)
	r.hidden, r.sentAt = false, now
	return m, true
}

// quiet: a message was sent within the keepalive.
func quiet(sentAt, now time.Time) bool {
	return !sentAt.IsZero() && now.Sub(sentAt) < protocol.ThinkingKeepaliveSeconds*time.Second
}

// TakeAnswers returns the next parts of the chat turns' answers to send (KIN-420), a bounded number of bounded ones,
// and forgets them. A turn with nothing new is named at its start and every keepalive.
func (t *Thoughts) TakeAnswers() []protocol.Answer {
	now := time.Now
	if t.Now != nil {
		now = t.Now
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []protocol.Answer
	for range len(t.answers) {
		if len(out) == maxThoughtsTake {
			break
		}
		k := t.answers[0]
		t.answers = append(t.answers[1:len(t.answers):len(t.answers)], k)
		if m, ok := t.runs[k].takeAnswer(now()); ok {
			m.Step, m.Fence = k.step, k.fence
			out = append(out, m)
		}
	}
	return out
}

func (r *thoughtsRun) takeAnswer(now time.Time) (protocol.Answer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.answer
	if a == nil || len(a.buf) == 0 && quiet(a.sentAt, now) {
		return protocol.Answer{}, false
	}
	var m protocol.Answer
	m.Text, a.buf = takeText(a.buf, protocol.MaxAnswerText)
	a.sentAt = now
	return m, true
}

// takeText cuts the next message's text off b.
func takeText(b []byte, limit int) (string, []byte) {
	n := cutThoughts(b, limit)
	return strings.ToValidUTF8(string(b[:n]), "?"), append([]byte(nil), b[n:]...)
}

// cutThoughts is how much of b one message takes: cut after a line, else after a word, else between characters (the
// Control Plane masks every message on its own).
func cutThoughts(b []byte, limit int) int {
	if len(b) <= limit {
		return len(b)
	}
	head := string(b[:limit])
	if i := strings.LastIndexByte(head, '\n'); i > 0 {
		return i + 1
	}
	if i := strings.LastIndexAny(head, " \t"); i > 0 {
		return i + 1
	}
	n := limit
	for n > 1 && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
}
