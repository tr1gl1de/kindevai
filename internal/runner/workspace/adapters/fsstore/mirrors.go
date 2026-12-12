package fsstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Mirror pruning (KIN-168): every path is derived from a validated owner/name under DataDir/repos, symlinks are
// never followed, and a mirror is moved out of the way in one rename before it is deleted, so a crash never leaves
// a half-deleted mirror that git would use.

var _ app.MirrorStore = Store{}

// trashPrefix names mirrors being deleted (an invalid owner: never listed, never a mirror).
const trashPrefix = ".trash-"

func (s Store) repos() string { return filepath.Join(s.DataDir, "repos") }

// Mirrors implements app.MirrorStore.
func (s Store) Mirrors() ([]string, error) {
	owners, err := os.ReadDir(s.repos())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, o := range owners {
		if !o.IsDir() { // DirEntry types come from lstat: a symlink is never a directory here
			continue
		}
		names, err := os.ReadDir(filepath.Join(s.repos(), o.Name()))
		if err != nil {
			continue
		}
		for _, n := range names {
			name, ok := strings.CutSuffix(n.Name(), ".git")
			repo := o.Name() + "/" + name
			if ok && n.IsDir() && domain.ValidRepository(repo) == nil {
				out = append(out, repo)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

// MirrorInUse implements app.MirrorStore: a non-empty workspaces/<owner>/<name> (worktrees, or what is left of
// one) or a workspace record of the repository (in any case spelling) keeps the mirror.
func (s Store) MirrorInUse(owner, name string) (bool, error) {
	if _, _, err := domain.SplitRepository(owner + "/" + name); err != nil {
		return true, err
	}
	dir := filepath.Join(s.workspaces(), owner, name)
	fi, err := os.Lstat(dir)
	switch {
	case err == nil && !fi.IsDir():
		return true, nil // not ours to judge
	case err == nil:
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			return true, err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return true, err
	}
	metas, err := os.ReadDir(filepath.Join(s.workspaces(), ".meta"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	for _, e := range metas {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := secfile.ReadPrivate(filepath.Join(s.workspaces(), ".meta", e.Name()), 1<<20)
		if err != nil {
			return true, err
		}
		var m app.Meta
		if err := json.Unmarshal(b, &m); err != nil || strings.EqualFold(m.Repository, owner+"/"+name) {
			return true, nil // an unreadable record could be this repository's
		}
	}
	return false, nil
}

// RemoveMirror implements app.MirrorStore.
func (s Store) RemoveMirror(owner, name string) (int64, error) {
	if _, _, err := domain.SplitRepository(owner + "/" + name); err != nil {
		return 0, err
	}
	s.sweepTrash()
	ownerDir := filepath.Join(s.repos(), owner)
	if fi, err := os.Lstat(ownerDir); err != nil || !fi.IsDir() {
		return 0, fmt.Errorf("mirror owner %s: not a directory", owner)
	}
	mirror := s.MirrorPath(owner, name)
	if fi, err := os.Lstat(mirror); err != nil || !fi.IsDir() {
		return 0, fmt.Errorf("mirror %s/%s: not a directory", owner, name)
	}
	size := treeSize(mirror)
	trash := filepath.Join(s.repos(), trashPrefix+strconv.FormatInt(time.Now().UnixNano(), 36))
	if err := os.Rename(mirror, trash); err != nil {
		return 0, fmt.Errorf("removing mirror %s/%s: %w", owner, name, err)
	}
	if err := os.RemoveAll(trash); err != nil { // RemoveAll unlinks symlinks, never follows them
		return size, fmt.Errorf("removing mirror %s/%s: %w", owner, name, err)
	}
	_ = os.Remove(ownerDir) // only when empty
	return size, nil
}

// sweepTrash finishes deletions a crash interrupted.
func (s Store) sweepTrash() {
	entries, _ := os.ReadDir(s.repos())
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), trashPrefix) {
			_ = os.RemoveAll(filepath.Join(s.repos(), e.Name()))
		}
	}
}

// treeSize sums the allocated size below root (lstat: symlinks are not followed).
func treeSize(root string) int64 {
	var n int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			n += diskSize(fi)
		}
		return nil
	})
	return n
}

// diskSize is the space an entry takes (allocated blocks), falling back to its size.
func diskSize(fi fs.FileInfo) int64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Blocks > 0 {
		return st.Blocks * 512
	}
	if fi.Mode().IsRegular() {
		return fi.Size()
	}
	return 0
}
