//go:build unix

package cliagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"syscall"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
)

// The CLI's thinking (KIN-371) is shown live and kept nowhere. agent-exec cuts it out of the CLI's output before the
// output reaches StdoutFile and hands it to the runner through ThoughtsPipe, a named pipe: what is in it lives in the
// kernel's memory, never on the disk. Nobody reads it, or not fast enough: the thinking is dropped, the CLI never waits.

// ThoughtsPipe is the named pipe in the attempt's state directory.
const ThoughtsPipe = "thoughts.pipe"

const (
	// maxPiece bounds the text of one frame in the pipe; a longer piece is sent in parts.
	maxPiece = 2 << 10
	// maxFrame bounds a frame the runner reads (every byte of a piece escaped).
	maxFrame = 6*maxPiece + 256
)

// makeThoughtsPipe creates the pipe in the attempt's state directory.
func makeThoughtsPipe(dir string) error {
	if err := syscall.Mkfifo(filepath.Join(dir, ThoughtsPipe), 0o600); err != nil && !errors.Is(err, syscall.EEXIST) {
		return fmt.Errorf("creating the pipe for the CLI's thinking: %w", err)
	}
	return nil
}

// openPipe opens the attempt's pipe without waiting for the other end; -1 when that is not possible now.
func openPipe(dir string, flag int) int {
	fd, err := syscall.Open(filepath.Join(dir, ThoughtsPipe), flag|syscall.O_NONBLOCK|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return -1
	}
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFIFO { // never a file
		_ = syscall.Close(fd)
		return -1
	}
	return fd
}

// thoughtsOut is agent-exec's end of the pipe.
type thoughtsOut struct {
	dir  string
	fd   int    // -1: nobody reads
	rest []byte // the part of a frame the pipe did not take yet
	lost bool   // something was dropped: the next frame says so
}

func newThoughtsOut(dir string) *thoughtsOut { return &thoughtsOut{dir: dir, fd: -1} }

func (o *thoughtsOut) send(ps []thoughts.Piece) {
	for _, p := range ps {
		for first := true; first || p.Text != ""; first = false {
			part := p
			part.Text, part.Start, part.Gap = cutText(p.Text, maxPiece), p.Start && first, o.lost
			p.Text = p.Text[len(part.Text):]
			part.More, part.End = p.Whole && p.Text != "", p.End && p.Text == ""
			b, err := json.Marshal(part)
			if o.lost = err != nil || !o.write(append(b, '\n')); o.lost {
				return // dropped with the rest of the line
			}
		}
	}
}

// write puts one frame into the pipe; false when it was dropped.
func (o *thoughtsOut) write(frame []byte) bool {
	if o.fd < 0 {
		if o.fd, o.rest = openPipe(o.dir, syscall.O_WRONLY), nil; o.fd < 0 {
			return false
		}
	}
	if len(o.rest) > 0 && (!o.push(o.rest) || len(o.rest) > 0) {
		return false
	}
	return o.push(frame)
}

// push writes b and remembers the part that did not fit; false when nothing of b was written.
func (o *thoughtsOut) push(b []byte) bool {
	n, err := syscall.Write(o.fd, b)
	switch {
	case n == len(b):
		o.rest = nil
		return true
	case n > 0: // the pipe is full in the middle of a frame: its rest goes first next time
		o.rest = bytes.Clone(b[n:])
		return true
	case err != nil && !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.EINTR):
		o.close() // the runner went away; a new one opens the pipe again
	}
	return false
}

func (o *thoughtsOut) close() {
	if o.fd >= 0 {
		_ = syscall.Close(o.fd)
	}
	o.fd, o.rest = -1, nil
}

// cutText is the start of s, at most n bytes, without splitting a character.
func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 1 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// splitter passes the CLI's output on line by line without its thinking, which goes to send. A line longer than max
// cannot be checked and is replaced by a note.
type splitter struct {
	next   io.Writer
	send   func([]thoughts.Piece)
	max    int
	reader thoughts.Reader
	line   []byte
	long   bool
}

func (s *splitter) Write(p []byte) (int, error) {
	n := len(p)
	var failed error // the first one; the lines after it still go on (KIN-635)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i+1]
		}
		p = p[len(part):]
		if !s.long && len(s.line)+len(part) > s.max {
			s.long, s.line = true, nil
		}
		if !s.long {
			s.line = append(s.line, part...)
		}
		if i >= 0 {
			if err := s.flush(); err != nil && failed == nil {
				failed = err
			}
		}
	}
	if failed != nil {
		return 0, failed
	}
	return n, nil
}

// flush passes the line on; also at the end of the output, for a last line without a newline.
func (s *splitter) flush() error {
	line := s.line
	if s.long {
		line = fmt.Appendf(nil, "[agent-exec: a line longer than %d bytes was left out]\n", s.max)
	}
	s.line, s.long = s.line[:0], false
	if len(line) == 0 {
		return nil
	}
	kept, ps := s.reader.Read(line)
	if len(ps) > 0 && s.send != nil {
		s.send(ps)
	}
	if len(kept) == 0 {
		return nil
	}
	_, err := s.next.Write(kept)
	return err
}

// thoughtsIn is the runner's end of the pipe.
type thoughtsIn struct {
	dir  string
	fd   int
	part []byte // what one read takes
	buf  []byte
	skip bool
}

// read takes what is in the pipe now, never waiting, and passes the pieces to got.
func (t *thoughtsIn) read(got func(thoughts.Piece)) {
	if t.fd < 0 {
		if t.fd = openPipe(t.dir, syscall.O_RDONLY); t.fd < 0 {
			return
		}
	}
	if t.part == nil {
		t.part = make([]byte, 16<<10)
	}
	for range 16 { // at most 256 KiB at a time: the CLI's real output is next
		n, err := syscall.Read(t.fd, t.part)
		if n <= 0 || err != nil {
			return // empty, or no writer yet
		}
		t.frames(t.part[:n], got)
	}
}

func (t *thoughtsIn) frames(b []byte, got func(thoughts.Piece)) {
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		part := b
		if i >= 0 {
			part = b[:i]
		}
		if len(t.buf)+len(part) > maxFrame {
			t.skip, t.buf = true, t.buf[:0]
		}
		if !t.skip {
			t.buf = append(t.buf, part...)
		}
		if i < 0 {
			return
		}
		b = b[i+1:]
		var p thoughts.Piece
		if !t.skip && json.Unmarshal(t.buf, &p) == nil {
			got(p)
		}
		t.buf, t.skip = t.buf[:0], false
	}
}

func (t *thoughtsIn) close() {
	if t.fd >= 0 {
		_ = syscall.Close(t.fd)
	}
	t.fd = -1
}

var _ io.Writer = (*splitter)(nil)
