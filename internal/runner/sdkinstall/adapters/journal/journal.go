//go:build unix

// Package journal is the runner's record of the SDKs it installed and handed to attempts: one JSON line per use in
// a private file of the data directory, with the SDK, its tools, the version, the official source, the archive's
// SHA-256 and the task. The file is only appended to; when it grows past MaxSize it becomes <file>.1 (the one
// before that is dropped), so the record is bounded and its recent part is always there.
package journal

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// MaxSize is the size at which the journal is rotated: about 12 000 entries.
const MaxSize = 4 << 20

// File is the journal at Path.
type File struct {
	Path string
	mu   sync.Mutex
}

// Record appends the entry.
func (f *File) Record(e domain.Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if st, err := os.Lstat(f.Path); err == nil && st.Size() >= MaxSize {
		if err := os.Rename(f.Path, f.Path+".1"); err != nil {
			return fmt.Errorf("rotating %s: %w", f.Path, err)
		}
	}
	file, err := os.OpenFile(f.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return fmt.Errorf("opening %s: %w", f.Path, err)
	}
	st, err := file.Stat()
	if err == nil {
		err = secfile.CheckPrivate(f.Path, st)
	}
	if err == nil {
		_, err = file.Write(append(line, '\n'))
	}
	return errors.Join(err, file.Close())
}
