// Package gitcli is the workspace context's git adapter (KIN-29): a bare repository cache per repository and one
// worktree per attempt, driven by the git CLI with an isolated configuration.
//
// Hardening: no system or global git config is read; hooks, fsmonitor and external diff/textconv drivers are off;
// only the configured base URL's protocol is allowed; implicit bare repositories are refused; every revision and
// path argument comes after --end-of-options; worktree commands name the worktree's administrative directory
// (GIT_DIR) instead of following its .git file, which the agent can rewrite. A token reaches git only through the
// credential helper (credential.go).
package gitcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// ErrInsecureTransport: a token would be sent over plain http to a non-loopback host.
var ErrInsecureTransport = errors.New("git token refused: the base URL is not https")

// DefaultBaseURL is where repositories live ("owner/name" → https://github.com/owner/name.git).
const DefaultBaseURL = "https://github.com"

// DefaultTimeout bounds one git command (a first fetch of a large repository is the slowest).
const DefaultTimeout = 15 * time.Minute

// maxOutput bounds what a git command may print (a diff of a huge change set).
const maxOutput = 32 << 20

// Git runs the git CLI.
type Git struct {
	Program string        // "git" when empty
	Timeout time.Duration // DefaultTimeout when zero
	// Seeds are the operator's local repositories used as object sources for a new mirror (KIN-167, seed.go).
	Seeds domain.Seeds
	// Warn reports a seed that could not be used (the mirror is then cloned as usual); nil: not reported.
	Warn   func(msg string, args ...any)
	base   *url.URL
	helper []string
	memory int64 // bytes of memory a command may take (0: no cap)
}

var _ app.Git = (*Git)(nil)

// New validates the base URL (https, http or file, without credentials, query or fragment: the URL never carries
// a secret) and takes the credential helper command (absolute program and its arguments, e.g. the ai-runner binary
// and HelperCommand).
func New(baseURL string, helper []string) (*Git, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "file") || (u.Scheme != "file" && u.Host == "") {
		return nil, fmt.Errorf("invalid git base URL %q: want https://host[/path] without credentials", baseURL)
	}
	for _, a := range helper {
		if strings.ContainsAny(a, "'\x00\n") {
			return nil, fmt.Errorf("credential helper argument %q cannot be quoted", a)
		}
	}
	return &Git{base: u, helper: helper}, nil
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func checkSHA(s string) error {
	if !shaRe.MatchString(s) {
		return fmt.Errorf("not a commit id: %q", s)
	}
	return nil
}

func (g *Git) program() string {
	if g.Program == "" {
		return "git"
	}
	return g.Program
}

// config is passed with -c on every command; command-line config overrides the repository's.
func (g *Git) config() []string {
	return []string{
		"core.hooksPath=" + os.DevNull, "core.fsmonitor=false", "core.askPass=", "credential.helper=",
		"protocol.allow=never", "protocol." + g.base.Scheme + ".allow=always", "safe.bareRepository=explicit",
		"gc.auto=0", "maintenance.auto=false", "advice.detachedHead=false", "commit.gpgSign=false",
		"diff.external=", "core.sshCommand=false",
	}
}

// environ is git's whole environment: nothing of the runner's own environment (or secrets in it) is inherited.
func environ(extra ...string) []string {
	return append([]string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0", "LC_ALL=C", "HOME=" + os.DevNull}, extra...)
}

// limited keeps the first max bytes a command writes and notes more (over). It is no io.ReaderFrom: exec copies
// through Write, so the bound holds (an embedded bytes.Buffer's ReadFrom would bypass it). Write never fails, so
// the command runs to its end.
type limited struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.buf.Len(); len(p) > room {
		l.over = true
		l.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return l.buf.Write(p)
}

func (l *limited) Bytes() []byte  { return l.buf.Bytes() }
func (l *limited) String() string { return l.buf.String() }

// run executes git with args after the hardening config; extraConfig adds -c entries (the credential helper).
func (g *Git) run(ctx context.Context, env, extraConfig []string, args ...string) ([]byte, error) {
	return g.runStdin(ctx, nil, env, extraConfig, args...)
}

// runStdin is run with stdin fed from in (nil: none).
func (g *Git) runStdin(ctx context.Context, in io.Reader, env, extraConfig []string, args ...string) ([]byte, error) {
	stdout := &limited{max: maxOutput}
	err := g.runTo(ctx, in, stdout, env, extraConfig, args...)
	if err == nil && stdout.over {
		err = fmt.Errorf("git %s: output too large", args[0])
	}
	return stdout.Bytes(), err
}

// runTo is run with stdout written to out (unbounded: out bounds or digests it).
func (g *Git) runTo(ctx context.Context, in io.Reader, out io.Writer, env, extraConfig []string, args ...string) error {
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var full []string
	for _, c := range append(g.config(), extraConfig...) {
		full = append(full, "-c", c)
	}
	full = append(full, args...)
	program := g.program()
	if g.memory > 0 { // set by the shell for the command it becomes; where the system has no such limit git runs without
		full = append([]string{"-c", `ulimit -d "$0" 2>/dev/null; exec "$@"`, strconv.FormatInt(g.memory>>10, 10), program}, full...)
		program = "/bin/sh"
	}
	cmd := exec.CommandContext(ctx, program, full...) //nolint:gosec // G204: fixed program, validated arguments
	cmd.Env = environ(env...)
	cmd.Stdin = in
	stderr := &limited{max: 2048}
	cmd.Stdout, cmd.Stderr = out, stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (g *Git) mirrorRun(ctx context.Context, mirror string, extraConfig []string, args ...string) ([]byte, error) {
	return g.run(ctx, nil, extraConfig, append([]string{"--git-dir=" + mirror}, args...)...)
}

// worktreeRun runs in a worktree through its administrative directory, never through dir/.git.
func (g *Git) worktreeRun(ctx context.Context, admin, dir string, args ...string) ([]byte, error) {
	env := []string{"GIT_DIR=" + admin}
	if dir != "" {
		env = append(env, "GIT_WORK_TREE="+dir)
	}
	return g.run(ctx, env, nil, args...)
}

// worktreeRunAs is worktreeRun as who (KIN-438: author and committer of the runner's commits), with stdin from in.
func (g *Git) worktreeRunAs(ctx context.Context, admin, dir string, who domain.Identity, in io.Reader, args ...string) ([]byte, error) {
	if !who.Valid() {
		who = domain.NeutralIdentity
	}
	env := []string{"GIT_DIR=" + admin, "GIT_AUTHOR_NAME=" + who.Name, "GIT_AUTHOR_EMAIL=" + who.Email,
		"GIT_COMMITTER_NAME=" + who.Name, "GIT_COMMITTER_EMAIL=" + who.Email}
	if dir != "" {
		env = append(env, "GIT_WORK_TREE="+dir)
	}
	return g.runStdin(ctx, in, env, nil, args...)
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// URL is the repository's clone URL (no credentials).
func (g *Git) URL(repository string) string {
	return g.base.String() + "/" + repository + ".git"
}

// FetchBase implements app.Git.
func (g *Git) FetchBase(ctx context.Context, mirror, repository, base string, tok app.Token) (string, error) {
	if _, _, err := domain.SplitRepository(repository); err != nil {
		return "", err
	}
	if err := domain.CheckBase(base); err != nil {
		return "", err
	}
	if err := secfile.EnsureDir(filepath.Dir(mirror)); err != nil {
		return "", err
	}
	if !exists(filepath.Join(mirror, "HEAD")) {
		if _, err := g.run(ctx, nil, nil, "init", "--bare", "--quiet", "--template=", "--end-of-options", mirror); err != nil {
			return "", err
		}
	}
	// A mirror that never completed a fetch (new, or its first fetch failed) is filled from the repository's seed.
	if g.Seeds.For(repository) != "" && !g.fetched(ctx, mirror) {
		g.seed(ctx, mirror, repository)
	}
	// The seed's refs only steer the first fetch; they never stay, even after a crash (an agent sees the mirror's
	// refs).
	defer g.dropSeedRefs(context.WithoutCancel(ctx), mirror, repository)
	extra, done, err := g.credentials(ctx, tok)
	if err != nil {
		return "", err
	}
	defer done()
	ref := "refs/remotes/origin/" + base
	if _, err := g.mirrorRun(ctx, mirror, extra, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
		"--end-of-options", g.URL(repository), "+refs/heads/"+base+":"+ref); err != nil {
		return "", err
	}
	out, err := g.mirrorRun(ctx, mirror, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(out))
	return sha, checkSHA(sha)
}

// credentials serves tok to git through the credential helper for one command: the -c entries to pass and a
// function that stops serving it. A token is never sent over plain http to a non-loopback host.
func (g *Git) credentials(ctx context.Context, tok app.Token) (extra []string, done func(), err error) {
	if !tok.Empty() && g.base.Scheme == "http" && !loopback(g.base.Hostname()) {
		return nil, nil, ErrInsecureTransport
	}
	if tok.Empty() || g.base.Scheme == "file" {
		return nil, func() {}, nil
	}
	c, err := serve(ctx, credential{scheme: g.base.Scheme, host: g.base.Host, token: tok.Reveal()})
	if err != nil {
		return nil, nil, err
	}
	return []string{"credential.helper=" + c.helperConfig(g.helper), "credential.useHttpPath=false"}, c.close, nil
}

// Push implements app.Git (KIN-36): it publishes commit sha of the cache to branch of the repository. The target is
// checked first (a feature/ work branch, never main/master); the update is fast-forward only (never forced), and
// pushing the commit the branch already points to is a no-op.
func (g *Git) Push(ctx context.Context, mirror, repository, branch, sha string, tok app.Token) error {
	if _, _, err := domain.SplitRepository(repository); err != nil {
		return err
	}
	if err := domain.CheckWorkBranch(branch); err != nil {
		return err
	}
	if err := checkSHA(sha); err != nil {
		return err
	}
	if _, err := g.mirrorRun(ctx, mirror, nil, "cat-file", "-e", "--end-of-options", sha+"^{commit}"); err != nil {
		return fmt.Errorf("commit %s is not in the repository cache: %w", sha, err)
	}
	extra, done, err := g.credentials(ctx, tok)
	if err != nil {
		return err
	}
	defer done()
	_, err = g.mirrorRun(ctx, mirror, extra, "push", "--quiet", "--no-verify", "--no-follow-tags", "--end-of-options",
		g.URL(repository), sha+":refs/heads/"+branch)
	return err
}

// SyncBranch implements app.Git.
func (g *Git) SyncBranch(ctx context.Context, mirror, repository, branch, head string, tok app.Token) error {
	if _, _, err := domain.SplitRepository(repository); err != nil {
		return err
	}
	if err := domain.CheckWorkBranch(branch); err != nil {
		return err
	}
	if err := checkSHA(head); err != nil {
		return err
	}
	ref := "refs/heads/" + branch
	local := ""
	if out, err := g.mirrorRun(ctx, mirror, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"); err == nil {
		local = strings.TrimSpace(string(out))
		if g.ancestor(ctx, mirror, head, local) {
			return nil // the cache's branch holds the published head (and maybe this runner's work on top)
		}
	}
	extra, done, err := g.credentials(ctx, tok)
	if err != nil {
		return err
	}
	defer done()
	remote := "refs/remotes/origin/" + branch
	if _, err := g.mirrorRun(ctx, mirror, extra, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
		"--end-of-options", g.URL(repository), "+"+ref+":"+remote); err != nil {
		return err
	}
	out, err := g.mirrorRun(ctx, mirror, nil, "rev-parse", "--verify", "--end-of-options", remote+"^{commit}")
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(out)); got != head {
		return fmt.Errorf("the remote branch %s is at %s, not at the published %s: someone else pushed to it, and the "+
			"platform never overwrites that", branch, got, head)
	}
	if local != "" && !g.ancestor(ctx, mirror, local, head) {
		return fmt.Errorf("the cached branch %s (%s) diverged from the published %s", branch, local, head)
	}
	if local != "" {
		held, err := g.checkedOut(ctx, mirror, ref)
		if err != nil {
			return err
		}
		if held {
			// Moving the branch under a worktree an earlier attempt left would turn that attempt's files into a
			// revert of the published work; that work is never discarded either.
			return fmt.Errorf("a worktree left by an earlier attempt has %s checked out at %s; it is kept, so this "+
				"runner cannot continue from the published %s", branch, local, head)
		}
	}
	// local "" asks update-ref to create the branch only if it still does not exist.
	_, err = g.mirrorRun(ctx, mirror, nil, "update-ref", "-m", "kindevai: continue from the published head",
		"--end-of-options", ref, head, local)
	return err
}

// checkedOut reports whether a worktree of the mirror has ref checked out.
func (g *Git) checkedOut(ctx context.Context, mirror, ref string) (bool, error) {
	if _, err := g.mirrorRun(ctx, mirror, nil, "worktree", "prune"); err != nil {
		return false, err
	}
	out, err := g.mirrorRun(ctx, mirror, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(out)) {
		if strings.TrimSpace(line) == "branch "+ref {
			return true, nil
		}
	}
	return false, nil
}

// ancestor reports whether commit a is an ancestor of (or equal to) commit b in the mirror.
func (g *Git) ancestor(ctx context.Context, mirror, a, b string) bool {
	_, err := g.mirrorRun(ctx, mirror, nil, "merge-base", "--is-ancestor", "--end-of-options", a, b)
	return err == nil
}

// AddWorktree implements app.Git. A directory left by an earlier attempt of the same branch (its worktree was
// not removed) is reused, so its work is never lost.
func (g *Git) AddWorktree(ctx context.Context, mirror, dir, branch, baseSHA string) (string, string, error) {
	if err := domain.CheckWorkBranch(branch); err != nil {
		return "", "", err
	}
	if err := checkSHA(baseSHA); err != nil {
		return "", "", err
	}
	admin := filepath.Join(mirror, "worktrees", filepath.Base(dir))
	if _, err := g.mirrorRun(ctx, mirror, nil, "worktree", "prune"); err != nil {
		return "", "", err
	}
	if exists(dir) {
		head, _ := os.ReadFile(filepath.Join(admin, "HEAD")) //nolint:gosec // G304: our cache
		if strings.TrimSpace(string(head)) != "ref: refs/heads/"+branch || !g.owns(admin, dir) {
			return "", "", fmt.Errorf("%s exists and is not the worktree of %s", dir, branch)
		}
	} else {
		if err := secfile.EnsureDir(filepath.Dir(dir)); err != nil {
			return "", "", err
		}
		_, err := g.mirrorRun(ctx, mirror, nil, "rev-parse", "--verify", "--quiet", "--end-of-options", "refs/heads/"+branch)
		if err == nil {
			_, err = g.mirrorRun(ctx, mirror, nil, "worktree", "add", "--quiet", "--end-of-options", dir, branch)
		} else {
			_, err = g.mirrorRun(ctx, mirror, nil, "worktree", "add", "--quiet", "--no-track", "-b", branch,
				"--end-of-options", dir, baseSHA)
		}
		if err != nil {
			return "", "", err
		}
		if !g.owns(admin, dir) {
			_ = g.RemoveWorktree(ctx, mirror, dir)
			return "", "", fmt.Errorf("git placed the worktree of %s elsewhere than %s", dir, admin)
		}
	}
	out, err := g.mirrorRun(ctx, mirror, nil, "merge-base", "--end-of-options", baseSHA, "refs/heads/"+branch)
	if err != nil {
		return "", "", err
	}
	fork := strings.TrimSpace(string(out))
	return fork, admin, checkSHA(fork)
}

// Exists implements app.Git.
func (g *Git) Exists(dir string) bool { return exists(dir) }

// owns reports that admin is dir's administrative directory.
func (g *Git) owns(admin, dir string) bool {
	b, err := os.ReadFile(filepath.Join(admin, "gitdir")) //nolint:gosec // G304: our cache
	return err == nil && strings.TrimSpace(string(b)) == filepath.Join(dir, ".git")
}

// UnlockIndex implements app.IndexUnlocker.
func (g *Git) UnlockIndex(admin string) error {
	err := os.Remove(filepath.Join(admin, "index.lock"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Snapshot implements app.Git.
func (g *Git) Snapshot(ctx context.Context, admin, dir, message string, who domain.Identity) (string, error) {
	if _, err := g.worktreeRun(ctx, admin, dir, "add", "--all"); err != nil {
		return "", err
	}
	if _, err := g.worktreeRun(ctx, admin, dir, "diff", "--cached", "--quiet", "--no-ext-diff"); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 1 {
			return "", err
		}
		if _, err := g.worktreeRunAs(ctx, admin, dir, who, nil, "commit", "--quiet", "--no-verify", "--no-gpg-sign",
			"-m", message); err != nil {
			return "", err
		}
	}
	return g.Head(ctx, admin)
}

// Head implements app.Git: the worktree's HEAD commit (nothing is staged or committed).
func (g *Git) Head(ctx context.Context, admin string) (string, error) {
	out, err := g.worktreeRun(ctx, admin, "", "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	head := strings.TrimSpace(string(out))
	return head, checkSHA(head)
}

// Diff implements app.Git.
func (g *Git) Diff(ctx context.Context, admin, from, to string) ([]domain.Change, error) {
	if err := errors.Join(checkSHA(from), checkSHA(to)); err != nil {
		return nil, err
	}
	out, err := g.worktreeRun(ctx, admin, "", "diff", "--name-status", "-z", "--no-renames", "--no-ext-diff",
		"--no-textconv", "--end-of-options", from, to)
	if err != nil {
		return nil, err
	}
	return domain.ParseNameStatus(out)
}

// Patch implements app.Git: the unified diff from..to (commits) for a reviewer (KIN-35), at most limit bytes (cut
// reports more). No external diff or textconv driver runs (repository config is untrusted).
func (g *Git) Patch(ctx context.Context, admin, from, to string, limit int) (string, bool, error) {
	if err := errors.Join(checkSHA(from), checkSHA(to)); err != nil {
		return "", false, err
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var full []string
	for _, c := range g.config() {
		full = append(full, "-c", c)
	}
	full = append(full, "diff", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-color", "--end-of-options", from, to)
	cmd := exec.CommandContext(ctx, g.program(), full...) //nolint:gosec // G204: fixed program, validated arguments
	cmd.Env = environ("GIT_DIR=" + admin)
	stdout, stderr := &limited{max: limit}, &limited{max: 2048}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", false, fmt.Errorf("git diff: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), stdout.over, nil
}

// Changes implements app.Git: the worktree against base (tracked paths, the agent's commits included) plus the
// untracked files a snapshot would add; read-only (nothing is staged or committed).
func (g *Git) Changes(ctx context.Context, admin, dir, base string) ([]domain.Change, error) {
	if err := checkSHA(base); err != nil {
		return nil, err
	}
	// The agent may run git in the worktree meanwhile: never take the index lock to refresh it.
	env := []string{"GIT_DIR=" + admin, "GIT_WORK_TREE=" + dir, "GIT_OPTIONAL_LOCKS=0"}
	out, err := g.run(ctx, env, nil, "diff", "--name-status", "-z", "--no-renames", "--no-ext-diff",
		"--no-textconv", "--end-of-options", base, "--")
	if err != nil {
		return nil, err
	}
	tracked, err := domain.ParseNameStatus(out)
	if err != nil {
		return nil, err
	}
	out, err = g.run(ctx, env, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	return domain.MergeChanges(tracked, domain.ParseUntracked(out)), nil
}

// DeleteBranch implements app.Git.
func (g *Git) DeleteBranch(ctx context.Context, mirror, branch string) error {
	_, err := g.mirrorRun(ctx, mirror, nil, "update-ref", "-d", "--end-of-options", "refs/heads/"+branch)
	return err
}

// RemoveWorktree implements app.Git: git removes the worktree; if it cannot (a corrupted worktree), the
// directory is deleted without following symlinks and git forgets it.
func (g *Git) RemoveWorktree(ctx context.Context, mirror, dir string) error {
	if exists(dir) {
		if _, err := g.mirrorRun(ctx, mirror, nil, "worktree", "remove", "--force", "--force", "--end-of-options", dir); err != nil {
			if err := os.RemoveAll(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	_, err := g.mirrorRun(ctx, mirror, nil, "worktree", "prune")
	return err
}
