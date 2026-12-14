package fsstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/sealdir"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// Copies of other repositories for reading (KIN-329): workspaces/.reads/<step>-<fence>/<owner>/<name>, counted by the space
// meter with the workspaces.

var _ app.ReadStore = Store{}

func (s Store) reads() string { return filepath.Join(s.workspaces(), ".reads") }

// ReadsPath implements app.ReadStore.
func (s Store) ReadsPath(step string, fence int64) (string, error) {
	if _, err := s.metaPath(step, fence); err != nil { // validates both
		return "", err
	}
	return filepath.Join(s.reads(), step+"-"+strconv.FormatInt(fence, 10)), nil
}

// RemoveReads implements app.ReadStore.
func (s Store) RemoveReads(step string, fence int64) error {
	dir, err := s.ReadsPath(step, fence)
	if err != nil {
		return err
	}
	return sealdir.Remove(dir)
}

// SealReads implements app.ReadStore.
func (s Store) SealReads(step string, fence int64) error {
	root, err := s.ReadsPath(step, fence)
	if err != nil {
		return err
	}
	owners, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, o := range owners {
		if err := os.Chmod(filepath.Join(root, o.Name()), 0o500); err != nil { //nolint:gosec // G302: a directory, owner-only
			return err
		}
	}
	return os.Chmod(root, 0o500) //nolint:gosec // G302: a directory, owner-only
}

// SweepReads implements app.ReadStore.
func (s Store) SweepReads() error {
	dirs, err := os.ReadDir(s.reads())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range dirs {
		if i := strings.LastIndexByte(d.Name(), '-'); i > 0 {
			if fence, err := strconv.ParseInt(d.Name()[i+1:], 10, 64); err == nil {
				if _, ok, err := s.LoadMeta(d.Name()[:i], fence); ok || err != nil {
					continue // an attempt that still runs, or a record that cannot be read
				}
			}
		}
		errs = append(errs, sealdir.Remove(filepath.Join(s.reads(), d.Name())))
	}
	return errors.Join(errs...)
}
