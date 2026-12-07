package app

import (
	"context"
	"slices"
	"testing"
	"time"
)

func pruneManager(mirrors map[string]int64) (*Manager, *fakeGit, *fakeStore) {
	m, g, st, _ := newManager()
	st.mirrors = mirrors
	st.inUse = map[string]bool{}
	return m, g, st
}

// KIN-168: only mirrors outside the keep set are deleted; the keep set matches case-insensitively.
func TestPruneMirrorsDeletesOnlyMirrorsOutsideTheKeepSet(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/api": 100, "acme/old": 300, "other/gone": 50})
	rep, err := m.PruneMirrors(t.Context(), []string{"ACME/Api", "not a repo", "../x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(st.removed)
	if !slices.Equal(st.removed, []string{"acme/old", "other/gone"}) {
		t.Fatalf("removed %v", st.removed)
	}
	if rep.Freed() != 350 || len(rep.Removed) != 2 || rep.Skipped != 0 {
		t.Fatalf("report %+v", rep)
	}
}

func TestPruneMirrorsKeepsMirrorsInUse(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/worktree": 1, "acme/free": 2})
	st.inUse["acme/worktree"] = true // a worktree or workspace record still references it
	rep, err := m.PruneMirrors(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.removed, []string{"acme/free"}) || rep.Skipped != 1 {
		t.Fatalf("removed %v, report %+v", st.removed, rep)
	}
}

func TestPruneMirrorsNeverTouchesASeedCheckout(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/api": 1, "acme/web": 2, "acme/lib": 3})
	// A seed configured inside a mirror, or a mirror inside a seed: both stay.
	rep, err := m.PruneMirrors(t.Context(), nil, []string{"/r/acme/api.git", "/r/acme", "/elsewhere/web"})
	if err != nil {
		t.Fatal(err)
	}
	if len(st.removed) != 0 || rep.Skipped != 3 {
		t.Fatalf("removed %v, report %+v", st.removed, rep)
	}
	m, _, st = pruneManager(map[string]int64{"acme/api": 1, "acme/web": 2})
	if _, err := m.PruneMirrors(t.Context(), nil, []string{"/r/acme/api.git/seed", "/home/me/web"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.removed, []string{"acme/web"}) {
		t.Fatalf("removed %v", st.removed)
	}
}

// A preparation of the repository that is running (or waiting for a slot) keeps its mirror; one that starts while
// the prune deletes it waits for the deletion and fetches a fresh mirror.
func TestPruneMirrorsSkipsAMirrorWithAPreparationInFlight(t *testing.T) {
	t.Parallel()
	m, g, st := pruneManager(map[string]int64{"acme/api": 1})
	g.gate, g.started = make(chan struct{}), make(chan string, 1)
	done := make(chan error, 1)
	go func() { _, err := m.Prepare(context.Background(), req()); done <- err }()
	select {
	case <-g.started:
	case <-time.After(5 * time.Second):
		t.Fatal("fetch did not start")
	}
	rep, err := m.PruneMirrors(t.Context(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.removed) != 0 || rep.Skipped != 1 {
		t.Fatalf("removed %v, report %+v", st.removed, rep)
	}
	close(g.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Review: on a case-insensitive filesystem two spellings are one mirror, so a push with one spelling keeps the
// mirror the prune lists under the other.
func TestPruneMirrorsSharesLocksAcrossSpellings(t *testing.T) {
	t.Parallel()
	m, _, st := pruneManager(map[string]int64{"acme/api": 1})
	done := m.use(m.Store.MirrorPath("Acme", "Api"))
	rep, err := m.PruneMirrors(t.Context(), nil, nil)
	done()
	if err != nil || len(st.removed) != 0 || rep.Skipped != 1 {
		t.Fatalf("removed %v, report %+v, %v", st.removed, rep, err)
	}
}
