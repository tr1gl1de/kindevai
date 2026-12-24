package adapters_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/scan"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

const unsavedWork = "package main\n\n// not saved yet\n"

// reuseEnv is a step whose earlier attempt (fence 2, with a merge when merge is set) left the worktree behind with
// work in it because its end failed.
type reuseEnv struct {
	m      *app.Manager
	broken bool
	req    app.Request // fence 3, no merge
	dir    string
	branch string
	log    *bytes.Buffer
}

func reused(t *testing.T, merge bool, files map[string]string, then ...func(dir string)) *reuseEnv {
	t.Helper()
	m, _, published, _ := mergeRepo(t)
	e := &reuseEnv{m: m, log: &bytes.Buffer{}}
	m.Logger = slog.New(slog.NewTextHandler(e.log, nil))
	m.Scanner = flakyScanner{broken: &e.broken}
	req := app.Request{Step: "s1", Fence: 2, Task: "KIN-7", Repository: "acme/api", Base: "dev", BranchHead: published,
		Merge: merge}
	p, err := m.Prepare(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		write(t, filepath.Join(p.Dir, name), content)
	}
	for _, f := range then {
		f(p.Dir)
	}
	e.broken = true
	if _, err := m.Finish(t.Context(), "s1", 2); err == nil {
		t.Fatal("finish: no error")
	}
	e.broken = false
	req.Fence, req.Merge = 3, false
	e.req, e.dir, e.branch = req, p.Dir, p.Branch
	return e
}

// clean fails when the worktree holds a half-done merge.
func (e *reuseEnv) clean(t *testing.T) {
	t.Helper()
	admin := git(t, e.dir, "rev-parse", "--absolute-git-dir")
	if _, err := os.Stat(filepath.Join(admin, "MERGE_HEAD")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a merge is left in progress: %v", err)
	}
	if s := git(t, e.dir, "diff", "--name-only", "--diff-filter=U"); s != "" {
		t.Fatalf("unmerged: %s", s)
	}
}

// committed is the content of name on the step's branch.
func (e *reuseEnv) committed(t *testing.T, name string) string {
	t.Helper()
	return git(t, e.m.Store.MirrorPath("acme", "api"), "show", "refs/heads/"+e.branch+":"+name) + "\n"
}

// nextAttemptSaves runs an attempt without a merge to its end and checks what the branch got.
func (e *reuseEnv) nextAttemptSaves(t *testing.T, fence int64, want map[string]string) {
	t.Helper()
	req := e.req
	req.Fence = fence
	if _, err := e.m.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Finish(t.Context(), "s1", fence); err != nil {
		t.Fatal(err)
	}
	for name, content := range want {
		if got := e.committed(t, name); got != content {
			t.Fatalf("%s on the branch: %q, want %q", name, got, content)
		}
	}
}

// KIN-635: the preparation fails after the merge into a reused worktree: nothing half-merged stays, so a later attempt
// without a merge cannot commit conflict markers, and the work is on the branch.
func TestAFailureAfterTheMergeLeavesNoHalfMergeAndKeepsTheWork(t *testing.T) {
	t.Parallel()
	e := reused(t, false, map[string]string{"main.go": unsavedWork})
	e.broken = true
	req := e.req
	req.Merge = true
	if _, err := e.m.Prepare(t.Context(), req); err == nil {
		t.Fatal("prepare: no error")
	}
	e.broken = false
	e.clean(t)
	e.nextAttemptSaves(t, 4, map[string]string{"main.go": unsavedWork})
}

// cancelledMerge cancels the preparation right after git merged.
type cancelledMerge struct {
	*gitcli.Git
	cancel context.CancelFunc
}

func (g cancelledMerge) Merge(ctx context.Context, admin, dir, commit string) ([]domain.Conflict, error) {
	if _, err := g.Git.Merge(ctx, admin, dir, commit); err != nil {
		return nil, err
	}
	g.cancel()
	return nil, ctx.Err()
}

// KIN-635: the same when the preparation is cancelled while it merges.
func TestACancelDuringTheMergeLeavesNoHalfMergeAndKeepsTheWork(t *testing.T) {
	t.Parallel()
	e := reused(t, false, map[string]string{"main.go": unsavedWork})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	real := e.m.Git.(*gitcli.Git)
	e.m.Git = cancelledMerge{real, cancel}
	req := e.req
	req.Merge = true
	if _, err := e.m.Prepare(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("prepare: %v", err)
	}
	e.m.Git = real
	e.clean(t)
	e.nextAttemptSaves(t, 4, map[string]string{"main.go": unsavedWork})
}

// KIN-635: a merge attempt on a worktree with unsaved work saves it first and then merges, instead of failing for good
// because git will not merge over it.
func TestAMergeAttemptOnADirtyReusedWorktreeSavesTheWorkAndMerges(t *testing.T) {
	t.Parallel()
	e := reused(t, false, map[string]string{"main.go": unsavedWork})
	req := e.req
	req.Merge = true
	p, err := e.m.Prepare(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if p.Merge == nil || p.Merge.Total != 1 || e.committed(t, "main.go") != unsavedWork {
		t.Fatalf("%+v, branch %q", p.Merge, e.committed(t, "main.go"))
	}
	if _, err := e.m.Finish(t.Context(), "s1", 3); err != nil {
		t.Fatal(err)
	}
}

// KIN-635: a merge an earlier attempt left unresolved is dropped before the worktree is used again; its files stay
// under a rescue ref, the other work goes to the branch.
func TestALeftoverMergeIsDroppedBeforeAWorktreeIsReused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ merge, staged bool }{
		"without a merge": {}, "with a merge": {merge: true},
		"with work added to the index": {staged: true},
	} {
		merge := c.merge
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := reused(t, true, map[string]string{"extra.go": "package main\n"}, func(dir string) {
				if c.staged {
					git(t, dir, "add", "extra.go")
				}
			})
			req := e.req
			req.Merge = merge
			if _, err := e.m.Prepare(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			if !merge {
				e.clean(t)
			}
			if _, err := e.m.Finish(t.Context(), "s1", 3); err != nil {
				t.Fatal(err)
			}
			if got := e.committed(t, "main.go"); got != "package main\n\n// task\n" {
				t.Fatalf("main.go on the branch: %q", got)
			}
			if got := e.committed(t, "extra.go"); got != "package main\n" {
				t.Fatalf("extra.go on the branch: %q", got)
			}
			mirror := e.m.Store.MirrorPath("acme", "api")
			ref := git(t, mirror, "for-each-ref", "--format=%(refname)", "refs/kindevai/rescue")
			if ref == "" || !strings.Contains(git(t, mirror, "show", ref+":main.go"), "<<<<<<<") {
				t.Fatalf("the dropped merge is not kept: %q", ref)
			}
		})
	}
}

// KIN-635: a read-only attempt removes its worktree at its end: what an earlier attempt left there is saved first.
func TestAReadOnlyAttemptOnAReusedWorktreeKeepsTheWork(t *testing.T) {
	t.Parallel()
	e := reused(t, false, map[string]string{"main.go": unsavedWork})
	req := e.req
	req.ReadOnly = true
	if _, err := e.m.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Finish(t.Context(), "s1", 3); err != nil {
		t.Fatal(err)
	}
	if got := e.committed(t, "main.go"); got != unsavedWork {
		t.Fatalf("main.go on the branch: %q", got)
	}
}

type failedMerge struct{ *gitcli.Git }

func (failedMerge) Merge(context.Context, string, string, string) ([]domain.Conflict, error) {
	return nil, errors.New("merge failed")
}

// KIN-635: the worktree a failed preparation created itself is still removed.
func TestAFailedPreparationRemovesTheWorktreeItCreated(t *testing.T) {
	t.Parallel()
	m, _, published, _ := mergeRepo(t)
	m.Git = failedMerge{m.Git.(*gitcli.Git)}
	if _, err := m.Prepare(t.Context(), app.Request{Step: "s1", Fence: 2, Task: "KIN-7", Repository: "acme/api",
		Base: "dev", BranchHead: published, Merge: true}); err == nil {
		t.Fatal("prepare: no error")
	}
	store := m.Store.(fsstore.Store)
	if _, err := os.Stat(store.WorktreePath("acme", "api", "KIN-7--s1")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("worktree kept: %v", err)
	}
}

// crashingMerge stops the process in the middle of the preparation: before git merges, or after.
type crashingMerge struct {
	*gitcli.Git
	merged bool
}

func (g crashingMerge) Merge(ctx context.Context, admin, dir, commit string) ([]domain.Conflict, error) {
	if g.merged {
		if _, err := g.Git.Merge(ctx, admin, dir, commit); err != nil {
			return nil, err
		}
	}
	panic("runner killed")
}

// lockStore remembers the writer locks, which the kernel drops when the process dies.
type lockStore struct {
	fsstore.Store
	unlock *func()
}

func (s lockStore) Lock(dir string) (func(), error) {
	u, err := s.Store.Lock(dir)
	*s.unlock = u
	return u, err
}

// KIN-635: a runner killed during the merge of a preparation: the next one releases the workspace without committing
// the half-done merge and without losing the work saved before it.
func TestARestartDuringTheMergeLosesNothingAndCommitsNoMarkers(t *testing.T) {
	t.Parallel()
	for _, merged := range []bool{false, true} {
		t.Run(map[bool]string{false: "before git merged", true: "after git merged"}[merged], func(t *testing.T) {
			t.Parallel()
			e := reused(t, false, map[string]string{"main.go": unsavedWork})
			store := e.m.Store.(fsstore.Store)
			var unlock func()
			dying := &app.Manager{Git: crashingMerge{e.m.Git.(*gitcli.Git), merged}, Scanner: scan.Scanner{},
				Store: lockStore{store, &unlock}}
			req := e.req
			req.Merge = true
			func() {
				defer func() {
					if recover() == nil {
						t.Error("no crash")
					}
				}()
				_, _ = dying.Prepare(t.Context(), req)
			}()
			unlock()
			next := &app.Manager{Git: e.m.Git, Scanner: scan.Scanner{}, Store: store}
			if _, err := next.Finish(t.Context(), "s1", 3); err != nil {
				t.Fatal(err)
			}
			if got := e.committed(t, "main.go"); got != unsavedWork {
				t.Fatalf("main.go on the branch: %q", got)
			}
		})
	}
}

// KIN-635: a runner killed while it kept a half-done merge leaves the separate index's lock: it must not block the
// next attempt.
func TestALeftRescueIndexLockDoesNotBlockTheNextAttempt(t *testing.T) {
	t.Parallel()
	e := reused(t, true, nil)
	write(t, filepath.Join(git(t, e.dir, "rev-parse", "--absolute-git-dir"), "kindevai-rescue.index.lock"), "")
	if _, err := e.m.Prepare(t.Context(), e.req); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
}

// KIN-635: dropping a half-done merge takes only what the merge touched: what the agent did elsewhere, staged too, goes
// to the branch, and the rest is kept under a rescue ref the log names.
func TestDroppingALeftoverMergeKeepsStagedWorkOutsideIt(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]func(t *testing.T, dir string){
		// other.go comes from dev: edited on top of the merge's staged version it makes git refuse merge --abort.
		"unresolved, a merged file edited on": func(t *testing.T, dir string) {
			git(t, dir, "add", "keep.go")
			write(t, filepath.Join(dir, "other.go"), "package main\n\n// edited on top\n")
		},
		"resolved and staged": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "main.go"), "package main\n\n// resolved\n")
			git(t, dir, "add", "--all")
		},
		"a staged file edited again": func(t *testing.T, dir string) {
			git(t, dir, "add", "keep.go")
			write(t, filepath.Join(dir, "keep.go"), "package main\n\n// kept\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := reused(t, true, map[string]string{"keep.go": "package main\n\n// kept\n"},
				func(dir string) { then(t, dir) })
			if _, err := e.m.Prepare(t.Context(), e.req); err != nil {
				t.Fatal(err)
			}
			e.clean(t)
			if got := e.committed(t, "keep.go"); got != "package main\n\n// kept\n" {
				t.Fatalf("keep.go on the branch: %q", got)
			}
			if got := e.committed(t, "main.go"); got != "package main\n\n// task\n" {
				t.Fatalf("main.go on the branch: %q", got)
			}
			mirror := e.m.Store.MirrorPath("acme", "api")
			if s := git(t, mirror, "ls-tree", "--name-only", "refs/heads/"+e.branch); strings.Contains(s, "other.go") {
				t.Fatalf("a file of the dropped merge is on the branch: %s", s)
			}
			ref := git(t, mirror, "for-each-ref", "--format=%(refname)", "refs/kindevai/rescue")
			if ref == "" || !strings.Contains(e.log.String(), ref) {
				t.Fatalf("the log does not name %q:\n%s", ref, e.log)
			}
			if name == "resolved and staged" && git(t, mirror, "show", ref+":main.go") != "package main\n\n// resolved" {
				t.Fatal("the resolution is not under the rescue ref")
			}
		})
	}
}

// nestedRepo is a repository without a commit inside the worktree: git cannot add it, so nothing can be saved.
func nestedRepo(t *testing.T) func(string) {
	return func(dir string) {
		git(t, dir, "init", "-q", "vendorx")
		write(t, filepath.Join(dir, "vendorx", "f.go"), "package vendorx\n")
	}
}

// intact fails when the worktree lost a file or the branch moved.
func (e *reuseEnv) intact(t *testing.T, head string) {
	t.Helper()
	for name, want := range map[string]string{"main.go": unsavedWork, filepath.Join("vendorx", "f.go"): "package vendorx\n"} {
		if b, err := os.ReadFile(filepath.Join(e.dir, name)); err != nil || string(b) != want {
			t.Fatalf("%s: %q %v", name, b, err)
		}
	}
	if got := git(t, e.m.Store.MirrorPath("acme", "api"), "rev-parse", "refs/heads/"+e.branch); got != head {
		t.Fatalf("the branch moved to %s", got)
	}
}

// KIN-635: work git cannot save does not stop the step for good: a plain attempt starts on the worktree as it is, so
// its agent can repair it; one that would merge or drop the worktree at its end is refused, with the cause, and
// nothing is touched.
func TestWorkThatCannotBeSavedBlocksOnlyMergeAndReadOnlyAttempts(t *testing.T) {
	t.Parallel()
	e := reused(t, false, map[string]string{"main.go": unsavedWork}, nestedRepo(t))
	head := git(t, e.m.Store.MirrorPath("acme", "api"), "rev-parse", "refs/heads/"+e.branch)
	for i, r := range []app.Request{{Merge: true}, {ReadOnly: true}} {
		req := e.req
		req.Fence, req.Merge, req.ReadOnly = int64(3+i), r.Merge, r.ReadOnly
		if _, err := e.m.Prepare(t.Context(), req); err == nil || !strings.Contains(err.Error(), "vendorx") {
			t.Fatalf("merge %v read-only %v: %v", r.Merge, r.ReadOnly, err)
		}
		e.intact(t, head)
	}
	req := e.req
	req.Fence = 5
	if _, err := e.m.Prepare(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	e.intact(t, head)
	if !strings.Contains(e.log.String(), "vendorx") {
		t.Fatalf("no warning:\n%s", e.log)
	}
}

// KIN-635: the same repository does not stop a leftover merge from being dropped.
func TestANestedRepositoryDoesNotStopDroppingALeftoverMerge(t *testing.T) {
	t.Parallel()
	e := reused(t, true, nil, nestedRepo(t))
	if _, err := e.m.Prepare(t.Context(), e.req); err != nil {
		t.Fatal(err)
	}
	e.clean(t)
	if _, err := os.Stat(filepath.Join(e.dir, "vendorx", "f.go")); err != nil {
		t.Fatal(err)
	}
}
