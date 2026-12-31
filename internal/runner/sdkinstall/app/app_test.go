package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

var linux = domain.Platform{OS: "linux", Arch: "amd64"}

func ver(major, minor, patch int) protocol.Version {
	return protocol.Version{Major: major, Minor: minor, Patch: patch}
}

// fakeSource publishes versions and counts what it is asked.
type fakeSource struct {
	mu        sync.Mutex
	published []domain.Published
	err       error
	asked     int
	downloads []domain.Release
}

func (s *fakeSource) Published(context.Context, string, domain.Platform) ([]domain.Published, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked++
	return s.published, s.err
}

func (s *fakeSource) Download(_ context.Context, rel domain.Release, w io.Writer, progress func(int)) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.downloads = append(s.downloads, rel)
	_, _ = w.Write([]byte("archive"))
	progress(100)
	return strings.Repeat("cd", 32), nil
}

// fakeStore is an SDK directory in memory.
type fakeStore struct {
	mu        sync.Mutex
	installed map[domain.Release]domain.Installed
	removed   []domain.Release
	steps     []string
	failAt    string
}

func (s *fakeStore) Installed(sdk string, _ domain.Platform) []domain.Installed {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Installed
	for rel, in := range s.installed {
		if rel.SDK == sdk {
			out = append(out, in)
		}
	}
	slices.SortFunc(out, func(a, b domain.Installed) int { return b.Release.Version.Compare(a.Release.Version) })
	return out
}

func (s *fakeStore) Lookup(rel domain.Release) (domain.Installed, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.installed[rel]
	if !ok {
		return domain.Installed{}, errors.New("not installed")
	}
	return in, nil
}

func (s *fakeStore) BinDir(rel domain.Release) string { return "/data/sdks/" + rel.BinRel() }

func (s *fakeStore) Touch(rel domain.Release, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	in := s.installed[rel]
	in.UsedAt = at
	s.installed[rel] = in
	return nil
}

func (s *fakeStore) Remove(rel domain.Release) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.installed, rel)
	s.removed = append(s.removed, rel)
	return nil
}

func (s *fakeStore) Begin(context.Context) (Staging, error) { return &fakeStaging{s: s}, nil }

type fakeStaging struct{ s *fakeStore }

func (st *fakeStaging) step(name string) error {
	st.s.mu.Lock()
	defer st.s.mu.Unlock()
	st.s.steps = append(st.s.steps, name)
	if st.s.failAt == name {
		return domain.Fail(domain.ErrPackage, "broken at %s", name)
	}
	return nil
}

func (st *fakeStaging) Write(b []byte) (int, error)                  { return len(b), nil }
func (st *fakeStaging) Unpack(context.Context, domain.Release) error { return st.step("unpack") }
func (st *fakeStaging) Check(context.Context, domain.Release) error  { return st.step("check") }
func (st *fakeStaging) Close()                                       { _ = st.step("close") }
func (st *fakeStaging) Activate(rel domain.Release, sum string, at time.Time) (domain.Installed, error) {
	if err := st.step("activate"); err != nil {
		return domain.Installed{}, err
	}
	in := domain.Installed{Release: rel, SHA256: sum, InstalledAt: at, UsedAt: at}
	st.s.mu.Lock()
	defer st.s.mu.Unlock()
	st.s.installed[rel] = in
	return in, nil
}

type fakeJournal struct {
	mu      sync.Mutex
	entries []domain.Entry
}

func (j *fakeJournal) Record(e domain.Entry) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = append(j.entries, e)
	return nil
}

type fixture struct {
	inst    *Installer
	src     *fakeSource
	store   *fakeStore
	journal *fakeJournal
	files   domain.Files
	now     time.Time
}

func newFixture() *fixture {
	f := &fixture{
		src:     &fakeSource{published: []domain.Published{{Version: ver(1, 27, 4), Stable: true}, {Version: ver(1, 27, 5), Stable: true}}},
		store:   &fakeStore{installed: map[domain.Release]domain.Installed{}},
		journal: &fakeJournal{},
		now:     time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC),
	}
	f.inst = &Installer{
		Source:   func() (Source, error) { return f.src, nil },
		Store:    f.store,
		Checkout: func(string, []string) domain.Files { return f.files },
		Journal:  f.journal,
		Platform: linux,
		Logger:   slog.New(slog.DiscardHandler),
		Now:      func() time.Time { return f.now },
	}
	return f
}

func TestEnsureInstallsThenReuses(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.files = domain.Files{domain.FileGoMod: []byte("go 1.27.4\n")}
	use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T1"}, nil)
	if err != nil || use.Reused || use.Installed.Release.Version != ver(1, 27, 4) || use.BinDir != "/data/sdks/go/1.27.4/bin" || use.Source != "go.dev" {
		t.Fatalf("use: %+v, %v", use, err)
	}
	if want := []string{"unpack", "check", "activate", "close"}; !slices.Equal(f.store.steps, want) {
		t.Fatalf("steps: %v", f.store.steps)
	}
	again, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T2"}, nil)
	if err != nil || !again.Reused || f.src.asked != 1 || len(f.src.downloads) != 1 {
		t.Fatalf("reuse: %+v, %v; index asked %d times, %d downloads", again, err, f.src.asked, len(f.src.downloads))
	}
	if len(f.journal.entries) != 2 || f.journal.entries[0].Task != "T1" || f.journal.entries[0].Reused || !f.journal.entries[1].Reused ||
		f.journal.entries[1].SHA256 != strings.Repeat("cd", 32) {
		t.Fatalf("journal: %+v", f.journal.entries)
	}
	use.Done()
	again.Done()
	if len(f.inst.held) != 0 {
		t.Fatalf("still held: %v", f.inst.held)
	}
}

// A failure at any step of an install hands out nothing, records nothing and keeps its code.
func TestAFailedStepHandsOutNothing(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"unpack", "check", "activate"} {
		f := newFixture()
		f.store.failAt = step
		use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T1"}, nil)
		if domain.CodeOf(err) != domain.ErrPackage || use.Done != nil || use.BinDir != "" {
			t.Fatalf("%s: %+v, %v", step, use, err)
		}
		if use.Installed.Release.Version != ver(1, 27, 5) { // for the failure's report
			t.Errorf("%s: the failure names %s", step, use.Installed.Release.Version)
		}
		if len(f.journal.entries) != 0 || len(f.store.installed) != 0 || len(f.inst.held) != 0 || f.store.steps[len(f.store.steps)-1] != "close" {
			t.Fatalf("%s: journal %v, installed %v, held %v, steps %v", step, f.journal.entries, f.store.installed, f.inst.held, f.store.steps)
		}
	}
}

func TestTheSourcesFailureKeepsItsCode(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.inst.Source = func() (Source, error) { return nil, domain.Fail(domain.ErrNetworkProfile, "strict without a proxy") }
	if _, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo}, nil); domain.CodeOf(err) != domain.ErrNetworkProfile {
		t.Fatalf("got %v", err)
	}
	f = newFixture()
	f.src.err = domain.Fail(domain.ErrProxy, "the proxy refused")
	if _, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo}, nil); domain.CodeOf(err) != domain.ErrProxy {
		t.Fatalf("got %v", err)
	}
	// An ended context is "interrupted", whatever failed below.
	f = newFixture()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.src.err = context.Canceled
	if _, err := f.inst.Ensure(ctx, Request{SDK: domain.SDKGo}, nil); domain.CodeOf(err) != domain.ErrInterrupted {
		t.Fatalf("got %v", err)
	}
}
