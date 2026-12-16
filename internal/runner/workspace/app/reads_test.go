package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

type readGit struct {
	fakeGit
	export func(ctx context.Context, r ExportRequest) (Exported, error)
	tip    func(ctx context.Context, repository string, tok Token) (string, error)
	mu2    sync.Mutex
	asked  []ExportRequest
}

func (g *readGit) Tip(ctx context.Context, repository, _ string, tok Token) (string, error) {
	if g.tip == nil {
		return "", ErrFetch
	}
	return g.tip(ctx, repository, tok)
}

func (g *readGit) Export(ctx context.Context, r ExportRequest) (Exported, error) {
	g.mu2.Lock()
	g.asked = append(g.asked, r)
	g.mu2.Unlock()
	return g.export(ctx, r)
}

type readStore struct {
	*fakeStore
	path    string
	sealErr error
	mu2     sync.Mutex
	calls   []string
}

func (s *readStore) log(c string) { s.mu2.Lock(); s.calls = append(s.calls, c); s.mu2.Unlock() }

func (s *readStore) ReadsPath(string, int64) (string, error) { return s.path, nil }
func (s *readStore) RemoveReads(string, int64) error         { s.log("remove"); return nil }
func (s *readStore) SealReads(string, int64) error           { s.log("seal"); return s.sealErr }
func (s *readStore) SweepReads() error                       { return nil }

func readManager(export func(ctx context.Context, r ExportRequest) (Exported, error)) (*Manager, *readGit, *readStore) {
	g, st := &readGit{export: export}, &readStore{fakeStore: newStore(), path: "/data/reads/s-1"}
	return &Manager{Git: g, Store: st, Scanner: &fakeScanner{}, MinFree: 1 << 30}, g, st
}

func exported(context.Context, ExportRequest) (Exported, error) { return Exported{SHA: "abc"}, nil }

func wanted(names ...string) []Read {
	var rs []Read
	for _, n := range names {
		rs = append(rs, Read{Repository: n, Base: "dev", Token: NewToken("ghs_" + n)})
	}
	return rs
}

// KIN-329: every repository is copied once, with its own token, next to the others; the attempt's own never is.
func TestPrepareReadsCopiesEachOtherRepositoryOnce(t *testing.T) {
	t.Parallel()
	m, g, st := readManager(exported)
	rs := wanted("acme/web", "acme/api", "Acme/Web", "acme/lib")
	rs = append(rs, Read{Repository: "acme/gone", Missing: "not_in_project"})
	dir, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "ACME/api", Reads: rs})
	if dir != st.path || len(got) != 3 || got[0].Dir != st.path+"/acme/web" || got[1].Dir != st.path+"/acme/lib" ||
		got[2].Missing != "not_in_project" || got[2].Dir != "" {
		t.Fatalf("%s %+v", dir, got)
	}
	for _, r := range g.asked {
		if r.Token.Reveal() != "ghs_"+r.Repository {
			t.Errorf("%s fetched with the token of another repository", r.Repository)
		}
	}
	if !slices.Equal(st.calls, []string{"remove", "seal"}) {
		t.Errorf("store: %v", st.calls)
	}
}

// KIN-329: nothing that goes wrong with one repository reaches the others or the attempt.
func TestPrepareReadsReportsWhatIsMissing(t *testing.T) {
	t.Parallel()
	m, _, _ := readManager(func(ctx context.Context, r ExportRequest) (Exported, error) {
		switch r.Repository {
		case "acme/broken":
			return Exported{}, ErrFetch
		case "acme/huge":
			return Exported{}, r.Reserve(domain.MaxReadTotalBytes+1, 1)
		case "acme/many":
			return Exported{}, r.Reserve(1, domain.MaxReadTotalFiles+1)
		case "acme/fat":
			return Exported{}, r.Check(domain.MaxReadBytes + 1)
		}
		return Exported{SHA: "abc"}, nil
	})
	// No wall-clock deadline here: a loaded machine must not expire it before every repository is handled (KIN-448).
	// The timeout itself is covered by TestPrepareReadsReportsATimedOutRepository.
	rs := append(wanted("acme/ok", "acme/broken", "acme/huge", "acme/many", "acme/fat", "../evil", "acme/.git"),
		Read{Repository: "acme/nobase"}, Read{Repository: "acme/option", Base: "--upload-pack=x"})
	dir, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: rs})
	want := []error{nil, ErrFetch, domain.ErrReadTooLarge, domain.ErrReadTooLarge, domain.ErrReadTooLarge, domain.ErrInvalidRepository,
		domain.ErrInvalidRepository, domain.ErrInvalidRef, domain.ErrInvalidRef}
	if dir == "" || len(got) != len(want) {
		t.Fatalf("%q %+v", dir, got)
	}
	for i, w := range want {
		if !errors.Is(got[i].Err, w) || (w == nil) != (got[i].Dir != "") {
			t.Errorf("%s: %v in %q, want %v", got[i].Repository, got[i].Err, got[i].Dir, w)
		}
	}
}

// KIN-448: a repository that never answers is reported as timed out next to one that answered at once; the results keep
// the order of the request. The deadline has real margin: only the hanging repository waits for it.
func TestPrepareReadsReportsATimedOutRepository(t *testing.T) {
	t.Parallel()
	m, _, _ := readManager(func(ctx context.Context, r ExportRequest) (Exported, error) {
		if r.Repository == "acme/slow" {
			<-ctx.Done()
			return Exported{}, ctx.Err()
		}
		return Exported{SHA: "abc"}, nil
	})
	m.ReadsTimeout = time.Second
	_, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: wanted("acme/slow", "acme/ok")})
	if len(got) != 2 || got[0].Repository != "acme/slow" || !errors.Is(got[0].Err, context.DeadlineExceeded) || got[0].Dir != "" ||
		got[1].Repository != "acme/ok" || got[1].Err != nil || got[1].Dir == "" {
		t.Fatalf("%+v", got)
	}
}

// KIN-329: without the free space a workspace needs, without a directory the CLI can be told, or when the copies cannot be
// made read-only, the agent gets none.
func TestPrepareReadsGivesNothingItCannotProtect(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*readStore){
		"no space":   func(s *readStore) { s.free = 1 },
		"odd path":   func(s *readStore) { s.path = "/data/re*ds/s-1" },
		"not sealed": func(s *readStore) { s.sealErr = errors.New("chmod") },
	} {
		m, _, st := readManager(exported)
		set(st)
		dir, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: wanted("acme/web")})
		if dir != "" || len(got) != 1 || got[0].Dir != "" || got[0].Err == nil {
			t.Errorf("%s: %q %+v", name, dir, got)
		}
	}
	m, _, _, _ := newManager() // a git and a store that cannot
	if dir, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: wanted("acme/web")}); dir != "" || !errors.Is(got[0].Err, ErrNotExported) {
		t.Errorf("%q %+v", dir, got)
	}
}

// KIN-329 review: waiting for a preparation slot does not use up the time for fetching. The slot is held for longer than the
// whole deadline (a lower bound, so a slow machine cannot break it); if the wait counted, the deadline would be gone.
func TestReadsTimeoutStartsWithTheSlot(t *testing.T) {
	t.Parallel()
	m, _, _ := readManager(func(ctx context.Context, _ ExportRequest) (Exported, error) { return Exported{SHA: "abc"}, ctx.Err() })
	m.MaxPreparing, m.ReadsTimeout = 1, time.Second
	m.slotSem() <- struct{}{}
	release := make(chan struct{})
	go func() {
		<-release
		<-m.slotSem()
	}()
	start := time.Now()
	time.AfterFunc(m.ReadsTimeout+50*time.Millisecond, func() { close(release) })
	dir, got := m.PrepareReads(t.Context(), ReadsRequest{Step: "s", Fence: 1, Own: "acme/api", Reads: wanted("acme/web")})
	if dir == "" {
		t.Fatalf("%+v", got)
	}
	if time.Since(start) <= m.ReadsTimeout {
		t.Fatalf("the slot was free before the deadline would have passed; the test proves nothing")
	}
}
