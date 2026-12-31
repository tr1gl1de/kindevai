// Package filestest is an in-memory store of the chats' files for tests: it stands in for the installation's file intake
// and file store (cmd/ai-platform wires the real ones over the workflow's attachment rules).
package filestest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// Store keeps files in memory. Quota 0 means no bound.
type Store struct {
	Lim   domain.AttachmentLimits
	Quota int64
	Now   func() time.Time

	mu    sync.Mutex
	files map[string]file // "session/name"
}

type file struct {
	body []byte
	mod  time.Time
}

var (
	_ app.FileStore  = (*Store)(nil)
	_ app.FileIntake = (*Store)(nil)
)

// New returns an empty store with the limits.
func New(lim domain.AttachmentLimits) *Store {
	return &Store{Lim: lim, Now: time.Now, files: map[string]file{}}
}

// Limits are the store's.
func (s *Store) Limits() domain.AttachmentLimits { return s.Lim }

// Put stores a file as it is, last changed at mod (an orphan, a part file).
func (s *Store) Put(sessionID, name string, body []byte, mod time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[sessionID+"/"+name] = file{body, mod}
}

// Names lists what is stored, as "session/name", sorted.
func (s *Store) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.files))
	for k := range s.files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Store) used() int64 {
	var n int64
	for _, f := range s.files {
		n += int64(len(f.body))
	}
	return n
}

// Receive stores body. The type is told from the bytes alone: a PNG, a PDF, or text that is valid UTF-8 without NUL.
func (s *Store) Receive(_ context.Context, _, sessionID, id, name string, body io.Reader) (app.StoredFile, func(), error) {
	b, err := io.ReadAll(io.LimitReader(body, s.Lim.MaxFileBytes+1))
	if err != nil {
		return app.StoredFile{}, nil, err
	}
	out := app.StoredFile{Name: displayName(name), Size: int64(len(b))}
	switch {
	case len(b) == 0:
		return app.StoredFile{}, nil, &domain.AttachmentError{Code: domain.AttachmentEmpty}
	case int64(len(b)) > s.Lim.MaxFileBytes:
		return app.StoredFile{}, nil, &domain.AttachmentError{Code: domain.AttachmentFileTooLarge, Limit: s.Lim.MaxFileBytes}
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		out.ContentType, out.Kind = "image/png", "image"
	case bytes.HasPrefix(b, []byte("%PDF-")):
		out.ContentType, out.Kind = "application/pdf", "document"
	case utf8.Valid(b) && bytes.IndexByte(b, 0) < 0:
		out.ContentType, out.Kind = "text/plain; charset=utf-8", "text"
	default:
		return app.StoredFile{}, nil, &domain.AttachmentError{Code: domain.AttachmentUnsupported}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Quota > 0 && s.used()+int64(len(b)) > s.Quota {
		return app.StoredFile{}, nil, &domain.AttachmentError{Code: domain.AttachmentQuotaExceeded, Limit: s.Quota}
	}
	sum := sha256.Sum256(b)
	out.SHA256 = hex.EncodeToString(sum[:])
	s.files[sessionID+"/"+id] = file{b, s.Now()}
	return out, func() {}, nil
}

// displayName keeps the last path element, as the real intake does.
func displayName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	if raw = strings.TrimSpace(raw); raw == "" || raw == "." || raw == ".." {
		return "file"
	}
	return raw
}

// Open reads a stored file.
func (s *Store) Open(sessionID, id string) (io.ReadSeekCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.files[sessionID+"/"+id]
	if !ok {
		return nil, fmt.Errorf("file %s/%s: not stored", sessionID, id)
	}
	return nopCloser{bytes.NewReader(f.body)}, nil
}

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

// Remove deletes a file; a missing one is no error.
func (s *Store) Remove(sessionID, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, sessionID+"/"+name)
	return nil
}

// Walk visits every file in name order.
func (s *Store) Walk(fn func(sessionID, name string, mod time.Time) error) error {
	for _, k := range s.Names() {
		s.mu.Lock()
		f, ok := s.files[k]
		s.mu.Unlock()
		if !ok {
			continue
		}
		dir, name, _ := strings.Cut(k, "/")
		if err := fn(dir, name, f.mod); err != nil {
			return err
		}
	}
	return nil
}
