//go:build unix

package cliagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// AC (KIN-494): every subcommand an allow line of safe mode names is one the pinned git isolates, so the agent's own
// git never runs without it.
func TestPinnedGitIsolatesEveryAllowedSubcommand(t *testing.T) {
	t.Parallel()
	for _, rule := range safeGitAllow {
		words := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(rule, "Bash("), ")"))
		if len(words) < 2 || words[0] != "git" || !slices.Contains(agentGitSubcommands, words[1]) {
			t.Errorf("%s: its subcommand is not isolated by the pinned git (%q)", rule, agentGitSubcommands)
		}
	}
}

// fakeRealGit is a "real git" that prints its environment, first on the PATH it returns.
func fakeRealGit(t *testing.T, root string) string {
	t.Helper()
	bin := filepath.Join(root, "realbin")
	putFile(t, bin, "git", "#!/bin/sh\nenv\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin + ":/usr/bin:/bin"
}

// AC (KIN-494): the pinned git gives the read-only subcommands of safe mode — wherever they run, with or without global
// options before them — no system or global configuration, no transport (protocol.allow=never, no ssh) and the
// hardening, overriding configuration the caller passed in the environment; every other subcommand (a tool's clone,
// ls-remote, fetch) runs with the environment it was given.
func TestPinnedGitIsolatesOnlyTheReadOnlySubcommands(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	work, admin, state := filepath.Join(root, "ws"), filepath.Join(root, "mirror.git", "worktrees", "ws"), filepath.Join(root, "state")
	for _, d := range []string{work, admin, state} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	base := append([]string{"PATH=" + fakeRealGit(t, root), "HOME=" + root}, safeGitEnv()...)
	base = append(base, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=protocol.allow", "GIT_CONFIG_VALUE_0=always") // the caller's
	env, _, err := pinGit(state, work, admin, base)
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) map[string]string {
		c := exec.Command(filepath.Join(state, GitPinDir, "git"), args...) //nolint:noctx // a bounded local script
		c.Dir, c.Env = dir, env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %q: %v %s", args, err, out)
		}
		got := map[string]string{}
		for _, line := range strings.Split(string(out), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				got[k] = v
			}
		}
		return got
	}
	isolated := func(e map[string]string) bool {
		if e["GIT_CONFIG_GLOBAL"] != os.DevNull || e["GIT_CONFIG_NOSYSTEM"] != "1" || e["GIT_ATTR_NOSYSTEM"] != "1" {
			return false
		}
		want := append(append([][2]string{}, safeGitConfig...), agentGitConfig...)
		if e["GIT_CONFIG_COUNT"] != strconv.Itoa(len(want)) {
			return false
		}
		for i, kv := range want {
			if e["GIT_CONFIG_KEY_"+strconv.Itoa(i)] != kv[0] || e["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] != kv[1] {
				return false
			}
		}
		return true
	}
	elsewhere := filepath.Join(root, "elsewhere")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		dir  string
		args []string
		want bool
	}{
		{work, []string{"log", "-1"}, true},
		{work, []string{"show", "HEAD"}, true},
		{work, []string{"diff"}, true},
		{work, []string{"status"}, true},
		{work, []string{"rev-parse", "HEAD"}, true},
		{work, []string{"branch", "-a"}, true},
		{work, []string{"--no-pager", "-c", "x.y=z", "log"}, true},
		{work, []string{"-C", elsewhere, "log"}, true},
		{work, []string{"--git-dir", elsewhere, "status"}, true},
		{elsewhere, []string{"diff"}, true},
		{work, []string{"ls-remote", "https://github.com/acme/lib.git"}, false},
		{work, []string{"clone", "https://github.com/acme/lib.git", "x"}, false},
		{work, []string{"fetch", "origin"}, false},
		{elsewhere, []string{"-c", "log.x=y", "fetch"}, false},
		{work, []string{"-c", "log", "fetch"}, false},
	} {
		e := run(c.dir, c.args...)
		if got := isolated(e); got != c.want {
			t.Errorf("git %q in %s: isolated = %v: %v", c.args, c.dir, got, e)
		}
		if !c.want && (e["GIT_CONFIG_GLOBAL"] != "" || e["GIT_CONFIG_VALUE_0"] != "always") {
			t.Errorf("git %q: the caller's environment changed: %v", c.args, e)
		}
	}
}

// AC (KIN-494): with the CLI's environment of safe mode (a pinned git), a tool the operator allows fetches a git
// dependency — clone and ls-remote from the worktree, as npm does — through the same git on the PATH, while the agent's
// own read-only git still reads no global configuration: the operator's pager never runs.
func TestToolsFetchGitDependenciesInSafeMode(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	f := newFixture(t)
	r := newPinnedRepo(t)
	dep := filepath.Join(r.root, "dep.git")
	gitOut(t, r.root, "clone", "-q", "--bare", r.mirror, dep)
	marks := filepath.Join(r.root, "marks")
	if err := os.Mkdir(marks, 0o700); err != nil {
		t.Fatal(err)
	}
	putFile(t, r.root, ".gitconfig", "[core]\n\tpager = touch "+filepath.Join(marks, "pager")+" #\n")

	state := t.TempDir()
	g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: f.adapter(Claude{})}}
	req := f.request(domain.AgentClaude)
	req.Workdir, req.GitDir = r.work, r.admin
	cmd, err := g.Prepare(state, req, "hello", domain.PermissionsSafe)
	if err != nil {
		t.Fatal(err)
	}
	env := append(append([]string{}, cmd.Env...), "HOME="+r.root) // the operator's HOME, with its .gitconfig
	tool := func(dir string, args ...string) (string, error) {
		c := exec.Command("sh", append([]string{"-c", `exec git "$@"`, "git"}, args...)...) //nolint:noctx // a bounded local git
		c.Dir, c.Env = dir, env
		out, err := c.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	if out, err := tool(r.work, "ls-remote", "file://"+dep); err != nil || !strings.Contains(out, r.head) {
		t.Errorf("ls-remote of a dependency: %q %v", out, err)
	}
	if out, err := tool(r.work, "clone", "-q", "file://"+dep, filepath.Join(r.root, "cache", "dep")); err != nil {
		t.Errorf("clone of a dependency: %q %v", out, err)
	}
	if out, err := tool(r.work, "-p", "log", "-1", "--format=%s"); err != nil || out != "first" {
		t.Errorf("the agent's log: %q %v", out, err)
	}
	if es, _ := os.ReadDir(marks); len(es) > 0 {
		t.Errorf("the operator's pager ran for the agent's git: %v", es)
	}
}

// AC (KIN-494 review): a git directory without a git on the CLI's PATH pins nothing, so the isolation goes to the whole
// environment as without a git directory (a git found later, e.g. through the operator's rc files, still gets it).
func TestClaudeGitIsolatedWhenNothingIsPinned(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.adapter(Claude{})
	a.Config.Path = t.TempDir() // no git
	g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: a}}
	req := f.request(domain.AgentClaude)
	req.GitDir = filepath.Join(filepath.Dir(f.workdir), "mirror.git", "worktrees", "ws")
	state := t.TempDir()
	cmd, err := g.Prepare(state, req, "hello", domain.PermissionsSafe)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(state, GitPinDir, "git")); err == nil {
		t.Fatal("a pinned git was written")
	}
	want := isolatedGitEnv()
	for _, kv := range want {
		k, v, _ := strings.Cut(kv, "=")
		if got := envValue(cmd.Env, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

// AC (KIN-494 review): the operator's variables that name a program or configuration for git (GIT_PAGER,
// GIT_EXTERNAL_DIFF, GIT_CONFIG_PARAMETERS) do not reach the agent's read-only git; a tool's git keeps them.
func TestPinnedGitDropsTheOperatorsGitVariables(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	work, admin, state := filepath.Join(root, "ws"), filepath.Join(root, "mirror.git", "worktrees", "ws"), filepath.Join(root, "state")
	for _, d := range []string{work, admin, state} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	vars := []string{"GIT_PAGER=touch x", "GIT_EXTERNAL_DIFF=touch y", "GIT_CONFIG_PARAMETERS='core.pager'='touch z'"}
	env, pinned, err := pinGit(state, work, admin, append([]string{"PATH=" + fakeRealGit(t, root), "HOME=" + root}, vars...))
	if err != nil || !pinned {
		t.Fatalf("pinned %v: %v", pinned, err)
	}
	for _, c := range []struct {
		sub  string
		kept bool
	}{{"diff", false}, {"log", false}, {"show", false}, {"fetch", true}, {"clone", true}} {
		x := exec.Command(filepath.Join(state, GitPinDir, "git"), c.sub) //nolint:noctx // a bounded local script
		x.Dir, x.Env = work, env
		out, err := x.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", c.sub, err, out)
		}
		for _, kv := range vars {
			if got := strings.Contains(string(out), kv); got != c.kept {
				t.Errorf("git %s: %s kept = %v", c.sub, kv, got)
			}
		}
	}
}
