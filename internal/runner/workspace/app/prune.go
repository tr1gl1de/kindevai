package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Pruning repository mirrors (KIN-168, KB KIN-A-16): the Owner asks the runner to delete the mirrors of
// repositories its projects no longer use. The Control Plane names only the repositories to keep; what is deleted
// is decided here, from the runner's own disk: mirrors outside the keep set, not referenced by a worktree or
// workspace record, with no preparation or push running, and never one overlapping a --repo-seed checkout.

// MirrorStore is the mirror layout a prune works on (adapters/fsstore).
type MirrorStore interface {
	// Mirrors lists the repositories ("owner/name") that have a mirror; only valid names, never a symlink.
	Mirrors() ([]string, error)
	// MirrorInUse reports whether a worktree or workspace record of the repository exists.
	MirrorInUse(owner, name string) (bool, error)
	// RemoveMirror deletes the repository's mirror and returns the space it took.
	RemoveMirror(owner, name string) (int64, error)
}

// RemovedMirror is a deleted mirror and the space it took.
type RemovedMirror struct {
	Repository string
	Bytes      int64
}

// PruneReport is what a prune deleted; Skipped counts unused mirrors kept because they were in use.
type PruneReport struct {
	Removed []RemovedMirror
	Skipped int
}

// Freed is the space the prune gave back.
func (r PruneReport) Freed() int64 {
	var n int64
	for _, x := range r.Removed {
		n += x.Bytes
	}
	return n
}

// mirrorKey keys a mirror's locks and use count without case: on a case-insensitive filesystem (macOS) two
// spellings of a repository are one directory, so they must share one lock (KIN-168 review).
func mirrorKey(mirror string) string { return strings.ToLower(mirror) }

// use marks the mirror as used by a preparation or push until the returned func runs.
func (m *Manager) use(mirror string) func() {
	mirror = mirrorKey(mirror)
	m.mu.Lock()
	if m.using == nil {
		m.using = map[string]int{}
	}
	m.using[mirror]++
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		if m.using[mirror]--; m.using[mirror] <= 0 {
			delete(m.using, mirror)
		}
		m.mu.Unlock()
	}
}

func tryAcquire(sem chan struct{}) (release func(), ok bool) {
	select {
	case sem <- struct{}{}:
		return func() { <-sem }, true
	default:
		return nil, false
	}
}

// PruneMirrors deletes the mirrors of repositories outside keep (matched without case, like GitHub names; invalid
// entries match nothing) that nothing uses. seeds are the --repo-seed paths: a mirror inside one, or holding one,
// is never deleted.
func (m *Manager) PruneMirrors(ctx context.Context, keep, seeds []string) (PruneReport, error) {
	ms, ok := m.Store.(MirrorStore)
	if !ok {
		return PruneReport{}, fmt.Errorf("this workspace store cannot prune mirrors")
	}
	kept := map[string]bool{}
	for _, r := range keep {
		if domain.ValidRepository(r) == nil {
			kept[strings.ToLower(r)] = true
		}
	}
	repos, err := ms.Mirrors()
	if err != nil {
		return PruneReport{}, fmt.Errorf("listing mirrors: %w", err)
	}
	var rep PruneReport
	for _, repo := range repos {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		owner, name, err := domain.SplitRepository(repo)
		if err != nil || kept[strings.ToLower(repo)] {
			continue
		}
		freed, removed := m.pruneOne(ms, owner, name, seeds)
		if !removed {
			rep.Skipped++
			continue
		}
		rep.Removed = append(rep.Removed, RemovedMirror{Repository: repo, Bytes: freed})
	}
	return rep, nil
}

// pruneOne deletes one unused mirror under both of its locks; a mirror that is busy, referenced, overlaps a seed
// or cannot be deleted is kept.
func (m *Manager) pruneOne(ms MirrorStore, owner, name string, seeds []string) (int64, bool) {
	mirror := m.Store.MirrorPath(owner, name)
	for _, s := range seeds {
		if within(mirror, s) || within(s, mirror) {
			return 0, false
		}
	}
	releaseFetch, ok := tryAcquire(m.mirrorSem(&m.fetches, mirror))
	if !ok {
		return 0, false
	}
	defer releaseFetch()
	releaseWorktree, ok := tryAcquire(m.mirrorSem(&m.worktrees, mirror))
	if !ok {
		return 0, false
	}
	defer releaseWorktree()
	m.mu.Lock()
	busy := m.using[mirrorKey(mirror)] > 0
	m.mu.Unlock()
	if busy {
		return 0, false
	}
	if inUse, err := ms.MirrorInUse(owner, name); err != nil || inUse {
		return 0, false
	}
	freed, err := ms.RemoveMirror(owner, name)
	if err != nil {
		return 0, false
	}
	return freed, true
}

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
