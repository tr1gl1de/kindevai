//go:build unix

package cliagent

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// AC (KIN-488): outside the bypass, Claude's git is pinned to the worktree's administrative directory — the pinned git,
// in the attempt's state directory, comes first on the CLI's PATH — while GIT_DIR and GIT_WORK_TREE are never exported
// to the CLI and what it runs; the bypass, Codex and a run without a worktree of git's are unchanged.
func TestClaudeGitPinnedToTheWorktreeOutsideTheBypass(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	f := newFixture(t)
	admin := filepath.Join(filepath.Dir(f.workdir), "mirror.git", "worktrees", "ws")
	cases := []struct {
		name    string
		dialect Dialect
		perms   domain.Permissions
		gitDir  string
		pinned  bool
	}{
		{"claude safe", Claude{}, domain.PermissionsSafe, admin, true},
		{"claude read-only", Claude{}, domain.PermissionsReadOnly, admin, true},
		{"claude bypass", Claude{}, domain.PermissionsBypass, admin, false},
		{"claude without a git directory", Claude{}, domain.PermissionsSafe, "", false},
		{"codex", Codex{}, domain.PermissionsSafe, admin, false},
	}
	for _, c := range cases {
		state := t.TempDir()
		a := f.adapter(c.dialect)
		g := &Agents{Adapters: map[string]*Adapter{c.dialect.Name(): a}}
		req := f.request(c.dialect.Name())
		req.GitDir = c.gitDir
		if c.perms == domain.PermissionsBypass {
			req.BypassPermissions = true
		}
		cmd, err := g.Prepare(state, req, "hello", c.perms)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		bin := filepath.Join(state, GitPinDir)
		path := envValue(cmd.Env, "PATH")
		if got := strings.HasPrefix(path, bin+":"); got != c.pinned {
			t.Errorf("%s: pinned = %v: PATH %q", c.name, got, path)
		}
		if strings.Count(strings.Join(cmd.Env, "\n"), "\nPATH=")+boolInt(strings.HasPrefix(cmd.Env[0], "PATH=")) != 1 {
			t.Errorf("%s: PATH set more than once: %q", c.name, cmd.Env)
		}
		if envValue(cmd.Env, "GIT_DIR") != "" || envValue(cmd.Env, "GIT_WORK_TREE") != "" {
			t.Errorf("%s: exported: %q", c.name, cmd.Env)
		}
		fi, err := os.Stat(filepath.Join(bin, "git"))
		if c.pinned && (err != nil || fi.Mode().Perm() != 0o700) {
			t.Errorf("%s: pinned git %v %v", c.name, fi, err)
		}
		if !c.pinned && err == nil {
			t.Errorf("%s: a pinned git was written", c.name)
		}
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pinnedRepo is a mirror with a linked worktree as the runner makes them (the worktree's name holds a quote and a
// space, which the pinned git keeps one word), the pinned git for it and an environment with it first on PATH.
type pinnedRepo struct {
	root, mirror, work, admin, head string
	env                             []string
}

func newPinnedRepo(t *testing.T) pinnedRepo {
	t.Helper()
	root := t.TempDir()
	r := pinnedRepo{root: root, mirror: filepath.Join(root, "mirror.git"), work: filepath.Join(root, "it's ws")}
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	gitOut(t, src, "init", "-q", "-b", "trunk")
	putFile(t, src, "sub/a.txt", "one\n")
	gitOut(t, src, "add", ".")
	gitOut(t, src, "commit", "-q", "-m", "first")
	gitOut(t, root, "clone", "-q", "--bare", src, r.mirror)
	gitOut(t, r.mirror, "worktree", "add", "-q", r.work, "trunk")
	gitfile, err := os.ReadFile(filepath.Join(r.work, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	r.admin = strings.TrimSpace(strings.TrimPrefix(string(gitfile), "gitdir: "))
	if _, err := os.Stat(filepath.Join(r.admin, "HEAD")); err != nil {
		t.Fatal(err)
	}
	r.head = gitOut(t, r.work, "rev-parse", "HEAD")
	state := filepath.Join(root, "state")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	env, _, err := pinGit(state, r.work, r.admin, append([]string{"PATH=/usr/bin:/bin", "HOME=" + root},
		append(safeGitEnv(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")...))
	if err != nil {
		t.Fatal(err)
	}
	r.env = env
	return r
}

// git runs `git` as a program the CLI runs does (found on PATH) in dir.
func (r pinnedRepo) git(dir string, extra []string, args ...string) (string, error) {
	c := exec.Command("git", args...) //nolint:noctx // a bounded local git command
	c.Dir, c.Env = dir, append(append([]string{}, r.env...), extra...)
	for _, kv := range c.Env { // exec.Command looked git up on the test's PATH: use the CLI's
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			c.Path = lookPathIn(p, "git", "")
		}
	}
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r pinnedRepo) must(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := r.git(dir, nil, args...)
	if err != nil {
		t.Fatalf("git %q in %s: %v %s", args, dir, err, out)
	}
	return out
}

// AC (KIN-488): the pinned git reads the attempt's repository from the worktree and any subdirectory of it (paths
// relative to it), and a .git file pointed at a git directory of the agent's own changes nothing: git still reads the
// mirror's administrative directory, and that directory's fsmonitor never runs.
func TestPinnedGitReadsTheWorktreeFromSubdirectories(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := newPinnedRepo(t)
	marks := filepath.Join(r.root, "marks")
	if err := os.Mkdir(marks, 0o700); err != nil {
		t.Fatal(err)
	}
	putFile(t, r.work, "sub/a.txt", "two\n")
	evil := filepath.Join(r.root, "evil.git") // what the agent would point .git at: another history, an fsmonitor
	gitOut(t, r.root, "init", "-q", "--bare", evil)
	gitOut(t, evil, "config", "core.fsmonitor", "touch "+filepath.Join(marks, "fsmonitor")+" #")
	sub := filepath.Join(r.work, "sub")
	for _, gitfile := range []string{"", "gitdir: " + evil + "\n"} {
		if gitfile != "" {
			putFile(t, r.work, ".git", gitfile)
		}
		if got := r.must(t, sub, "rev-parse", "--show-prefix"); got != "sub/" {
			t.Errorf("prefix %q", got)
		}
		if got := r.must(t, sub, "rev-parse", "HEAD"); got != r.head {
			t.Errorf("HEAD %q, want %q", got, r.head)
		}
		if got := r.must(t, sub, "status", "--short"); got != "M a.txt" { // relative to the subdirectory
			t.Errorf("status %q", got)
		}
		if got := r.must(t, sub, "diff", "--stat", "--", "a.txt"); !strings.Contains(got, "a.txt | 2 +-") {
			t.Errorf("diff %q", got)
		}
		if got := r.must(t, r.work, "log", "--format=%s"); got != "first" {
			t.Errorf("log %q", got)
		}
	}
	if es, _ := os.ReadDir(marks); len(es) > 0 {
		t.Errorf("the agent's git directory ran a program: %v", es)
	}
}

// AC (KIN-488): outside the worktree the pinned git is git itself, never the attempt's repository: in a copy of another
// repository (ReadDirs) git finds no repository; a test suite's temporary repository, outside the worktree or inside
// it, gets its own init and commits and the attempt's branch does not move; a caller's own GIT_DIR is kept.
func TestPinnedGitNeverReadsTheWorktreeFromElsewhere(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := newPinnedRepo(t)
	copyDir := filepath.Join(r.root, "reads", "acme-lib")
	putFile(t, copyDir, "x.txt", "another repository's file\n")
	if out, err := r.git(copyDir, []string{"GIT_CEILING_DIRECTORIES=" + r.root}, "rev-parse", "--is-inside-work-tree"); err == nil ||
		!strings.Contains(out, "not a git repository") {
		t.Errorf("in a copy: %q %v", out, err)
	}
	if out, err := r.git(copyDir, []string{"GIT_CEILING_DIRECTORIES=" + r.root}, "log", "-1"); err == nil || strings.Contains(out, "first") {
		t.Errorf("log in a copy: %q %v", out, err)
	}
	for _, tmp := range []string{filepath.Join(r.root, "tmp", "repo"), filepath.Join(r.work, "sub", "testdata", "repo")} {
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			t.Fatal(err)
		}
		r.must(t, tmp, "init", "-q", "-b", "scratch")
		putFile(t, tmp, "t.txt", "t\n")
		r.must(t, tmp, "add", "t.txt")
		r.must(t, tmp, "commit", "-q", "-m", "scratch commit")
		if got := r.must(t, tmp, "log", "--format=%s"); got != "scratch commit" {
			t.Errorf("%s: log %q", tmp, got)
		}
		if _, err := os.Stat(filepath.Join(tmp, ".git", "HEAD")); err != nil {
			t.Errorf("%s: not its own repository: %v", tmp, err)
		}
	}
	if got := gitOut(t, r.mirror, "rev-parse", "refs/heads/trunk"); got != r.head {
		t.Errorf("the attempt's branch moved to %s", got)
	}
	if out, err := r.git(r.work, nil, "-C", filepath.Join(r.root, "tmp", "repo"), "log", "--format=%s"); err != nil || out != "scratch commit" {
		t.Errorf("git -C: %q %v", out, err)
	}
	if out, err := r.git(r.work, nil, "-c", "core.quotePath=false", "rev-parse", "HEAD"); err != nil || out != r.head {
		t.Errorf("global options before the command: %q %v", out, err)
	}
	other := filepath.Join(r.root, "tmp", "repo", ".git")
	if out, err := r.git(r.work, []string{"GIT_DIR=" + other}, "log", "--format=%s"); err != nil || out != "scratch commit" {
		t.Errorf("a caller's GIT_DIR: %q %v", out, err)
	}
}

// AC (KIN-488 review): the git found on the runner's PATH may be invisible where the CLI runs (the strict sandbox shows
// only system directories: a git in ~/bin or linuxbrew): the pinned git then runs the next git on the PATH, never
// itself, and stays pinned.
func TestPinnedGitFallsBackWhenTheFoundGitIsGone(t *testing.T) {
	t.Parallel()
	sys, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	r := newPinnedRepo(t)
	home := filepath.Join(r.root, "homebin")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sys, filepath.Join(home, "git")); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(r.root, "state2")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	env, _, err := pinGit(state, r.work, r.admin, []string{"PATH=" + home + ":" + filepath.Dir(sys) + ":/usr/bin:/bin", "HOME=" + r.root})
	if err != nil {
		t.Fatal(err)
	}
	script, _ := os.ReadFile(filepath.Join(state, GitPinDir, "git"))
	if !strings.Contains(string(script), home) {
		t.Fatalf("the first git on the PATH was not chosen: %s", script)
	}
	if err := os.RemoveAll(home); err != nil { // invisible from where the CLI runs
		t.Fatal(err)
	}
	r.env = env
	putFile(t, r.work, ".git", "gitdir: /nonexistent\n") // only the pinned git still reads the repository
	if got := r.must(t, filepath.Join(r.work, "sub"), "rev-parse", "HEAD"); got != r.head {
		t.Errorf("HEAD %q, want %q", got, r.head)
	}
	r.env = []string{"PATH=" + filepath.Join(state, GitPinDir), "HOME=" + r.root} // no git at all: 127, no loop
	if out, err := r.git(r.work, nil, "--version"); err == nil || !strings.Contains(out, "not found") {
		t.Errorf("without a git: %q %v", out, err)
	} else if ee := (*exec.ExitError)(nil); !errors.As(err, &ee) || ee.ExitCode() != 127 {
		t.Errorf("exit %v", err)
	}
}

// AC (KIN-488 review): a symlink planted where the pinned git goes (the state directory is reused for the same
// step and fence) is replaced, never followed: the script is not written into the directory it names.
func TestPinnedGitReplacesAPlantedSymlink(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := newPinnedRepo(t)
	state := filepath.Join(r.root, "state2")
	target := filepath.Join(r.work, "planted")
	for _, d := range []string{state, target} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, filepath.Join(state, GitPinDir)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pinGit(state, r.work, r.admin, []string{"PATH=/usr/bin:/bin"}); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(target); len(es) > 0 {
		t.Errorf("written through the symlink: %v", es)
	}
	fi, err := os.Lstat(filepath.Join(state, GitPinDir))
	if err != nil || !fi.IsDir() {
		t.Fatalf("pin directory %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(state, GitPinDir, "git")); err != nil {
		t.Error(err)
	}
}

// AC (KIN-488 review): a worktree named through a symlinked directory stays pinned (the script compares resolved
// paths, as pwd -P gives them).
func TestPinnedGitThroughASymlinkedWorktreePath(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := newPinnedRepo(t)
	link := filepath.Join(r.root, "link")
	if err := os.Symlink(r.root, link); err != nil {
		t.Fatal(err)
	}
	viaLink := filepath.Join(link, filepath.Base(r.work))
	state := filepath.Join(r.root, "state2")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	env, _, err := pinGit(state, viaLink, r.admin, []string{"PATH=/usr/bin:/bin", "HOME=" + r.root})
	if err != nil {
		t.Fatal(err)
	}
	r.env = env
	putFile(t, r.work, ".git", "gitdir: /nonexistent\n")
	if got := r.must(t, filepath.Join(viaLink, "sub"), "rev-parse", "--show-prefix"); got != "sub/" {
		t.Errorf("prefix %q", got)
	}
}
