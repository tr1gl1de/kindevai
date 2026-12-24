package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

type fakeGit struct {
	mu       sync.Mutex
	calls    []string
	tokens   []string
	fetchErr error
	syncErr  error
	changes  []domain.Change
	removed  []string
	messages []string // of the snapshot commits
	who      []domain.Identity
	rewrites [][]string // the exclude lists of Rewrite
	// gate, when set, holds every fetch until it is closed (or the fetch's context ends); started gets the
	// repository of each fetch as it begins.
	gate    chan struct{}
	started chan string
}

func (g *fakeGit) log(s string) { g.mu.Lock(); g.calls = append(g.calls, s); g.mu.Unlock() }

func (g *fakeGit) SyncBranch(_ context.Context, _, repository, branch, head string, tok Token) error {
	g.log("sync " + repository + " " + branch + " " + head)
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tokens = append(g.tokens, tok.Reveal())
	return g.syncErr
}

func (g *fakeGit) FetchBase(ctx context.Context, mirror, repository, base string, tok Token) (string, error) {
	g.log("fetch " + repository + " " + base)
	if g.started != nil {
		g.started <- repository
	}
	if g.gate != nil {
		select {
		case <-g.gate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	g.mu.Lock()
	g.tokens = append(g.tokens, tok.Reveal())
	g.mu.Unlock()
	return "base-sha", g.fetchErr
}

func (g *fakeGit) AddWorktree(_ context.Context, mirror, dir, branch, baseSHA string) (string, string, error) {
	g.log("add " + branch + " " + baseSHA)
	return baseSHA, dir + ".admin", nil
}

func (g *fakeGit) Exists(string) bool { return false }

func (g *fakeGit) Snapshot(_ context.Context, admin, dir, msg string, who domain.Identity) (string, error) {
	g.log("snapshot")
	g.mu.Lock()
	g.messages, g.who = append(g.messages, msg), append(g.who, who)
	g.mu.Unlock()
	return "head-sha", nil
}

func (g *fakeGit) Rewrite(_ context.Context, admin, dir string, exclude []string, who domain.Identity) (string, error) {
	g.log("rewrite")
	g.mu.Lock()
	g.rewrites, g.who = append(g.rewrites, exclude), append(g.who, who)
	g.mu.Unlock()
	return "head-sha", nil
}

func (g *fakeGit) Head(_ context.Context, admin string) (string, error) {
	g.log("head")
	return "head-sha", nil
}

func (g *fakeGit) Diff(_ context.Context, admin, from, to string) ([]domain.Change, error) {
	g.log("diff " + from + " " + to)
	return g.changes, nil
}

func (g *fakeGit) Patch(_ context.Context, admin, from, to string, limit int) (string, bool, error) {
	g.log("patch " + from + " " + to)
	return "diff --git a/x b/x", false, nil
}

func (g *fakeGit) Changes(_ context.Context, admin, dir, base string) ([]domain.Change, error) {
	g.log("changes " + base)
	return g.changes, nil
}

func (g *fakeGit) DeleteBranch(context.Context, string, string) error { return nil }

func (g *fakeGit) RemoveWorktree(_ context.Context, mirror, dir string) error {
	g.mu.Lock()
	g.removed = append(g.removed, dir)
	g.mu.Unlock()
	return nil
}

type fakeScanner struct {
	mu   sync.Mutex
	scan [][]domain.Instruction
}

func (s *fakeScanner) Scan(string) ([]domain.Instruction, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.scan) == 0 {
		return nil, false, nil
	}
	out := s.scan[0]
	if len(s.scan) > 1 {
		s.scan = s.scan[1:]
	}
	return out, false, nil
}

type fakeStore struct {
	mu    sync.Mutex
	meta  map[string]Meta
	locks map[string]bool
	free  uint64
	// mirrors (KIN-168): repository → size; inUse: repositories with a worktree or record; removed: deleted ones.
	mirrors map[string]int64
	inUse   map[string]bool
	removed []string
}

func (s *fakeStore) Mirrors() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.mirrors))
	for r := range s.mirrors {
		out = append(out, r)
	}
	slices.Sort(out)
	return out, nil
}

func (s *fakeStore) MirrorInUse(owner, name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inUse[owner+"/"+name], nil
}

func (s *fakeStore) RemoveMirror(owner, name string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.mirrors[owner+"/"+name]
	delete(s.mirrors, owner+"/"+name)
	s.removed = append(s.removed, owner+"/"+name)
	return n, nil
}

func newStore() *fakeStore {
	return &fakeStore{meta: map[string]Meta{}, locks: map[string]bool{}, free: 10 << 30}
}

func (s *fakeStore) MirrorPath(owner, name string) string { return "/r/" + owner + "/" + name + ".git" }
func (s *fakeStore) WorktreePath(owner, name, leaf string) string {
	return "/w/" + owner + "/" + name + "/" + leaf
}

func (s *fakeStore) Lock(path string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks[path] {
		return nil, ErrBusy
	}
	s.locks[path] = true
	return func() { s.mu.Lock(); delete(s.locks, path); s.mu.Unlock() }, nil
}

func k(step string, fence int64) string { return fmt.Sprintf("%s/%d", step, fence) }

func (s *fakeStore) SaveMeta(m Meta) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meta[k(m.Step, m.Fence)] = m
	return nil
}

func (s *fakeStore) LoadMeta(step string, fence int64) (Meta, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.meta[k(step, fence)]
	return m, ok, nil
}

func (s *fakeStore) DeleteMeta(step string, fence int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.meta, k(step, fence))
	return nil
}

func (s *fakeStore) Free() (uint64, error) { return s.free, nil }

func newManager() (*Manager, *fakeGit, *fakeStore, *fakeScanner) {
	g, st, sc := &fakeGit{}, newStore(), &fakeScanner{}
	return &Manager{Git: g, Store: st, Scanner: sc, MinFree: 1 << 30}, g, st, sc
}

func req() Request {
	return Request{Step: "st1", Fence: 1, Task: "KIN-29", Repository: "acme/api", Base: "dev", Token: NewToken("ghs_x")}
}

func TestPrepareCreatesTheStepBranchFromTheBase(t *testing.T) {
	t.Parallel()
	m, g, st, sc := newManager()
	sc.scan = [][]domain.Instruction{{{Path: "AGENTS.md", SHA256: "h"}}}
	p, err := m.Prepare(t.Context(), req())
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "feature/KIN-29--st1" || p.BaseSHA != "base-sha" || p.Dir != "/w/acme/api/KIN-29--st1" ||
		len(p.Instructions) != 1 || p.Admin != "/w/acme/api/KIN-29--st1.admin" { // KIN-488: the administrative directory
		t.Fatalf("%+v", p)
	}
	if strings.Join(g.calls, ";") != "fetch acme/api dev;add feature/KIN-29--st1 base-sha;head" || g.tokens[0] != "ghs_x" {
		t.Fatalf("%v", g.calls)
	}
	if _, ok, _ := st.LoadMeta("st1", 1); !ok {
		t.Fatal("no metadata recorded")
	}
}

// KIN-106: a CI fix round's workspace continues from the published head of the work branch (BranchHead), synced
// after the base was fetched and before the worktree is added; a failed sync prepares nothing.
func TestPrepareContinuesFromThePublishedBranchHead(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	r := req()
	r.BranchHead = "pub-sha"
	if _, err := m.Prepare(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	want := "fetch acme/api dev;sync acme/api feature/KIN-29--st1 pub-sha;add feature/KIN-29--st1 base-sha;head"
	if strings.Join(g.calls, ";") != want || g.tokens[1] != "ghs_x" {
		t.Fatalf("%v", g.calls)
	}
	m, g, st, _ := newManager()
	g.syncErr = errors.New("the remote branch moved")
	if _, err := m.Prepare(t.Context(), r); err == nil || !strings.Contains(err.Error(), "the remote branch moved") {
		t.Fatalf("prepare after a failed sync: %v", err)
	}
	if _, ok, _ := st.LoadMeta("st1", 1); ok || strings.Contains(strings.Join(g.calls, ";"), "add ") {
		t.Fatalf("a workspace was prepared: %v", g.calls)
	}
	if _, err := m.Prepare(t.Context(), r); err == nil {
		t.Fatal("the workspace stayed locked or prepared")
	} else if errors.Is(err, ErrBusy) {
		t.Fatalf("the failed preparation kept the lock: %v", err)
	}
}

func TestPrepareRefusesBadInputBeforeTouchingGit(t *testing.T) {
	t.Parallel()
	for name, mod := range map[string]func(*Request){
		"repository": func(r *Request) { r.Repository = "../etc" },
		"base":       func(r *Request) { r.Base = "--upload-pack=x" },
		"task":       func(r *Request) { r.Task = "a/b" },
	} {
		m, g, _, _ := newManager()
		r := req()
		mod(&r)
		if _, err := m.Prepare(t.Context(), r); err == nil {
			t.Errorf("%s accepted", name)
		}
		if len(g.calls) != 0 {
			t.Errorf("%s: git called: %v", name, g.calls)
		}
	}
}

func TestPrepareNeedsFreeDisk(t *testing.T) {
	t.Parallel()
	m, g, st, _ := newManager()
	st.free = 100 << 20
	if _, err := m.Prepare(t.Context(), req()); !errors.Is(err, ErrDiskFull) {
		t.Fatalf("%v", err)
	}
	if len(g.calls) != 0 {
		t.Fatal("fetched without disk space")
	}
}

func TestOneWriterPerWorkspace(t *testing.T) {
	t.Parallel()
	m, _, _, _ := newManager()
	if _, err := m.Prepare(t.Context(), req()); err != nil {
		t.Fatal(err)
	}
	r := req()
	r.Fence = 2 // the same step's worktree while the first attempt holds it
	if _, err := m.Prepare(t.Context(), r); !errors.Is(err, ErrBusy) {
		t.Fatalf("second writer: %v", err)
	}
	if _, err := m.Finish(t.Context(), "st1", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(t.Context(), r); err != nil {
		t.Fatalf("after the first finished: %v", err)
	}
}

func TestFailedFetchReleasesTheWorkspace(t *testing.T) {
	t.Parallel()
	m, g, st, _ := newManager()
	g.fetchErr = errors.New("unreachable")
	if _, err := m.Prepare(t.Context(), req()); err == nil {
		t.Fatal("no error")
	}
	if len(st.locks) != 0 || len(st.meta) != 0 {
		t.Fatalf("left behind: %v %v", st.locks, st.meta)
	}
}

func TestFinishReportsChangesAndRemovesTheWorktree(t *testing.T) {
	t.Parallel()
	m, g, st, sc := newManager()
	sc.scan = [][]domain.Instruction{{{Path: "CLAUDE.md", SHA256: "a"}}, {{Path: "CLAUDE.md", SHA256: "b"}}}
	g.changes = []domain.Change{{Path: "a.go", Status: "M"}}
	if _, err := m.Prepare(t.Context(), req()); err != nil {
		t.Fatal(err)
	}
	res, err := m.Finish(t.Context(), "st1", 1)
	if err != nil || res == nil {
		t.Fatalf("%v %v", res, err)
	}
	if res.BaseSHA != "base-sha" || res.HeadSHA != "head-sha" || res.Total != 1 || res.Files[0].Path != "a.go" ||
		len(res.InstructionsChanged) != 1 || res.InstructionsChanged[0].After != "b" {
		t.Fatalf("%+v", res)
	}
	if len(g.removed) != 1 || len(st.meta) != 0 || len(st.locks) != 0 {
		t.Fatalf("not cleaned: %v %v %v", g.removed, st.meta, st.locks)
	}
	if res, err := m.Finish(t.Context(), "st1", 1); res != nil || err != nil {
		t.Fatalf("second finish: %v %v", res, err)
	}
}

// KIN-35: a reviewer's workspace commits nothing at its end: whatever it wrote is discarded with the worktree and
// the branch keeps the reviewed head.
func TestReadOnlyWorkspaceIsNotSnapshotted(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	r := req()
	r.ReadOnly = true
	if _, err := m.Prepare(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	res, err := m.Finish(t.Context(), "st1", 1)
	if err != nil || res == nil || res.HeadSHA != "head-sha" {
		t.Fatalf("%+v %v", res, err)
	}
	if slices.Contains(g.calls, "snapshot") || !slices.Contains(g.calls, "head") || len(g.removed) != 1 {
		t.Fatalf("calls %v removed %v", g.calls, g.removed)
	}
}

func TestFinishTruncatesLongChangeLists(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	for i := range 5000 {
		g.changes = append(g.changes, domain.Change{Path: fmt.Sprintf("dir/%0100d.go", i), Status: "A"})
	}
	if _, err := m.Prepare(t.Context(), req()); err != nil {
		t.Fatal(err)
	}
	res, err := m.Finish(t.Context(), "st1", 1)
	if err != nil || !res.Truncated || res.Total != 5000 || len(res.Files) == 0 || len(res.Files) >= 5000 {
		t.Fatalf("%v %d %d", err, res.Total, len(res.Files))
	}
}

func TestTokenIsRedacted(t *testing.T) {
	t.Parallel()
	tok := NewToken("ghs_secret")
	for _, s := range []string{fmt.Sprint(tok), fmt.Sprintf("%+v %#v", req(), tok)} {
		if strings.Contains(s, "ghs_") {
			t.Fatal(s)
		}
	}
}

// KIN-51: while the attempt runs, Changes lists the worktree against the base without committing or removing
// anything; an attempt this process holds no workspace for reports nothing.
func TestChangesReportTheRunningAttempt(t *testing.T) {
	t.Parallel()
	m, g, st, _ := newManager()
	for i := range 5000 {
		g.changes = append(g.changes, domain.Change{Path: fmt.Sprintf("dir/%0100d.go", i), Status: "A"})
	}
	if res, err := m.Changes(t.Context(), "st1", 1); res != nil || err != nil {
		t.Fatalf("no workspace: %v %v", res, err)
	}
	if _, err := m.Prepare(t.Context(), req()); err != nil {
		t.Fatal(err)
	}
	res, err := m.Changes(t.Context(), "st1", 1)
	if err != nil || res == nil || res.BaseSHA != "base-sha" || res.HeadSHA != "" || res.Total != 5000 || !res.Truncated ||
		len(res.Files) == 0 || len(res.Files) >= 5000 {
		t.Fatalf("%+v %v", res, err)
	}
	if slices.Contains(g.calls, "snapshot") || len(g.removed) != 0 || len(st.meta) != 1 || len(st.locks) != 1 {
		t.Fatalf("interim report changed the workspace: %v %v", g.calls, g.removed)
	}
	if res, err := m.Changes(t.Context(), "st1", 2); res != nil || err != nil {
		t.Fatalf("other attempt: %v %v", res, err)
	}
}

// phases records a preparation's progress reports.
type phases struct {
	mu sync.Mutex
	v  []string
}

func (p *phases) report(phase string) { p.mu.Lock(); p.v = append(p.v, phase); p.mu.Unlock() }
func (p *phases) get() []string       { p.mu.Lock(); defer p.mu.Unlock(); return slices.Clone(p.v) }

func prepareAsync(m *Manager, ctx context.Context, r Request) chan error {
	done := make(chan error, 1)
	go func() { _, err := m.Prepare(ctx, r); done <- err }()
	return done
}

func noFetch(t *testing.T, g *fakeGit) {
	t.Helper()
	select {
	case repo := <-g.started:
		t.Fatalf("fetch of %s started", repo)
	case <-time.After(50 * time.Millisecond):
	}
}

// KIN-71: at most MaxPreparing workspaces are prepared at once; the next one waits (reported as queued) and starts
// when a slot is free.
func TestPreparationsAreBounded(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	m.MaxPreparing = 1
	g.gate, g.started = make(chan struct{}), make(chan string, 4)
	first := prepareAsync(m, t.Context(), req())
	<-g.started
	var p phases
	queued := make(chan struct{})
	r := req()
	r.Step, r.Repository = "st2", "acme/web"
	r.Progress = func(phase string) {
		p.report(phase)
		if phase == PhaseQueued {
			close(queued)
		}
	}
	second := prepareAsync(m, t.Context(), r)
	// KIN-91: wait for the second preparation to report itself queued instead of assuming it got there within
	// noFetch's window (a loaded machine may not schedule its goroutine at all in that time).
	<-queued
	noFetch(t, g)
	if got := p.get(); !slices.Equal(got, []string{PhaseQueued}) {
		t.Fatalf("phases %v", got)
	}
	close(g.gate)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if got := p.get(); !slices.Equal(got, []string{PhaseQueued, PhaseFetching, PhaseCheckout}) {
		t.Fatalf("phases %v", got)
	}
}

// KIN-71: two preparations of one repository never run git on its mirror at the same time.
func TestFetchesOfOneRepositoryAreSerialized(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	g.gate, g.started = make(chan struct{}), make(chan string, 4)
	first := prepareAsync(m, t.Context(), req())
	<-g.started
	r := req()
	r.Step = "st2"
	second := prepareAsync(m, t.Context(), r)
	noFetch(t, g)
	close(g.gate)
	for _, d := range []chan error{first, second} {
		if err := <-d; err != nil {
			t.Fatal(err)
		}
	}
	if n := len(g.started); n != 1 {
		t.Fatalf("%d more fetches", n)
	}
}

// KIN-71: a preparation cancelled while it waits (or fetches) ends at once and releases its workspace.
func TestCancelledPreparationReleasesTheWorkspace(t *testing.T) {
	t.Parallel()
	m, g, st, _ := newManager()
	m.MaxPreparing = 1
	g.gate, g.started = make(chan struct{}), make(chan string, 4)
	fetching, cancelFetch := context.WithCancel(t.Context())
	first := prepareAsync(m, fetching, req())
	<-g.started
	waiting, cancelWait := context.WithCancel(t.Context())
	r := req()
	r.Step, r.Repository = "st2", "acme/web"
	second := prepareAsync(m, waiting, r)
	noFetch(t, g)
	cancelWait()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting: %v", err)
	}
	cancelFetch()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("fetching: %v", err)
	}
	st.mu.Lock()
	held := len(st.locks)
	st.mu.Unlock()
	if held != 0 {
		t.Fatalf("%d workspace locks held", held)
	}
	close(g.gate)
	if _, err := m.Prepare(t.Context(), req()); err != nil { // slot and repository lock are free again
		t.Fatal(err)
	}
}

// KIN-71: an attempt's end (its worktree is removed) never waits for another attempt's fetch of the repository.
func TestFinishDoesNotWaitForAFetchOfTheRepository(t *testing.T) {
	t.Parallel()
	m, g, _, _ := newManager()
	if _, err := m.Prepare(t.Context(), req()); err != nil {
		t.Fatal(err)
	}
	g.gate, g.started = make(chan struct{}), make(chan string, 4)
	r := req()
	r.Step = "st2"
	fetching := prepareAsync(m, t.Context(), r)
	<-g.started
	finished := make(chan error, 1)
	go func() { _, err := m.Finish(t.Context(), "st1", 1); finished <- err }()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Finish waited for another attempt's fetch")
	}
	close(g.gate)
	if err := <-fetching; err != nil {
		t.Fatal(err)
	}
}

// Acceptance (KIN-438): work the agent left uncommitted is committed with the neutral message of the assignment (the
// step's title), as one bounded line; an assignment of an older Control Plane gets a neutral default. Neither names
// the platform.
func TestTheSnapshotCommitHasTheAssignmentsNeutralMessage(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ given, want string }{
		{"KIN-7: Build the form", "KIN-7: Build the form"},
		{"KIN-7: Build\nthe\u202e form\x00 " + strings.Repeat("x", 300), "KIN-7: Build the form x"},
		{"", domain.DefaultCommitMessage},
		{" \n\t", domain.DefaultCommitMessage},
		{"Fixes #3 for @team and acme/api#4", "Fixes\u200b #\u200b3 for @\u200bteam and acme/api#\u200b4"},
		{"KIN-7: See #\u200b3", "KIN-7: See #\u200b3"}, // an already inert message stays as it is
	} {
		m, g, _, _ := newManager()
		r := req()
		r.CommitMessage = c.given
		if _, err := m.Prepare(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Finish(t.Context(), "st1", 1); err != nil {
			t.Fatal(err)
		}
		if len(g.messages) != 1 || !strings.HasPrefix(g.messages[0], c.want) || len([]rune(g.messages[0])) > domain.MaxCommitMessage ||
			strings.ContainsAny(g.messages[0], "\n\u202e\x00") || strings.Contains(g.messages[0], " #3") || strings.Contains(strings.ToLower(g.messages[0]), "kindevai") {
			t.Errorf("%q: snapshot messages %q", c.given, g.messages)
		}
	}
}

// Review of KIN-438: the attempt's commits are by its commit identity: the snapshot commit, and the agent's own
// commits put in that name after it, never one reachable from where the branch stood or was published. A request
// without a valid identity gets the neutral one.
func TestTheAttemptsCommitsAreByItsIdentity(t *testing.T) {
	t.Parallel()
	ann := domain.Identity{Name: "Ann", Email: "ann@example.com"}
	for _, c := range []struct {
		given domain.Identity
		want  domain.Identity
	}{{ann, ann}, {domain.Identity{Name: "bad\n", Email: "x"}, domain.NeutralIdentity}} {
		m, g, _, _ := newManager()
		r := req()
		r.Identity, r.BranchHead = c.given, "pub-sha"
		if _, err := m.Prepare(t.Context(), r); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Finish(t.Context(), "st1", 1); err != nil {
			t.Fatal(err)
		}
		if len(g.who) != 2 || g.who[0] != c.want || g.who[1] != c.want || len(g.rewrites) != 1 ||
			!slices.Contains(g.rewrites[0], "pub-sha") || !slices.Contains(g.rewrites[0], "head-sha") {
			t.Errorf("%v: identities %v rewrites %v calls %v", c.given, g.who, g.rewrites, g.calls)
		}
		if i, j := slices.Index(g.calls, "snapshot"), slices.Index(g.calls, "rewrite"); i < 0 || j < i {
			t.Errorf("calls %v", g.calls)
		}
	}
}
