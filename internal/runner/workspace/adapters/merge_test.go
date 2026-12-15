package adapters_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/scan"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// mergeRepo: a remote whose dev has main.go; the step's branch feature/KIN-7--s1 changed main.go and was published,
// then another task's merge changed main.go on dev and added other.go. It returns the manager, the published head
// and the new dev head.
func mergeRepo(t *testing.T) (m *app.Manager, remote, published, dev string) {
	t.Helper()
	remotes, src := t.TempDir(), t.TempDir()
	git(t, src, "init", "-q", "-b", "dev")
	write(t, filepath.Join(src, "main.go"), "package main\n")
	git(t, src, "add", "-A")
	git(t, src, "commit", "-q", "-m", "init")
	remote = filepath.Join(remotes, "acme", "api.git")
	git(t, remotes, "clone", "-q", "--bare", src, remote)
	g, err := gitcli.New("file://"+remotes, nil)
	if err != nil {
		t.Fatal(err)
	}
	m = &app.Manager{Git: g, Scanner: scan.Scanner{}, Store: fsstore.Store{DataDir: t.TempDir()}}
	ctx := t.Context()
	p, err := m.Prepare(ctx, app.Request{Step: "s1", Fence: 1, Task: "KIN-7", Repository: "acme/api", Base: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(p.Dir, "main.go"), "package main\n\n// task\n")
	res, err := m.Finish(ctx, "s1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Push(ctx, app.PushRequest{Step: "s1", Task: "KIN-7", Repository: "acme/api", Head: res.HeadSHA}); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	git(t, other, "clone", "-q", "-b", "dev", remote, ".")
	write(t, filepath.Join(other, "main.go"), "package main\n\n// other task\n")
	write(t, filepath.Join(other, "other.go"), "package main\n")
	git(t, other, "add", "-A")
	git(t, other, "commit", "-q", "-m", "KIN-8: other task")
	git(t, other, "push", "-q", "origin", "dev")
	return m, remote, res.HeadSHA, git(t, other, "rev-parse", "HEAD")
}

// KIN-389: a conflict resolution's attempt merges dev's head into the published branch, reports the conflict, gives
// its agent both sides, and ends with a merge commit that pushes as a fast-forward; its changes are reported
// against dev's head, so only the step's own work (and the resolution) count for its scope.
func TestMergeRoundResolvesAndPushesFastForward(t *testing.T) {
	t.Parallel()
	m, remote, published, dev := mergeRepo(t)
	ctx := t.Context()
	p, err := m.Prepare(ctx, app.Request{Step: "s1", Fence: 2, Task: "KIN-7", Repository: "acme/api", Base: "dev",
		BranchHead: published, Merge: true})
	if err != nil {
		t.Fatal(err)
	}
	if p.BaseSHA != dev || p.Merge == nil || p.Merge.Into != dev || p.Merge.Total != 1 || p.Merge.Conflicts[0].Path != "main.go" {
		t.Fatalf("%+v %+v", p, p.Merge)
	}
	text, err := m.MergeContext(ctx, "s1", 2, 1<<16)
	if err != nil || !strings.Contains(text, "KIN-8: other task") {
		t.Fatalf("%v\n%s", err, text)
	}
	write(t, filepath.Join(p.Dir, "main.go"), "package main\n\n// task\n// other task\n")
	res, err := m.Finish(ctx, "s1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Merge == nil || res.Merge.Into != dev || len(res.Merge.Unresolved) != 0 || res.BaseSHA != dev ||
		res.Total != 1 || res.Files[0].Path != "main.go" {
		t.Fatalf("%+v %+v", res, res.Merge)
	}
	if _, err := m.Push(ctx, app.PushRequest{Step: "s1", Task: "KIN-7", Repository: "acme/api", Head: res.HeadSHA}); err != nil {
		t.Fatalf("push (fast-forward): %v", err)
	}
	if got := git(t, remote, "log", "-1", "--format=%P", "refs/heads/feature/KIN-7--s1"); got != published+" "+dev {
		t.Fatalf("parents %q", got)
	}
}

// KIN-389: conflicts left unresolved are never kept: the merge is dropped, the branch stays at the published head and
// the attempt reports which files are still unresolved (and no changes).
func TestMergeRoundLeftUnresolvedIsDropped(t *testing.T) {
	t.Parallel()
	m, _, published, _ := mergeRepo(t)
	ctx := t.Context()
	p, err := m.Prepare(ctx, app.Request{Step: "s1", Fence: 2, Task: "KIN-7", Repository: "acme/api", Base: "dev",
		BranchHead: published, Merge: true})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(p.Dir, "notes.txt"), "half done\n")
	res, err := m.Finish(ctx, "s1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Merge == nil || res.Merge.Into != "" || !slices.Equal(res.Merge.Unresolved, []string{"main.go"}) ||
		res.HeadSHA != published || res.Total != 0 {
		t.Fatalf("%+v %+v", res, res.Merge)
	}
	if _, err := os.Stat(p.Dir); err == nil {
		t.Fatal("worktree kept")
	}
}

// KIN-389 (review): an agent that drops the merge itself keeps nothing: the branch is set back to the published head
// and the outcome names no merged commit.
func TestMergeRoundDroppedByTheAgentKeepsNothing(t *testing.T) {
	t.Parallel()
	m, _, published, _ := mergeRepo(t)
	ctx := t.Context()
	p, err := m.Prepare(ctx, app.Request{Step: "s1", Fence: 2, Task: "KIN-7", Repository: "acme/api", Base: "dev",
		BranchHead: published, Merge: true})
	if err != nil {
		t.Fatal(err)
	}
	git(t, p.Dir, "merge", "--abort")
	write(t, filepath.Join(p.Dir, "main.go"), "package main\n\n// rewritten\n")
	git(t, p.Dir, "commit", "-q", "-am", "agent's own commit")
	res, err := m.Finish(ctx, "s1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Merge == nil || res.Merge.Into != "" || len(res.Merge.Unresolved) != 0 || res.HeadSHA != published {
		t.Fatalf("%+v %+v", res, res.Merge)
	}
}
