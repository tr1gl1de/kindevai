package app

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// cacheStore frees a pack's size when it is removed.
type cacheStore struct {
	*readStore
	packs []domain.KeptPack
}

func (s *cacheStore) OpenPack(string, string) (Kept, error)         { return Kept{}, fs.ErrNotExist }
func (s *cacheStore) KeepPack(string, string, string, string) error { return nil }
func (s *cacheStore) ForgetPacks(string, string) error              { return nil }
func (s *cacheStore) KeptPacks() ([]domain.KeptPack, error)         { return slices.Clone(s.packs), nil }
func (s *cacheStore) EmptyTrash() error                             { return nil }
func (s *cacheStore) RemovePack(path string) error {
	i := slices.IndexFunc(s.packs, func(p domain.KeptPack) bool { return p.Path == path })
	s.free += uint64(s.packs[i].Size) //nolint:gosec // G115: not negative
	s.packs = slices.Delete(s.packs, i, i+1)
	return nil
}

func newCacheStore(st *readStore) *cacheStore {
	s := &cacheStore{readStore: st}
	for i, n := range []string{"new", "older", "oldest"} {
		s.packs = append(s.packs, domain.KeptPack{Path: n, Size: 100 << 20, Used: time.Now().Add(-time.Duration(i+1) * time.Hour)})
	}
	return s
}

func (s *cacheStore) left() (out []string) {
	for _, p := range s.packs {
		out = append(out, p.Path)
	}
	return out
}

// KIN-345: what is kept gives way to workspaces and to the copies of the attempt, the longest unused first, and only as much
// as is needed.
func TestKeptPacksGiveWay(t *testing.T) {
	t.Parallel()
	m, _, rst := readManager(exported)
	st := newCacheStore(rst)
	m.Store = st
	if _, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: wanted("acme/web")}); got[0].Err != nil || len(st.packs) != 3 {
		t.Fatalf("there is space: %+v, left %v", got, st.left())
	}
	st.free = m.MinFree - 1
	if _, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 2, Own: "acme/api", Reads: wanted("acme/web")}); got[0].Err != nil || !slices.Equal(st.left(), []string{"new", "older"}) {
		t.Fatalf("a little is missing: %+v, left %v", got, st.left())
	}
	b := &readBudget{free: st.Free, minFree: m.MinFree, room: m.trimPacks}
	st.free = m.MinFree
	if err := b.reserve(50<<20, 1); err != nil || !slices.Equal(st.left(), []string{"new"}) {
		t.Fatalf("a copy needs it: %v, left %v", err, st.left())
	}
	st.free = 0
	if err := b.reserve(50<<20, 1); !errors.Is(err, domain.ErrReadNoSpace) || len(st.packs) != 0 {
		t.Fatalf("never enough: %v, left %v", err, st.left())
	}
	st = newCacheStore(rst)
	m.Store = st
	st.free = m.MinFree - 1
	if _, err := m.Prepare(t.Context(), Request{Step: "s", Fence: 3, Task: "KIN-1", Repository: "acme/api", Base: "dev"}); errors.Is(err, ErrDiskFull) || len(st.packs) != 2 {
		t.Fatalf("a workspace: %v, left %v", err, st.left())
	}
}

// KIN-345: a pack nobody uses goes by itself, also on a runner whose attempts read no other repositories.
func TestOldPacksGoWithoutAnyAttempt(t *testing.T) {
	t.Parallel()
	m, _, rst := readManager(exported)
	st := newCacheStore(rst)
	st.packs[1].Used = time.Now().Add(-domain.MaxKeptAge - time.Hour)
	m.Store = st
	ctx, cancel := context.WithCancel(t.Context())
	tick, done := make(chan time.Time), make(chan struct{})
	go func() { defer close(done); m.TrimReads(ctx, tick) }()
	tick <- time.Now()
	cancel()
	<-done
	if !slices.Equal(st.left(), []string{"new", "oldest"}) {
		t.Fatalf("left %v", st.left())
	}
}
