package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Bounds of the live thinking (KIN-371) and of a chat turn's answer while it is written (KIN-420): at most
// MaxThoughtWindows × (MaxThoughtWindow + MaxAnswerWindow) bytes of memory.
const (
	MaxThoughtWindow  = 32 << 10
	MaxAnswerWindow   = 32 << 10
	MaxThoughtWindows = 64
	// thoughtsActive: the agent counts as thinking this long after its last thought.
	thoughtsActive = 8 * time.Second
)

// ErrNotTheAttempt: the runner does not hold the attempt whose thinking it sent.
var ErrNotTheAttempt = errors.New("the runner does not hold this attempt")

// LiveThoughts keeps the last part of every running attempt's thinking in memory, so that a page opened later shows it.
// It is written nowhere else: no database, file, log, audit or message. A window goes when its attempt ends (End, Forget) or
// when its runner was silent for protocol.ThinkingTTLSeconds.
type LiveThoughts struct {
	// Check reports an error unless the runner holds the attempt now (Executions.CheckAttempt).
	Check func(ctx context.Context, runnerID, step string, fence int64) error
	Now   func() time.Time // default time.Now
	TTL   time.Duration    // default protocol.ThinkingTTLSeconds

	mu      sync.Mutex
	windows map[thoughtKey]*thoughtWindow
	ends    int // counts Forget and End: an attempt that ended while Add checked it gets no new window
}

type thoughtKey struct {
	step  string
	fence int64
}

type thoughtWindow struct {
	runnerID string
	thinking textWindow
	answer   textWindow // KIN-420: a chat turn's answer
	hidden   bool
	thought  time.Time // the last thought, shown or hidden
	checked  time.Time
	heard    time.Time
	expire   *time.Timer
}

// ThoughtView is what a window holds after a position: Text starts at From (later than asked when the older part is
// gone) and Next is where to ask on.
type ThoughtView struct {
	Text       string
	From, Next int64
	Any        bool // some thinking arrived, also if its text is gone by now
	Hidden     bool // the model thought without showing it
	Active     bool
}

func (l *LiveThoughts) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *LiveThoughts) ttl() time.Duration {
	if l.TTL > 0 {
		return l.TTL
	}
	return protocol.ThinkingTTLSeconds * time.Second
}

// Add takes a validated message of the runner.
func (l *LiveThoughts) Add(ctx context.Context, runnerID string, m protocol.Thinking) error {
	k, now := thoughtKey{m.Step, m.Fence}, l.now()
	l.mu.Lock()
	w, ends := l.windows[k], l.ends
	fresh := w != nil && w.runnerID == runnerID && now.Sub(w.checked) < protocol.ThinkingKeepaliveSeconds*time.Second
	l.mu.Unlock()
	if !fresh { // also now and then later: an attempt taken away from the runner is shown no further
		if err := l.Check(ctx, runnerID, m.Step, m.Fence); err != nil {
			l.End(runnerID, m.Step, m.Fence) // taken away from the runner: what it sent before goes too
			return errors.Join(ErrNotTheAttempt, err)
		}
	}
	text := cleanThought(m.Text)
	l.mu.Lock()
	defer l.mu.Unlock()
	w = l.windows[k]
	if w == nil && (fresh || l.ends != ends) { // it, or another one, ended meanwhile: the next message is checked again
		return ErrNotTheAttempt
	}
	if w == nil || w.runnerID != runnerID {
		l.drop(k)
		w = l.open(k, runnerID)
	}
	if !fresh {
		w.checked = now
	}
	w.heard = now
	w.expire.Reset(l.ttl())
	if m.Hidden || text != "" {
		w.hidden, w.thought = w.hidden || m.Hidden, now
	}
	w.thinking.add(text, MaxThoughtWindow, protocol.MaxThinkingText)
	w.answer.add(cleanThought(m.Answer), MaxAnswerWindow, protocol.MaxAnswerText)
	return nil
}

// open makes a window; the one not heard of for the longest gives way when there are too many.
func (l *LiveThoughts) open(k thoughtKey, runnerID string) *thoughtWindow {
	if l.windows == nil {
		l.windows = map[thoughtKey]*thoughtWindow{}
	}
	if len(l.windows) >= MaxThoughtWindows {
		var oldest thoughtKey
		var at time.Time
		for o, w := range l.windows {
			if at.IsZero() || w.heard.Before(at) {
				oldest, at = o, w.heard
			}
		}
		l.drop(oldest)
	}
	w := &thoughtWindow{runnerID: runnerID}
	w.expire = time.AfterFunc(l.ttl(), func() { l.expired(k, w) })
	l.windows[k] = w
	return w
}

func (l *LiveThoughts) expired(k thoughtKey, w *thoughtWindow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.windows[k] == w && l.now().Sub(w.heard) >= l.ttl() { // else a message came while the timer fired
		l.drop(k)
	}
}

func (l *LiveThoughts) drop(k thoughtKey) {
	if w := l.windows[k]; w != nil {
		w.expire.Stop()
		delete(l.windows, k)
	}
}

// Forget deletes the attempt's thinking.
func (l *LiveThoughts) Forget(step string, fence int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ends++
	l.drop(thoughtKey{step, fence})
}

// End deletes the thinking of an attempt whose runner reported its end.
func (l *LiveThoughts) End(runnerID, step string, fence int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ends++
	if w := l.windows[thoughtKey{step, fence}]; w != nil && w.runnerID == runnerID {
		l.drop(thoughtKey{step, fence})
	}
}

// View is the attempt's thinking after the position; ok false when its runner sends none.
func (l *LiveThoughts) View(step string, fence, after int64) (ThoughtView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.windows[thoughtKey{step, fence}]
	if w == nil {
		return ThoughtView{}, false
	}
	text, from, next := w.thinking.after(after)
	return ThoughtView{Text: text, From: from, Next: next, Any: next > 0, Hidden: w.hidden,
		Active: !w.thought.IsZero() && l.now().Sub(w.thought) < thoughtsActive}, true
}

// AnswerView is what a window holds of a chat turn's answer after a position (KIN-420): Text starts at From (later than
// asked when the older part is gone) and Next is where to ask on.
type AnswerView struct {
	Text       string
	From, Next int64
}

// Answer is the chat turn's answer, as it is written, after the position; ok false when its runner sends nothing.
func (l *LiveThoughts) Answer(step string, fence, after int64) (AnswerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w := l.windows[thoughtKey{step, fence}]
	if w == nil {
		return AnswerView{}, false
	}
	text, from, next := w.answer.after(after)
	return AnswerView{Text: text, From: from, Next: next}, true
}

// textWindow is the last part of a text that arrives in pieces.
type textWindow struct {
	text []byte
	end  int64 // the position after text in all the text received
}

func (w *textWindow) add(text string, size, piece int) {
	if w.end == 0 {
		text = strings.TrimLeft(text, "\n")
	}
	w.text = append(w.text, text...)
	w.end += int64(len(text))
	if over := len(w.text) - size; over > 0 {
		for over < len(w.text) && !utf8.RuneStart(w.text[over]) {
			over++
		}
		w.text = append(make([]byte, 0, size+piece), w.text[over:]...)
	}
}

// after is the text after the position: from where it starts and where the next one will.
func (w *textWindow) after(after int64) (text string, from, next int64) {
	start := w.end - int64(len(w.text))
	from = after
	if from < start || from > w.end { // gone by now, or a position of before a restart
		from = start
	}
	rest := w.text[from-start:]
	for len(rest) > 0 && !utf8.RuneStart(rest[0]) { // a position the caller made up
		rest, from = rest[1:], from+1
	}
	return string(rest), from, w.end
}

// cleanThought masks secrets like the attempt's output (KIN-77, a second pass after the runner's) and leaves out control
// characters.
func cleanThought(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, redact.Lines(s))
}
