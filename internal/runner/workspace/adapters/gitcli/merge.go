package gitcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Merging the integration branch into a work branch (KIN-389). The merge runs in the attempt's worktree with the
// same isolated configuration as every other command (no hooks, no external drivers: the repository's config and
// attributes are untrusted), never rebases and never touches the remote.

var _ app.Merger = (*Git)(nil)

// mergeConfig: diff3 markers show the merge base too, so the agent sees what each side changed; rerere never
// replays a resolution recorded elsewhere.
var mergeConfig = []string{"-c", "merge.conflictStyle=diff3", "-c", "rerere.enabled=false", "-c", "merge.renames=true",
	"-c", "user.name=" + domain.NeutralIdentity.Name, "-c", "user.email=" + domain.NeutralIdentity.Email} // no commit is made

// Merge implements app.Merger: git merge --no-ff --no-commit of commit into the worktree's branch. A merge without
// conflicts is left unconcluded as well (the agent checks it and the attempt's end commits it). A commit the branch
// already contains merges nothing.
func (g *Git) Merge(ctx context.Context, admin, dir, commit string) ([]domain.Conflict, error) {
	if err := checkSHA(commit); err != nil {
		return nil, err
	}
	args := append(append([]string{}, mergeConfig...), "merge", "--quiet", "--no-ff", "--no-commit", "--no-edit",
		"--no-verify", "--no-gpg-sign", "--end-of-options", commit)
	_, err := g.worktreeRun(ctx, admin, dir, args...)
	var ee *exec.ExitError
	if err != nil && (!errors.As(err, &ee) || ee.ExitCode() != 1) {
		return nil, fmt.Errorf("merging %s: %w", commit, err)
	}
	paths, uerr := g.unmerged(ctx, admin, dir)
	if uerr != nil {
		return nil, uerr
	}
	if err != nil && len(paths) == 0 {
		return nil, fmt.Errorf("merging %s: %w", commit, err) // failed for another reason (an untracked file in the way)
	}
	out := make([]domain.Conflict, 0, len(paths))
	for _, p := range paths {
		b, _ := readBounded(dir, p)
		out = append(out, domain.MeasureConflict(p, b))
	}
	return out, nil
}

// unmerged lists the worktree's unmerged index paths.
func (g *Git) unmerged(ctx context.Context, admin, dir string) ([]string, error) {
	out, err := g.worktreeRun(ctx, admin, dir, "diff", "--name-only", "-z", "--diff-filter=U", "--no-ext-diff")
	if err != nil {
		return nil, err
	}
	return domain.ParseZList(out), nil
}

// readBounded reads a worktree file through dir as a root (no symlink, in the file's path or as the file, leads out of
// it), at most one byte past the measuring bound (a larger file counts as binary). exists is false for a path that is
// gone; anything else unreadable (a link, a directory) reads as one NUL byte: no text.
func readBounded(dir, rel string) (content []byte, exists bool) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return []byte{0}, true
	}
	defer root.Close()
	name := filepath.FromSlash(rel)
	fi, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if err != nil || !fi.Mode().IsRegular() {
		return []byte{0}, true
	}
	f, err := root.Open(name)
	if err != nil {
		return []byte{0}, true
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, domain.MaxConflictFileBytes+1))
	if err != nil {
		return []byte{0}, true
	}
	return b, true
}

// Merging implements app.Merger: whether a merge is in progress in the worktree.
func (g *Git) Merging(ctx context.Context, admin string) bool {
	_, err := g.worktreeRun(ctx, admin, "", "rev-parse", "--verify", "--quiet", "MERGE_HEAD^{commit}")
	return err == nil
}

// Unresolved implements app.Merger: of files, those whose worktree content still holds a conflict region, and those
// git still has unmerged while its merge is in progress that are binary and still there: nothing in such a file tells
// a resolution apart, so only staging it (git add) resolves it. A deleted file is a resolution (of a modify/delete
// conflict); the attempt's end stages it.
func (g *Git) Unresolved(ctx context.Context, admin, dir string, files []string) ([]string, error) {
	unmerged := map[string]bool{}
	if g.Merging(ctx, admin) {
		paths, err := g.unmerged(ctx, admin, dir)
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			unmerged[p] = true
		}
	}
	var out []string
	for _, f := range files {
		b, exists := readBounded(dir, f)
		if exists && (domain.HasConflictMarkers(b) || unmerged[f] && domain.HasNUL(b)) {
			out = append(out, f)
		}
	}
	return out, nil
}

// ConcludeMerge implements app.Merger: a merge still in progress is committed as the merge commit (everything in the
// worktree staged, the same tree as before allowed).
func (g *Git) ConcludeMerge(ctx context.Context, admin, dir, message string, who domain.Identity) error {
	if !g.Merging(ctx, admin) {
		return nil
	}
	if _, err := g.worktreeRun(ctx, admin, dir, "add", "--all"); err != nil {
		return err
	}
	_, err := g.worktreeRunAs(ctx, admin, dir, who, nil, "commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", message)
	return err
}

// AbortMerge implements app.Merger: the merge in progress is dropped and the worktree's branch set back to head (the
// work branch before the merge), whatever the agent committed or added on top.
func (g *Git) AbortMerge(ctx context.Context, admin, dir, head string) error {
	if err := checkSHA(head); err != nil {
		return err
	}
	if g.Merging(ctx, admin) {
		_, _ = g.worktreeRun(ctx, admin, dir, "merge", "--abort") // best effort: the hard reset below restores the state
	}
	// head is a checked commit id (git reset takes no --end-of-options after its options).
	if _, err := g.worktreeRun(ctx, admin, dir, "reset", "--quiet", "--hard", head); err != nil {
		return err
	}
	_, err := g.worktreeRun(ctx, admin, dir, "clean", "-f", "-d", "-q") // what the attempt added; ignored files stay
	return err
}

// Settle implements app.Settler: a merge in progress and unmerged paths (the worktree's HEAD stays) are dropped, after
// every file as it is has been committed under refs/kindevai/rescue/, so nothing is lost. A merge is aborted, which
// keeps the uncommitted changes to files it did not touch.
func (g *Git) Settle(ctx context.Context, admin, dir string) error {
	merging := g.Merging(ctx, admin)
	paths, err := g.unmerged(ctx, admin, dir)
	if err != nil || !merging && len(paths) == 0 {
		return err
	}
	if err := g.rescue(ctx, admin, dir, merging); err != nil {
		return fmt.Errorf("keeping the half-done merge: %w", err)
	}
	if merging {
		if _, err := g.worktreeRun(ctx, admin, dir, "merge", "--abort"); err == nil {
			return nil
		}
	}
	_, err = g.worktreeRun(ctx, admin, dir, "reset", "--quiet", "--hard", "HEAD")
	return err
}

// rescue commits the worktree's files as they are (conflict markers included) to a ref of its own, through a separate
// index: the worktree, its index and its branch stay as they are.
func (g *Git) rescue(ctx context.Context, admin, dir string, merging bool) error {
	index := filepath.Join(admin, "kindevai-rescue.index")
	defer func() { _ = os.Remove(index) }()
	_ = os.Remove(index + ".lock") // of a runner killed here: only the writer lock's holder uses this index
	env := []string{"GIT_DIR=" + admin, "GIT_WORK_TREE=" + dir, "GIT_INDEX_FILE=" + index}
	for _, args := range [][]string{{"read-tree", "HEAD"}, {"add", "--all"}} {
		if _, err := g.run(ctx, env, nil, args...); err != nil {
			return err
		}
	}
	out, err := g.run(ctx, env, nil, "write-tree")
	if err != nil {
		return err
	}
	tree := strings.TrimSpace(string(out))
	if err := checkSHA(tree); err != nil {
		return err
	}
	args := []string{"commit-tree", "-m", "kindevai: files of a half-done merge", "-p", "HEAD"}
	if merging {
		args = append(args, "-p", "MERGE_HEAD")
	}
	out, err = g.worktreeRunAs(ctx, admin, dir, domain.NeutralIdentity, nil, append(args, tree)...)
	if err != nil {
		return err
	}
	commit := strings.TrimSpace(string(out))
	if err := checkSHA(commit); err != nil {
		return err
	}
	_, err = g.worktreeRun(ctx, admin, dir, "update-ref", "refs/kindevai/rescue/"+filepath.Base(admin)+"/"+commit, commit)
	return err
}

// Contains implements app.Merger: whether head contains commit.
func (g *Git) Contains(ctx context.Context, admin, commit, head string) bool {
	if checkSHA(commit) != nil || checkSHA(head) != nil {
		return false
	}
	_, err := g.worktreeRun(ctx, admin, "", "merge-base", "--is-ancestor", "--end-of-options", commit, head)
	return err == nil
}

// MergeContext implements app.Merger: for the agent's prompt, the commits each side made to the conflicted files
// since the merge base and the worktree's combined diff of them, at most limit bytes in all (untrusted text).
func (g *Git) MergeContext(ctx context.Context, admin, dir string, files []string, limit int) (string, error) {
	if len(files) == 0 || !g.Merging(ctx, admin) {
		return "", nil
	}
	var b strings.Builder
	// Literal pathspecs: a conflicted file named like a glob or with pathspec magic names only itself.
	paths := append([]string{"--"}, files[:min(len(files), domain.MaxConflicts)]...)
	side := func(title, rng string) error {
		out, err := g.worktreeRun(ctx, admin, dir, append([]string{"--literal-pathspecs", "log", "--no-color", "--format=%h %an: %s", "-n", "50",
			rng}, paths...)...)
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "### %s\n%s\n", title, strings.TrimSpace(string(out)))
		return nil
	}
	if err := side("Commits of this step's branch to these files", "MERGE_HEAD..HEAD"); err != nil {
		return "", err
	}
	if err := side("Commits of the integration branch to these files (the other side)", "HEAD..MERGE_HEAD"); err != nil {
		return "", err
	}
	out, err := g.worktreeRun(ctx, admin, dir, append([]string{"--literal-pathspecs", "diff", "--no-color", "--no-ext-diff", "--no-textconv"},
		paths...)...)
	if err != nil && !strings.Contains(err.Error(), "output too large") {
		return "", err
	}
	b.WriteString("### Combined diff of the conflicted files (conflict markers included)\n")
	b.Write(out)
	s := b.String()
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "") + "\n… (cut: read the files in the working directory)\n"
	}
	return s, nil
}
