//go:build unix

package cliagent

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// Purging a finished task's sessions (KIN-239). Only the store below SessionStore.Root is ever touched: the sessions
// a person (or an attempt without the strict sandbox) keeps in ~/.claude and ~/.codex are not the runner's.

// trashDir holds purged stores until they are removed. A project's directory never has this name (storeName).
const trashDir = ".trash"

// openStore opens the store's root, so that no path below leaves it; nil when there is no store. A symlink in its
// place is refused, like in Prepare.
func (s *SessionStore) openStore() (*os.Root, error) {
	fi, err := os.Lstat(s.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("session store: %w", err)
	}
	if !fi.IsDir() {
		return nil, errors.New("session store: its root is not a directory of its own")
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return nil, fmt.Errorf("session store: %w", err)
	}
	return root, nil
}

// realDir reports whether name below root is a directory; anything else there (a symlink) is an error.
func realDir(root *os.Root, name string) (bool, error) {
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("session store: %w", err)
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("session store: %s is not a directory", name)
	}
	return true, nil
}

// Detach takes the sessions of task of project (all its CLIs) out of use at once; EmptyTrash then removes them. It
// reports whether there were any. The caller makes sure that no attempt of the task uses the store now.
func (s *SessionStore) Detach(project, task string) (bool, error) {
	if project == "" || task == "" {
		return false, errors.New("session store: no project or task")
	}
	root, err := s.openStore()
	if root == nil {
		return false, err
	}
	defer func() { _ = root.Close() }()
	dir := storeName(project)
	for _, p := range []string{dir, filepath.Join(dir, storeName(task))} {
		if ok, err := realDir(root, p); !ok {
			return false, err
		}
		dir = p
	}
	if err := root.Mkdir(trashDir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return false, fmt.Errorf("session store: %w", err)
	}
	if _, err := realDir(root, trashDir); err != nil {
		return false, err
	}
	if err := root.Rename(dir, filepath.Join(trashDir, rand.Text())); err != nil {
		return false, fmt.Errorf("session store: %w", err)
	}
	return true, nil
}

// EmptyTrash removes the detached stores for good.
func (s *SessionStore) EmptyTrash() error {
	root, err := s.openStore()
	if root == nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if ok, err := realDir(root, trashDir); !ok {
		return err
	}
	entries, err := fs.ReadDir(root.FS(), trashDir)
	if err != nil {
		return fmt.Errorf("session store: %w", err)
	}
	var failed []error
	for _, e := range entries {
		name := path.Join(trashDir, e.Name())
		// An agent may have made a directory read-only. Symlinks are not followed.
		_ = fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = root.Chmod(p, 0o700)
			}
			return nil
		})
		if err := root.RemoveAll(name); err != nil { // never follows a symlink
			failed = append(failed, fmt.Errorf("session store: %w", err))
		}
	}
	return errors.Join(failed...)
}
