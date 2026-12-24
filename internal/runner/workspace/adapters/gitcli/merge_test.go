package gitcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// advanceDev commits files to the remote's dev branch as another task's merge would, and returns the new dev head.
func advanceDev(t *testing.T, e env, message string, files map[string]string) string {
	t.Helper()
	remote := strings.TrimPrefix(e.git.URL("acme/api"), "file://")
	clone := t.TempDir()
	sh(t, clone, "clone", "-q", "-b", "dev", remote, ".")
	for name, content := range files {
		write(t, filepath.Join(clone, name), content)
	}
	sh(t, clone, "add", "-A")
	sh(t, clone, "commit", "-q", "-m", message)
	sh(t, clone, "push", "-q", "origin", "dev")
	return sh(t, clone, "rev-parse", "HEAD")
}

// mergeEnv: the step's branch changed README.md, then dev changed it too (and added dev.txt). It returns the worktree's
// admin dir, the branch head before the merge and the new dev head, with the worktree checked out on the branch.
func mergeEnv(t *testing.T, devFiles map[string]string) (e env, admin, before, tip string) {
	t.Helper()
	e = newEnv(t)
	before = workOn(t, e, "feature/KIN-1--s1")
	tip = advanceDev(t, e, "KIN-2: other task", devFiles)
	ctx := t.Context()
	sha, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	if err != nil || sha != tip {
		t.Fatalf("fetch: %s %v", sha, err)
	}
	if _, admin, err = e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha); err != nil {
		t.Fatal(err)
	}
	return e, admin, before, tip
}

// KIN-389: dev is merged into the step's branch (never rebased); the conflict stays in the worktree with both sides
// and the base, an unresolved file is reported, and once resolved the merge commit has both parents.
func TestMergeLeavesConflictsAndConcludesTheResolution(t *testing.T) {
	t.Parallel()
	e, admin, before, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n", "dev.txt": "new on dev\n"})
	ctx := t.Context()
	conflicts, err := e.git.Merge(ctx, admin, e.wt, tip)
	if err != nil || len(conflicts) != 1 || conflicts[0].Path != "README.md" || conflicts[0].Binary || conflicts[0].Lines < 5 {
		t.Fatalf("conflicts %+v, err %v", conflicts, err)
	}
	b, _ := os.ReadFile(filepath.Join(e.wt, "README.md"))
	for _, want := range []string{"<<<<<<<", "changed", "||||||| ", "hello", "from dev", ">>>>>>>"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("README.md lacks %q:\n%s", want, b)
		}
	}
	if !e.git.Merging(ctx, admin) {
		t.Fatal("no merge in progress")
	}
	if got, err := e.git.Unresolved(ctx, admin, e.wt, []string{"README.md"}); err != nil || !slices.Equal(got, []string{"README.md"}) {
		t.Fatalf("unresolved %v %v", got, err)
	}
	text, err := e.git.MergeContext(ctx, admin, e.wt, []string{"README.md"}, 1<<16)
	if err != nil || !strings.Contains(text, "KIN-2: other task") || !strings.Contains(text, "work") || !strings.Contains(text, "<<<<<<<") {
		t.Fatalf("context %v:\n%s", err, text)
	}
	write(t, filepath.Join(e.wt, "README.md"), "changed and from dev\n")
	if got, err := e.git.Unresolved(ctx, admin, e.wt, []string{"README.md"}); err != nil || len(got) != 0 {
		t.Fatalf("unresolved after the edit %v %v", got, err)
	}
	if err := e.git.ConcludeMerge(ctx, admin, e.wt, "Merge dev into feature/KIN-1--s1", testWho); err != nil {
		t.Fatal(err)
	}
	head, _ := e.git.Head(ctx, admin)
	if parents := sh(t, e.wt, "log", "-1", "--format=%P", head); parents != before+" "+tip {
		t.Fatalf("parents %q, want %s %s", parents, before, tip)
	}
	if !e.git.Contains(ctx, admin, tip, head) || !e.git.Contains(ctx, admin, before, head) || e.git.Merging(ctx, admin) {
		t.Fatal("the merge commit does not contain both sides")
	}
	if _, err := os.Stat(filepath.Join(e.wt, "dev.txt")); err != nil {
		t.Fatal("dev's new file is missing")
	}
}

// KIN-389: an unresolved merge is dropped and the branch is set back, whatever the agent committed or added.
func TestAbortMergeSetsTheBranchBack(t *testing.T) {
	t.Parallel()
	e, admin, before, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n", "dev.txt": "new on dev\n"})
	ctx := t.Context()
	if _, err := e.git.Merge(ctx, admin, e.wt, tip); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.wt, "junk.txt"), "left by the agent\n")
	if err := e.git.AbortMerge(ctx, admin, e.wt, before); err != nil {
		t.Fatal(err)
	}
	if head, _ := e.git.Head(ctx, admin); head != before || e.git.Merging(ctx, admin) {
		t.Fatalf("head %s merging %v, want %s", head, e.git.Merging(ctx, admin), before)
	}
	for _, f := range []string{"dev.txt", "junk.txt"} {
		if _, err := os.Stat(filepath.Join(e.wt, f)); err == nil {
			t.Fatalf("%s survived", f)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(e.wt, "README.md")); string(b) != "changed\n" {
		t.Fatalf("README.md %q", b)
	}
}

// KIN-389: a merge without conflicts is left in progress for the agent to check and concluded at the end.
func TestCleanMergeConcludes(t *testing.T) {
	t.Parallel()
	e, admin, _, tip := mergeEnv(t, map[string]string{"dev.txt": "new on dev\n"})
	ctx := t.Context()
	conflicts, err := e.git.Merge(ctx, admin, e.wt, tip)
	if err != nil || len(conflicts) != 0 || !e.git.Merging(ctx, admin) {
		t.Fatalf("conflicts %v err %v", conflicts, err)
	}
	if err := e.git.ConcludeMerge(ctx, admin, e.wt, "Merge dev", testWho); err != nil {
		t.Fatal(err)
	}
	head, _ := e.git.Head(ctx, admin)
	if !e.git.Contains(ctx, admin, tip, head) {
		t.Fatal("dev is not in the branch")
	}
}

// KIN-389: a binary conflict holds no text the agent could resolve: it is marked, and unresolved until staged.
func TestBinaryConflictIsMarked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	sha, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	if err != nil {
		t.Fatal(err)
	}
	_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", sha)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.wt, "logo.png"), "PNG\x00ours")
	if _, err := e.git.Snapshot(ctx, admin, e.wt, "logo", testWho); err != nil {
		t.Fatal(err)
	}
	tip := advanceDev(t, e, "dev logo", map[string]string{"logo.png": "PNG\x00theirs"})
	if _, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	conflicts, err := e.git.Merge(ctx, admin, e.wt, tip)
	if err != nil || len(conflicts) != 1 || !conflicts[0].Binary {
		t.Fatalf("conflicts %+v err %v", conflicts, err)
	}
	if got, _ := e.git.Unresolved(ctx, admin, e.wt, []string{"logo.png"}); !slices.Equal(got, []string{"logo.png"}) {
		t.Fatalf("unresolved %v", got)
	}
}

// KIN-389: commit ids are checked before git runs.
func TestMergeRefusesBadCommits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if _, err := e.git.Merge(t.Context(), e.mirror, e.wt, "--upload-pack=x"); err == nil {
		t.Fatal("a bad commit id was merged")
	}
	if err := e.git.AbortMerge(t.Context(), e.mirror, e.wt, "HEAD~1"); err == nil {
		t.Fatal("a bad reset target was accepted")
	}
}

// KIN-389 (review): deleting the file resolves a modify/delete conflict; it is not reported unresolved.
func TestDeletedFileResolvesAModifyDeleteConflict(t *testing.T) {
	t.Parallel()
	e, admin, _, _ := mergeEnv(t, map[string]string{"dev.txt": "new on dev\n"})
	ctx := t.Context()
	// The branch changes old.txt while dev deletes it.
	remote := strings.TrimPrefix(e.git.URL("acme/api"), "file://")
	write(t, filepath.Join(e.wt, "old.txt"), "changed on the branch\n")
	before, err := e.git.Snapshot(ctx, admin, e.wt, "change old", testWho)
	if err != nil {
		t.Fatal(err)
	}
	clone := t.TempDir()
	sh(t, clone, "clone", "-q", "-b", "dev", remote, ".")
	sh(t, clone, "rm", "-q", "old.txt")
	sh(t, clone, "commit", "-q", "-m", "drop old")
	sh(t, clone, "push", "-q", "origin", "dev")
	tip2, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
	if err != nil {
		t.Fatal(err)
	}
	conflicts, err := e.git.Merge(ctx, admin, e.wt, tip2)
	if err != nil || len(conflicts) != 1 || conflicts[0].Path != "old.txt" {
		t.Fatalf("conflicts %+v err %v (before %s)", conflicts, err, before)
	}
	if err := os.Remove(filepath.Join(e.wt, "old.txt")); err != nil {
		t.Fatal(err)
	}
	if got, err := e.git.Unresolved(ctx, admin, e.wt, []string{"old.txt"}); err != nil || len(got) != 0 {
		t.Fatalf("unresolved %v %v", got, err)
	}
}

// KIN-635: the rescue refs of a worktree do not pile up.
func TestOnlyTheLastRescuesOfAWorktreeAreKept(t *testing.T) {
	t.Parallel()
	e, admin, _, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n"})
	for range maxRescues + 2 {
		if _, err := e.git.Merge(t.Context(), admin, e.wt, tip); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(e.wt, "note.txt"), time.Now().String())
		d, err := e.git.Settle(t.Context(), admin, e.wt)
		if err != nil || d.Ref == "" {
			t.Fatalf("%+v %v", d, err)
		}
		if got := sh(t, e.mirror, "for-each-ref", "--format=%(refname)", d.Ref); got != d.Ref {
			t.Fatalf("the new rescue %s is gone", d.Ref)
		}
		sh(t, e.wt, "reset", "-q", "--hard") // what was put back, so the next merge starts
	}
	if refs := strings.Fields(sh(t, e.mirror, "for-each-ref", "--format=%(refname)", "refs/kindevai/rescue")); len(refs) != maxRescues {
		t.Fatalf("%d rescue refs", len(refs))
	}
}

// KIN-635: a deletion outside the merge is kept too.
func TestSettleKeepsADeletionOutsideTheMerge(t *testing.T) {
	t.Parallel()
	e, admin, _, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n"})
	if _, err := e.git.Merge(t.Context(), admin, e.wt, tip); err != nil {
		t.Fatal(err)
	}
	sh(t, e.wt, "rm", "-q", "old.txt")
	d, err := e.git.Settle(t.Context(), admin, e.wt)
	if err != nil || !d.Restored {
		t.Fatalf("%+v %v", d, err)
	}
	if got := sh(t, e.wt, "status", "--porcelain"); got != "D  old.txt" {
		t.Fatalf("status %q", got)
	}
}

// KIN-635: unmerged paths without a merge in progress: what the merge touched cannot be told, so nothing is put back.
func TestSettleGuessesNothingWithoutAMergeHead(t *testing.T) {
	t.Parallel()
	e, admin, _, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n"})
	if _, err := e.git.Merge(t.Context(), admin, e.wt, tip); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(admin, "MERGE_HEAD")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.wt, "old.txt"), "edited\n")
	d, err := e.git.Settle(t.Context(), admin, e.wt)
	if err != nil || d.Ref == "" || d.Restored {
		t.Fatalf("%+v %v", d, err)
	}
	if got := sh(t, e.wt, "status", "--porcelain"); got != "" {
		t.Fatalf("status %q", got)
	}
	if got := sh(t, e.mirror, "show", d.Ref+":old.txt"); got != "edited" {
		t.Fatalf("rescued %q", got)
	}
}

// KIN-635: a changed tracked file git cannot read would be overwritten unsaved: nothing is dropped.
func TestSettleDropsNothingWhenATrackedFileCannotBeKept(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	e, admin, _, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n"})
	if _, err := e.git.Merge(t.Context(), admin, e.wt, tip); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(e.wt, "old.txt")
	write(t, p, "edited\n")
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
	d, err := e.git.Settle(t.Context(), admin, e.wt)
	if err == nil || d.Ref != "" || !e.git.Merging(t.Context(), admin) {
		t.Fatalf("%+v %v", d, err)
	}
}

// KIN-635: resolutions that leave a path as the branch had it in git's own three-way merge (a binary conflict resolved
// to theirs, a modify/delete resolved by deleting) are still the merge's: they are not put back after it is dropped.
func TestSettlePutsNoResolutionOfTheMergeBack(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		dev     func(t *testing.T, clone string) // what dev does to both.dat after the branch changed it
		resolve func(t *testing.T, wt string)
	}{
		"binary conflict resolved to theirs": {
			dev: func(t *testing.T, clone string) { write(t, filepath.Join(clone, "both.dat"), "a\x00theirs") },
			resolve: func(t *testing.T, wt string) {
				sh(t, wt, "checkout", "-q", "--theirs", "--", "both.dat")
				sh(t, wt, "add", "both.dat")
			},
		},
		"modify/delete resolved by deleting": {
			dev:     func(t *testing.T, clone string) { sh(t, clone, "rm", "-q", "both.dat") },
			resolve: func(t *testing.T, wt string) { sh(t, wt, "rm", "-q", "-f", "both.dat") },
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			ctx := t.Context()
			advanceDev(t, e, "add both.dat", map[string]string{"both.dat": "a\x00base"})
			fetch := func() string {
				sha, err := e.git.FetchBase(ctx, e.mirror, "acme/api", "dev", app.Token{})
				if err != nil {
					t.Fatal(err)
				}
				return sha
			}
			_, admin, err := e.git.AddWorktree(ctx, e.mirror, e.wt, "feature/KIN-1--s1", fetch())
			if err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(e.wt, "both.dat"), "a\x00ours")
			head, err := e.git.Snapshot(ctx, admin, e.wt, "work", testWho)
			if err != nil {
				t.Fatal(err)
			}
			clone := t.TempDir()
			sh(t, clone, "clone", "-q", "-b", "dev", strings.TrimPrefix(e.git.URL("acme/api"), "file://"), ".")
			c.dev(t, clone)
			sh(t, clone, "add", "-A")
			sh(t, clone, "commit", "-q", "-m", "other task")
			sh(t, clone, "push", "-q", "origin", "dev")
			if conflicts, err := e.git.Merge(ctx, admin, e.wt, fetch()); err != nil || len(conflicts) != 1 {
				t.Fatalf("%+v %v", conflicts, err)
			}
			c.resolve(t, e.wt)
			d, err := e.git.Settle(ctx, admin, e.wt)
			if err != nil || !d.Restored {
				t.Fatalf("%+v %v", d, err)
			}
			if got := sh(t, e.wt, "status", "--porcelain"); got != "" {
				t.Fatalf("the dropped resolution is back: %q", got)
			}
			if got := sh(t, e.wt, "rev-parse", "HEAD"); got != head {
				t.Fatalf("HEAD %s", got)
			}
		})
	}
}

// KIN-635: a file rewritten with the same size in the second it was added ("racy git") is told apart only by the
// index's own time: the copy the rescue works with keeps it, or the new content is not kept and then reset away.
func TestSettleKeepsAFileRewrittenInTheSecondItWasAdded(t *testing.T) {
	t.Parallel()
	e, admin, _, tip := mergeEnv(t, map[string]string{"README.md": "from dev\n"})
	ctx := t.Context()
	sh(t, e.mirror, "config", "core.trustctime", "false") // else the change time alone tells
	if _, err := e.git.Merge(ctx, admin, e.wt, tip); err != nil {
		t.Fatal(err)
	}
	p, then := filepath.Join(e.wt, "old.txt"), time.Now().Add(-time.Hour).Truncate(time.Second)
	at := func(path string) {
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
	}
	write(t, p, "aaaa\n")
	at(p)
	sh(t, e.wt, "add", "old.txt")
	write(t, p, "bbbb\n")
	at(p)
	at(filepath.Join(admin, "index"))
	d, err := e.git.Settle(ctx, admin, e.wt)
	if err != nil {
		t.Fatal(err)
	}
	if got := sh(t, e.mirror, "show", d.Ref+":old.txt"); got != "bbbb" {
		t.Fatalf("rescued %q", got)
	}
}
