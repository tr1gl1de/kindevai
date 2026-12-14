// Package sealdir makes a directory tree read-only and deletes such trees again (KIN-329).
package sealdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ErrSpecial: the tree holds something that is neither a directory nor a regular file.
var ErrSpecial = errors.New("not a file or directory")

// Seal takes the write and execute permission off everything below root (and group and others out), root included. A tree
// with a link, device, socket or pipe in it is refused.
func Seal(root string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("sealing: %w", err)
	}
	defer func() { _ = r.Close() }()
	var dirs []string
	err = fs.WalkDir(r.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			dirs = append(dirs, p)
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s: %w", p, ErrSpecial)
		}
		return r.Chmod(p, 0o400)
	})
	if err != nil {
		return fmt.Errorf("sealing: %w", err)
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		if err := r.Chmod(dirs[i], 0o500); err != nil { //nolint:gosec // G302: a directory needs the x bit; owner-only
			return fmt.Errorf("sealing: %w", err)
		}
	}
	return nil
}

// Remove deletes dir, sealed or not; a missing one is fine. Links in it are removed, never followed out of dir's parent.
func Remove(dir string) error {
	root, err := os.OpenRoot(filepath.Dir(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return RemoveIn(root, filepath.Base(dir))
}

// RemoveIn is Remove for name below root, out of which no link leads.
func RemoveIn(root *os.Root, name string) error {
	_ = fs.WalkDir(root.FS(), name, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = root.Chmod(p, 0o700) //nolint:gosec // G302: a directory, owner-only
		}
		return nil
	})
	return root.RemoveAll(name)
}
