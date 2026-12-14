// Package attachfs stores plan chat attachments (KIN-123) as files under the Control Plane's data directory:
// <data>/artifacts/attachments/<task>/<id>. The artifacts tree is what `ai-platform export` archives with the
// database, so attachments travel with a backup. Uploads are streamed (never held in memory) to <id>.part and
// renamed once complete; files are 0600 in 0700 directories and opened without following symlinks.
package attachfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// Dir is the attachments' directory below the data directory (inside the backup's artifacts tree).
const Dir = "artifacts/attachments"

// partSuffix marks an upload in progress.
const partSuffix = ".part"

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// Store is the attachments' directory.
type Store struct{ Root string }

var _ app.AttachmentFiles = Store{}

func (s Store) path(taskID, name string) (string, error) {
	id := strings.TrimSuffix(name, partSuffix)
	if !idRe.MatchString(taskID) || !idRe.MatchString(id) {
		return "", fmt.Errorf("attachment %q/%q: invalid id", taskID, name)
	}
	return filepath.Join(s.Root, taskID, name), nil
}

// Write streams r into the new attachment (taskID, id), at most max bytes: app.ErrFileTooLarge beyond (nothing is
// kept). It returns the size and the hex SHA-256.
func (s Store) Write(ctx context.Context, taskID, id string, r io.Reader, max int64) (int64, string, error) {
	if strings.HasSuffix(id, partSuffix) {
		return 0, "", fmt.Errorf("attachment %q: invalid id", id)
	}
	final, err := s.path(taskID, id)
	if err != nil {
		return 0, "", err
	}
	part := final + partSuffix
	f, err := create(part)
	if err != nil {
		return 0, "", fmt.Errorf("creating the attachment: %w", err)
	}
	if _, err := os.Lstat(final); err == nil {
		_ = f.Close()
		_ = os.Remove(part)
		return 0, "", fmt.Errorf("attachment %s exists", id)
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(part)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(ctxReader{ctx, r}, max+1))
	switch {
	case err != nil:
		return 0, "", fmt.Errorf("receiving the attachment: %w", err)
	case n > max:
		return 0, "", app.ErrFileTooLarge
	}
	if err := f.Sync(); err != nil {
		return 0, "", fmt.Errorf("writing the attachment: %w", err)
	}
	if err := f.Close(); err != nil {
		return 0, "", fmt.Errorf("writing the attachment: %w", err)
	}
	if err := os.Rename(part, final); err != nil {
		return 0, "", fmt.Errorf("storing the attachment: %w", err)
	}
	ok = true
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// createAttempts bounds how often create makes a directory that Remove keeps taking away.
const createAttempts = 100

// create makes the new part file and its directory. Remove deletes a directory it left empty, possibly between the
// two steps: then both are made again (the part file keeps the directory from then on).
func create(part string) (*os.File, error) {
	var err error
	for range createAttempts {
		if err = os.MkdirAll(filepath.Dir(part), 0o700); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		var f *os.File
		f, err = os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // G304: a validated id below Root
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nil, err
}

// ctxReader stops a copy once ctx ends.
type ctxReader struct {
	ctx context.Context //nolint:containedctx // bounds one copy
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Open opens a stored attachment for reading.
func (s Store) Open(taskID, id string) (app.AttachmentReader, error) {
	if strings.HasSuffix(id, partSuffix) {
		return nil, fmt.Errorf("attachment %q: invalid id", id)
	}
	p, err := s.path(taskID, id)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // G304: a validated id below Root
	if err != nil {
		return nil, fmt.Errorf("opening attachment %s: %w", id, err)
	}
	return f, nil
}

// Remove deletes a stored file (an attachment or a part file; missing: nothing happens) and its task's directory
// once empty.
func (s Store) Remove(taskID, name string) error {
	p, err := s.path(taskID, name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing attachment %s: %w", name, err)
	}
	_ = os.Remove(filepath.Dir(p)) // only succeeds when empty
	return nil
}

// Walk calls fn for every stored file (attachments and part files) in name order with its modification time.
// Anything that is not a task directory holding regular files with valid names is skipped.
func (s Store) Walk(fn func(taskID, name string, mod time.Time) error) error {
	tasks, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the attachments: %w", err)
	}
	for _, td := range tasks {
		if !td.IsDir() || !idRe.MatchString(td.Name()) {
			continue
		}
		files, err := os.ReadDir(filepath.Join(s.Root, td.Name()))
		if err != nil {
			return fmt.Errorf("reading the attachments of %s: %w", td.Name(), err)
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
		for _, f := range files {
			if !f.Type().IsRegular() || !idRe.MatchString(strings.TrimSuffix(f.Name(), partSuffix)) {
				continue
			}
			fi, err := f.Info()
			if err != nil {
				continue // removed meanwhile
			}
			if err := fn(td.Name(), f.Name(), fi.ModTime()); err != nil {
				return err
			}
		}
	}
	return nil
}
