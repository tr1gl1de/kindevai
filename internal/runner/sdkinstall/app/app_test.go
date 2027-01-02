package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	// listed runs after Installed made its list: what another request does between a pick and a hold.
	listed func()
	// purging runs while the files of a removed release are deleted, which takes long for a real SDK.
	purging func(domain.Release)
	purged  []domain.Release
}

func (s *fakeStore) Installed(sdk string, _ domain.Platform) []domain.Installed {
	s.mu.Lock()
	listed := s.listed
	defer func() {
		s.mu.Unlock()
		if listed != nil {
			listed()
		}
	}()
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
	in, ok := s.installed[rel]
	if !ok {
		return errors.New("not installed")
	}
	in.UsedAt = at
	s.installed[rel] = in
	return nil
}

func (s *fakeStore) Checked(rel domain.Release, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.installed[rel]
	if !ok {
		return errors.New("not installed")
	}
	in.CheckedAt = at
	s.installed[rel] = in
	return nil
}

func (s *fakeStore) Remove(rel domain.Release) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.installed, rel)
	s.removed = append(s.removed, rel)
	return func() {
		if s.purging != nil {
			s.purging(rel)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.purged = append(s.purged, rel)
	}, nil
}

func (s *fakeStore) Begin(context.Context, domain.Release) (Staging, error) {
	return &fakeStaging{s: s}, nil
}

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
func (st *fakeStaging) Activate(rel domain.Release, sum string, stable bool, at time.Time) (domain.Installed, error) {
	if err := st.step("activate"); err != nil {
		return domain.Installed{}, err
	}
	in := domain.Installed{Release: rel, SHA256: sum, Stable: stable, InstalledAt: at, UsedAt: at}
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
	f.files = domain.Files{domain.FileGoMod: []byte("go 1.21\ntoolchain go1.27.4\n")}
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

func goRelease(patch int) domain.Release {
	return domain.Release{SDK: domain.SDKGo, Version: ver(1, 27, patch), Platform: linux}
}

// The pruning of another request removes the version between this request's pick and its hold: the request does
// not get a bin directory that is not there, it installs the version again.
func TestAVersionRemovedBeforeItIsHeldIsInstalledAgain(t *testing.T) {
	t.Parallel()
	f := newFixture()
	rel := goRelease(4)
	f.files = domain.Files{domain.FileGoMod: []byte("go 1.21\ntoolchain go1.27.4\n")}
	f.store.installed[rel] = domain.Installed{Release: rel, SHA256: strings.Repeat("ab", 32), InstalledAt: f.now, UsedAt: f.now}
	removals := 0
	f.store.listed = func() {
		f.store.mu.Lock()
		defer f.store.mu.Unlock()
		if removals == 0 {
			delete(f.store.installed, rel)
			removals++
		}
	}
	use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T1"}, nil)
	if err != nil || use.Reused || use.Installed.Release != rel || use.Installed.SHA256 != strings.Repeat("cd", 32) || len(f.src.downloads) != 1 {
		t.Fatalf("use: %+v, %v; %d downloads", use, err, len(f.src.downloads))
	}
	if _, err := f.store.Lookup(rel); err != nil {
		t.Fatalf("the SDK the attempt got: %v", err)
	}
	if len(f.journal.entries) != 1 || f.journal.entries[0].Reused || f.inst.held[rel] != 1 {
		t.Fatalf("journal %+v, held %v", f.journal.entries, f.inst.held)
	}
	use.Done()

	// A version that goes every time is a failure with a code, never a use without an SDK.
	f = newFixture()
	f.files = domain.Files{domain.FileGoMod: []byte("toolchain go1.27.4\n")}
	f.store.installed[rel] = domain.Installed{Release: rel, InstalledAt: f.now, UsedAt: f.now}
	f.store.failAt = "activate" // and it cannot be installed again
	f.store.listed = func() {
		f.store.mu.Lock()
		defer f.store.mu.Unlock()
		delete(f.store.installed, rel)
	}
	use, err = f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T1"}, nil)
	if err == nil || use.Done != nil || use.BinDir != "" || len(f.inst.held) != 0 || len(f.journal.entries) != 0 {
		t.Fatalf("use: %+v, %v; held %v, journal %v", use, err, f.inst.held, f.journal.entries)
	}
}

// Requests and the pruning their installs start run at the same time: an attempt's version is there from the
// moment it gets it until it is done with it.
func TestAHeldVersionIsNeverPruned(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.src.published = nil
	var clock atomic.Int64 // every look at the clock is two days later: whatever is not held is stale
	f.inst.Now = func() time.Time { return f.now.Add(time.Duration(clock.Add(1)) * 48 * time.Hour) }
	f.inst.Checkout = func(dir string, _ []string) domain.Files {
		return domain.Files{domain.FileGoMod: []byte("toolchain go" + dir + "\n")}
	}
	const versions, passing = 6, 5
	for patch := range versions + passing {
		f.src.published = append(f.src.published, domain.Published{Version: ver(1, 27, patch), Stable: true})
	}
	var wg sync.WaitGroup
	// Versions nobody comes back to: every install prunes, and by the fourth of them the first is past Keep, idle and
	// held by nobody, whatever the attempts below hold at that moment. Without them a run where every install found
	// the old versions held pruned nothing at all.
	wg.Go(func() {
		for patch := versions; patch < versions+passing; patch++ {
			use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T", Dir: ver(1, 27, patch).String()}, nil)
			if err != nil {
				t.Errorf("ensure 1.27.%d: %v", patch, err)
				return
			}
			use.Done()
		}
	})
	for w := range 8 {
		wg.Go(func() {
			for n := range 150 {
				rel := goRelease((w + n) % versions)
				use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T", Dir: rel.Version.String()}, nil)
				if errors.Is(err, errGone) {
					// This clock makes a version stale the moment it is installed (a real one is kept for MinIdle),
					// so it may go before its hold three picks in a row. That is a refusal: nothing was handed out.
					continue
				}
				if err != nil {
					t.Errorf("ensure %s: %v", rel.Version, err)
					return
				}
				if _, err := f.store.Lookup(rel); err != nil {
					t.Errorf("%s was handed out and is not there", rel.Version)
				}
				runtime.Gosched()
				if _, err := f.store.Lookup(rel); err != nil {
					t.Errorf("%s was removed while an attempt held it", rel.Version)
				}
				use.Done()
			}
		})
	}
	wg.Wait()
	f.store.mu.Lock()
	removed := len(f.store.removed)
	f.store.mu.Unlock()
	if removed == 0 {
		t.Fatal("nothing was pruned: the test proved nothing")
	}
}

// Deleting the files of an old version takes seconds (hundreds of megabytes in thousands of files). Meanwhile other
// attempts get their SDKs and end their uses: the version is taken away under the installer's lock, its files are
// deleted outside it.
func TestOtherAttemptsDoNotWaitForAnOldVersionsFiles(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.src.published = nil
	for patch := range domain.Keep + 2 {
		f.src.published = append(f.src.published, domain.Published{Version: ver(1, 27, patch), Stable: true})
	}
	f.inst.Checkout = func(dir string, _ []string) domain.Files {
		return domain.Files{domain.FileGoMod: []byte("toolchain go" + dir + "\n")}
	}
	ensure := func(patch int) Use {
		t.Helper()
		use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T", Dir: goRelease(patch).Version.String()}, nil)
		if err != nil {
			t.Fatalf("ensure %d: %v", patch, err)
		}
		return use
	}
	held := ensure(0) // another attempt's, in use all along
	f.store.purging = func(rel domain.Release) {
		if _, err := f.store.Lookup(rel); err == nil {
			t.Errorf("the files of %s are deleted while it is still installed", rel.Version)
		}
		// What another attempt does at this moment: it ends its use and gets an installed SDK.
		done := make(chan struct{})
		go func() {
			defer close(done)
			held.Done()
			use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T2", Dir: goRelease(0).Version.String()}, nil)
			if err != nil || !use.Reused {
				t.Errorf("another attempt while the files are deleted: %+v, %v", use, err)
				return
			}
			use.Done()
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Errorf("another attempt waits for the files of %s to be deleted", rel.Version)
		}
	}
	for patch := 1; patch < domain.Keep+2; patch++ {
		f.now = f.now.Add(48 * time.Hour)
		ensure(patch).Done()
	}
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if len(f.store.purged) == 0 || !slices.Equal(f.store.purged, f.store.removed) {
		t.Fatalf("removed %v, files deleted of %v", f.store.removed, f.store.purged)
	}
}

func nodeRelease(major, minor, patch int) domain.Release {
	return domain.Release{SDK: domain.SDKNode, Version: ver(major, minor, patch), Platform: linux}
}

// A project pinned a current Node release that is not of a long-term support line. Projects that ask for no
// version do not get it because it is the newest one installed: they get what the index would give them, the
// long-term support version, and from then on without asking the index again.
func TestAnotherProjectsCurrentReleaseIsNotTheDefault(t *testing.T) {
	t.Parallel()
	f := newFixture()
	lts, current := nodeRelease(26, 15, 1), nodeRelease(27, 1, 0)
	f.src.published = []domain.Published{{Version: ver(24, 24, 0), Stable: true}, {Version: lts.Version, Stable: true}, {Version: current.Version}}
	pinned := domain.Files{domain.FileNvmrc: []byte("27.1.0\n")}
	ensure := func(files domain.Files, task string) Use {
		t.Helper()
		f.files = files
		use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKNode, Task: task}, nil)
		if err != nil {
			t.Fatalf("%s: %v", task, err)
		}
		use.Done()
		return use
	}
	if use := ensure(pinned, "PINNED"); use.Installed.Release != current || use.Installed.Stable || use.Reused {
		t.Fatalf("the pinned version: %+v", use)
	}
	if use := ensure(nil, "DEFAULT"); use.Installed.Release != lts || !use.Installed.Stable || use.Reused {
		t.Fatalf("no version asked: %+v, want %s installed", use, lts.Version)
	}
	asked := f.src.asked
	for _, files := range []domain.Files{nil, {domain.FilePackageJSON: []byte(`{"engines":{"node":">=22"}}`)}} {
		if use := ensure(files, "DEFAULT2"); use.Installed.Release != lts || !use.Reused || f.src.asked != asked {
			t.Fatalf("%v: %+v; the index was asked %d more times", files, use, f.src.asked-asked)
		}
	}
	// The pinned version still answers the project that pinned it, without the network.
	if use := ensure(pinned, "PINNED2"); use.Installed.Release != current || !use.Reused || f.src.asked != asked {
		t.Fatalf("the pinned version again: %+v", use)
	}
	// A refresh later the default is still the long-term support version: nothing swings back to 27.
	f.now = f.now.Add(domain.RefreshAfter + time.Hour)
	if use := ensure(nil, "DEFAULT3"); use.Installed.Release != lts || !use.Reused || f.src.asked != asked+1 {
		t.Fatalf("after a refresh: %+v; the index was asked %d more times", use, f.src.asked-asked)
	}
}

// Only a current release is installed and the index cannot be asked: the attempt runs with what is there.
func TestACurrentReleaseAnswersWhenTheIndexCannotBeAsked(t *testing.T) {
	t.Parallel()
	f := newFixture()
	current := nodeRelease(27, 1, 0)
	f.store.installed[current] = domain.Installed{Release: current, SHA256: strings.Repeat("ab", 32), InstalledAt: f.now, UsedAt: f.now}
	f.src.err = domain.Fail(domain.ErrDownload, "no network")
	use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKNode, Task: "T"}, nil)
	if err != nil || use.Installed.Release != current || !use.Reused || f.src.asked != 1 {
		t.Fatalf("use: %+v, %v; the index was asked %d times", use, err, f.src.asked)
	}
	use.Done()
}

// Without a fixed version the index is asked once RefreshAfter has passed, and then not again for as long, whether
// or not it had a newer version.
func TestTheIndexIsAskedOnceARefresh(t *testing.T) {
	t.Parallel()
	f := newFixture()
	rel := goRelease(5)
	f.files = domain.Files{domain.FileGoMod: []byte("go 1.21\n")}
	installed := f.now.Add(-domain.RefreshAfter - time.Hour)
	f.store.installed[rel] = domain.Installed{Release: rel, SHA256: strings.Repeat("ab", 32), Stable: true, InstalledAt: installed, UsedAt: installed}
	for n, want := range []int{1, 1, 1} {
		use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T"}, nil)
		if err != nil || !use.Reused || use.Installed.Release != rel || f.src.asked != want {
			t.Fatalf("request %d: %+v, %v; the index was asked %d times, want %d", n, use, err, f.src.asked, want)
		}
		use.Done()
		f.now = f.now.Add(24 * time.Hour)
	}
	f.now = f.now.Add(domain.RefreshAfter)
	use, err := f.inst.Ensure(t.Context(), Request{SDK: domain.SDKGo, Task: "T"}, nil)
	if err != nil || !use.Reused || f.src.asked != 2 || len(f.src.downloads) != 0 {
		t.Fatalf("a refresh later: %+v, %v; the index was asked %d times", use, err, f.src.asked)
	}
	use.Done()
}
