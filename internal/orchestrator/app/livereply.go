package app

import (
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// KIN-700: the reply of a run is shown while the CLI writes it. The runner sends the output in parts (runner.answer),
// best effort; only the text of "reply" is kept, in memory, while the run is running under that runner and fence. The
// chat's message is the one the run completes with.

// ReplyText is the part of a reply written so far after a position: Next is where to ask on. A From other than the
// position asked for means that the reply began anew: Text then stands for all that was read before. It is the model's
// untrusted text, masked.
type ReplyText struct {
	Text       string
	From, Next int64
}

// liveReply is one run's reply. It holds at most domain.MaxReplyLen bytes and what the mask holds back.
type liveReply struct {
	mu     sync.Mutex
	reader domain.ReplyReader
	mask   *redact.Stream
	text   []byte
	start  int64 // the position of text in all that was shown
	conn   string
	begun  bool // some output arrived, over conn
	// closed: nothing more is shown. Set when the text is full, and where the end of the reply can no longer be told from
	// the actions after it: a mask may have covered the closing quote, a part may have been lost with a connection.
	closed bool
}

// add takes the next part of the output.
func (l *liveReply) add(conn, output string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	if output != "" {
		if l.begun && l.conn != conn {
			l.closed = true
			return
		}
		l.begun, l.conn = true, conn
	}
	if l.mask == nil {
		l.mask = redact.NewStream((*replyWriter)(l), 0)
	}
	for _, p := range l.reader.Write(output) {
		if p.Start {
			_ = l.mask.Flush() // the writer never fails
			if len(l.text) > 0 {
				l.start += int64(len(l.text)) + 1 // no position of the earlier reply is one of this
				l.text = nil
			}
		}
		_, _ = l.mask.Write([]byte(strings.Map(printable, p.Text)))
		if p.End {
			_ = l.mask.Flush()
		}
	}
	_ = l.mask.Pass()
}

func printable(r rune) rune {
	if unicode.IsControl(r) && r != '\n' && r != '\t' {
		return -1
	}
	return r
}

// replyWriter takes the masked text of a liveReply, whose lock is held.
type replyWriter liveReply

func (w *replyWriter) Write(p []byte) (int, error) {
	if w.closed {
		return len(p), nil
	}
	s := string(p)
	if len(w.text) == 0 {
		s = strings.TrimLeftFunc(s, unicode.IsSpace) // as the stored reply
	}
	if i := strings.Index(s, redact.Placeholder); i >= 0 {
		s, w.closed = s[:i+len(redact.Placeholder)], true
	}
	if room := domain.MaxReplyLen - len(w.text); len(s) > room {
		for room > 0 && !utf8.RuneStart(s[room]) {
			room--
		}
		s, w.closed = s[:room], true
	}
	w.text = append(w.text, s...)
	return len(p), nil
}

// after is the reply after the position; nil when there is none yet.
func (l *liveReply) after(pos int64) *ReplyText {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.text) == 0 {
		return nil
	}
	end := l.start + int64(len(l.text))
	if pos < l.start || pos > end || pos < end && !utf8.RuneStart(l.text[pos-l.start]) {
		pos = l.start
	}
	return &ReplyText{Text: string(l.text[pos-l.start:]), From: pos, Next: end}
}

// AddAnswer takes the next part of a run's output while it is written, with the connection it came over; an empty one
// only says that the runner is at it. domain.ErrStaleRun: the runner does not hold the run under this fence.
func (r *Runs) AddAnswer(connection, runnerID, step string, fence int64, text string) error {
	r.mu.Lock()
	_, st, err := r.current(step, runnerID, fence)
	var reply *liveReply
	if err == nil {
		reply = st.reply
	}
	r.mu.Unlock()
	if reply != nil {
		reply.add(connection, text) // not under r.mu; when the run ends meanwhile, nobody reads it
	}
	return err
}
