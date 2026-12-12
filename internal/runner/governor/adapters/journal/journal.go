// Package journal is the governor's local decision log (KIN-215, KB KIN-A-31 §3.6): one JSON line per decision in
// a 0600 file of the agent's data directory, bounded by rotation (MaxEntries in the file, one rotated file kept), so
// the log never grows without limit and stays readable while the Control Plane is away.
package journal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/runner/governor/app"
)

// DefaultMaxEntries bounds the current file (KB KIN-A-31 §3.6: 1000 entries with rotation).
const DefaultMaxEntries = 1000

// File appends entries to Path; Path.1 is the previous file.
type File struct {
	Path       string
	MaxEntries int

	mu      sync.Mutex
	counted bool
	n       int
}

// Append writes one entry (and rotates the file first when it is full).
func (f *File) Append(_ context.Context, e app.Entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("encoding a governor decision: %w", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return fmt.Errorf("creating the decision journal directory: %w", err)
	}
	if !f.counted {
		f.n, f.counted = countLines(f.Path), true
	}
	limit := f.MaxEntries
	if limit <= 0 {
		limit = DefaultMaxEntries
	}
	if f.n >= limit {
		if err := os.Rename(f.Path, f.Path+".1"); err != nil {
			return fmt.Errorf("rotating the decision journal: %w", err)
		}
		f.n = 0
	}
	out, err := os.OpenFile(f.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("opening the decision journal: %w", err)
	}
	_, werr := out.Write(append(b, '\n'))
	if cerr := out.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("writing the decision journal: %w", werr)
	}
	f.n++
	return nil
}

func countLines(path string) int {
	fh, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer fh.Close()
	n := 0
	r := bufio.NewReader(fh)
	buf := make([]byte, 32<<10)
	for {
		k, err := r.Read(buf)
		n += bytes.Count(buf[:k], []byte{'\n'})
		if err != nil {
			return n
		}
	}
}
