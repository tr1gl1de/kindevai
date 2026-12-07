// Package recording stores runner terminal recordings (KIN-139, off unless the Control Plane runs with
// --terminal-recording): asciicast v2 files of the session's OUTPUT only — input is never written, so passwords
// typed at a prompt are not kept — under <data>/artifacts/terminal/<runner>/<session>.cast (0600), capped per
// session and removed after the retention. Being under artifacts/, they are part of `ai-platform export`.
package recording

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
)

// Dir is the recordings' directory inside the data directory.
const Dir = "artifacts/terminal"

// Defaults (KB KIN-A-29 §3).
const (
	DefaultMaxBytes  = 32 << 20
	DefaultRetention = 30 * 24 * time.Hour
	Ext              = ".cast"
)

// ErrNotFound: no such recording.
var ErrNotFound = errors.New("recording not found")

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Store writes and serves recordings.
type Store struct {
	Root      string // <data>/artifacts/terminal
	MaxBytes  int64  // per session (default 32 MiB)
	Retention time.Duration
	Now       func() time.Time
	Logger    *slog.Logger
}

var _ app.Recorder = (*Store)(nil)

func (s *Store) max() int64 {
	if s.MaxBytes <= 0 {
		return DefaultMaxBytes
	}
	return s.MaxBytes
}

func (s *Store) path(runnerID, sessionID string) (string, error) {
	if !validID.MatchString(runnerID) || !validID.MatchString(sessionID) {
		return "", ErrNotFound
	}
	return filepath.Join(s.Root, runnerID, sessionID+Ext), nil
}

type header struct {
	Version   int               `json:"version"`
	Width     int               `json:"width"`
	Height    int               `json:"height"`
	Timestamp int64             `json:"timestamp"`
	Env       map[string]string `json:"env"`
}

// Start creates the session's recording.
func (s *Store) Start(runnerID, sessionID string, cols, rows int, at time.Time) (app.Recording, error) {
	p, err := s.path(runnerID, sessionID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, fmt.Errorf("creating the recording directory: %w", err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrNotExist) { // the retention sweep removed the empty directory in between
		if err = os.MkdirAll(filepath.Dir(p), 0o700); err == nil {
			f, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("creating the recording: %w", err)
	}
	b, _ := json.Marshal(header{Version: 2, Width: cols, Height: rows, Timestamp: at.Unix(),
		Env: map[string]string{"TERM": "xterm-256color"}})
	b = append(b, '\n')
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing the recording header: %w", err)
	}
	return &recording{f: f, start: at, size: int64(len(b)), max: s.max(), logger: s.Logger, name: p}, nil
}

type recording struct {
	mu     sync.Mutex
	f      *os.File
	start  time.Time
	size   int64
	max    int64
	carry  []byte // an incomplete UTF-8 sequence at the end of the last chunk
	lastAt time.Time
	full   bool
	logger *slog.Logger
	name   string
}

// Write appends one output event. Past the cap, output is no longer recorded (the session goes on).
func (r *recording) Write(at time.Time, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.full || r.f == nil {
		return
	}
	r.lastAt = at
	data = append(r.carry, data...)
	cut := len(data)
	for i := 1; i <= utf8.UTFMax-1 && i <= len(data); i++ { // keep a split rune for the next chunk
		if utf8.RuneStart(data[len(data)-i]) {
			if !utf8.FullRune(data[len(data)-i:]) {
				cut = len(data) - i
			}
			break
		}
	}
	r.carry = slices.Clone(data[cut:])
	if cut == 0 {
		return
	}
	ev, _ := json.Marshal([]any{float64(at.Sub(r.start).Microseconds()) / 1e6, "o", strings.ToValidUTF8(string(data[:cut]), "�")})
	ev = append(ev, '\n')
	if r.size+int64(len(ev)) > r.max {
		r.full = true
		if r.logger != nil {
			r.logger.Warn("terminal recording reached its size cap; the rest of the session is not recorded", "file", r.name)
		}
		return
	}
	n, err := r.f.Write(ev)
	r.size += int64(n)
	if err != nil {
		r.full = true
		if r.logger != nil {
			r.logger.Error("writing terminal recording", "file", r.name, "err", err)
		}
	}
}

// Close finishes the file (an incomplete trailing UTF-8 sequence is written as U+FFFD).
func (r *recording) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	if len(r.carry) > 0 && !r.full {
		ev, _ := json.Marshal([]any{float64(r.lastAt.Sub(r.start).Microseconds()) / 1e6, "o", "\uFFFD"})
		if r.size+int64(len(ev))+1 <= r.max {
			_, _ = r.f.Write(append(ev, '\n'))
		}
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Info describes a stored recording.
type Info struct {
	Session    string
	Size       int64
	ModifiedAt time.Time
}

// List returns runnerID's recordings, newest first.
func (s *Store) List(runnerID string) ([]Info, error) {
	if !validID.MatchString(runnerID) {
		return nil, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.Root, runnerID))
	if errors.Is(err, fs.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing recordings: %w", err)
	}
	out := []Info{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), Ext)
		if !ok || !e.Type().IsRegular() || !validID.MatchString(id) {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, Info{Session: id, Size: fi.Size(), ModifiedAt: fi.ModTime()})
	}
	slices.SortFunc(out, func(a, b Info) int { return b.ModifiedAt.Compare(a.ModifiedAt) })
	return out, nil
}

// Open opens a recording for download.
func (s *Store) Open(runnerID, sessionID string) (*os.File, error) {
	p, err := s.path(runnerID, sessionID)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, ErrNotFound
	}
	return os.Open(p)
}

// Sweep removes recordings older than the retention and empty runner directories.
func (s *Store) Sweep() error {
	ret := s.Retention
	if ret <= 0 {
		ret = DefaultRetention
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	cutoff := now().Add(-ret)
	runners, err := os.ReadDir(s.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("listing recordings: %w", err)
	}
	var errs []error
	for _, r := range runners {
		if !r.IsDir() {
			continue
		}
		dir := filepath.Join(s.Root, r.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		left := len(files)
		for _, f := range files {
			fi, err := f.Info()
			if err != nil || !strings.HasSuffix(f.Name(), Ext) || !fi.ModTime().Before(cutoff) {
				continue
			}
			if err := os.Remove(filepath.Join(dir, f.Name())); err != nil {
				errs = append(errs, err)
				continue
			}
			left--
		}
		if left == 0 {
			_ = os.Remove(dir)
		}
	}
	return errors.Join(errs...)
}
