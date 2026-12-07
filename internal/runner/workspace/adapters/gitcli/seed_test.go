package gitcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// seedEnv is an origin acme/api with a branch "gone" that a developer's checkout (the seed) fetched before it was
// deleted from the origin: its commit exists only in the seed, so finding it in the mirror proves the mirror's
// objects came from the seed. The seed also has a local-only commit that must never reach the mirror.
type seedEnv struct {
	env
	remotes string
	seed    string // the developer's checkout
	gone    string // commit only the seed's remote-tracking refs hold
	private string // commit only the seed's local branch holds
	warns   *[]string
}

func newSeedEnv(t *testing.T) seedEnv {
	t.Helper()
	remotes, data := t.TempDir(), t.TempDir()
	base := origin(t, remotes)
	bare := filepath.Join(remotes, "acme", "api.git")
	// A commit on branch "gone", pushed to the origin.
	work := t.TempDir()
	sh(t, work, "clone", "-q", bare, "w")
	w := filepath.Join(work, "w")
	sh(t, w, "checkout", "-q", "-b", "gone")
	write(t, filepath.Join(w, "gone.txt"), "gone\n")
	sh(t, w, "add", "-A")
	sh(t, w, "commit", "-q", "-m", "gone")
	sh(t, w, "push", "-q", "origin", "gone")
	gone := sh(t, w, "rev-parse", "HEAD")
	// The developer's checkout clones the origin (gets origin/gone), commits locally, then the origin drops "gone".
	seed := filepath.Join(t.TempDir(), "api")
	sh(t, filepath.Dir(seed), "clone", "-q", "-b", "dev", bare, seed)
	write(t, filepath.Join(seed, "private.txt"), "secret\n")
	sh(t, seed, "add", "-A")
	sh(t, seed, "commit", "-q", "-m", "private")
	private := sh(t, seed, "rev-parse", "HEAD")
	sh(t, bare, "branch", "-D", "gone")
	sh(t, bare, "gc", "-q", "--prune=now")
	g, err := New("file://"+remotes, helper(t))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	warns := &[]string{}
	g.Warn = func(msg string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		*warns = append(*warns, fmt.Sprint(append([]any{msg}, args...)...))
	}
	return seedEnv{env: env{git: g, mirror: filepath.Join(data, "repos", "acme", "api.git"),
		wt: filepath.Join(data, "workspaces", "acme", "api", "KIN-1-s1"), base: base},
		remotes: remotes, seed: seed, gone: gone, private: private, warns: warns}
}

func (e seedEnv) has(t *testing.T, sha string) bool {
	t.Helper()
	_, err := e.git.mirrorRun(t.Context(), e.mirror, nil, "cat-file", "-e", "--end-of-options", sha+"^{commit}")
	return err == nil
}

// tree records every path below dir with its size, mode and modification time.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		out[p] = fmt.Sprint(fi.Size(), fi.Mode(), fi.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSeedFillsANewMirrorFromTheLocalCheckout(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	// The seed's own config would run a program if git honoured it; it must never run.
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "evil.sh")
	write(t, script, "#!/bin/sh\ntouch "+marker+"\n")
	if err := os.Chmod(script, 0o755); err != nil { //nolint:gosec // test script
		t.Fatal(err)
	}
	sh(t, e.seed, "config", "core.fsmonitor", script)
	sh(t, e.seed, "config", "core.hooksPath", filepath.Dir(script))
	write(t, filepath.Join(e.seed, ".git", "hooks", "post-checkout"), "#!/bin/sh\ntouch "+marker+"\n")
	before := tree(t, e.seed)

	e.git.Seeds = domain.Seeds{"acme/api": e.seed}
	sha, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{})
	if err != nil || sha != e.base {
		t.Fatalf("fetch: %q %v", sha, err)
	}
	if !e.has(t, e.gone) {
		t.Fatal("the mirror's objects did not come from the seed")
	}
	if e.has(t, e.private) {
		t.Fatal("the seed's local-only commit reached the mirror")
	}
	if refs := sh(t, e.mirror, "for-each-ref", "--format=%(refname)"); refs != "refs/remotes/origin/dev" {
		t.Fatalf("mirror refs:\n%s", refs)
	}
	if _, err := os.Stat(filepath.Join(e.mirror, "objects", "info", "alternates")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the mirror references the seed: %v", err)
	}
	if after := tree(t, e.seed); len(after) != len(before) {
		t.Fatalf("the seed changed: %d → %d entries", len(before), len(after))
	} else {
		for p, v := range before {
			if after[p] != v {
				t.Fatalf("the seed changed: %s", p)
			}
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the seed's config or hooks ran")
	}
	if len(*e.warns) != 0 {
		t.Fatalf("warnings: %v", *e.warns)
	}
	// The worktree works from the mirror alone.
	if _, _, err := e.git.AddWorktree(t.Context(), e.mirror, e.wt, "feature/KIN-1-s1", sha); err != nil {
		t.Fatal(err)
	}
}

func TestSeedIsUsedOnlyForANewMirror(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	e.git.Seeds = domain.Seeds{"acme/api": e.seed}
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if e.has(t, e.gone) {
		t.Fatal("an existing mirror was seeded")
	}
}

func TestBareSeed(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	bare := filepath.Join(t.TempDir(), "api.git")
	sh(t, filepath.Dir(bare), "clone", "-q", "--mirror", e.seed, bare)
	// A mirror clone of the checkout: its refs/heads are the checkout's branches, refs/remotes the origin's.
	sh(t, bare, "config", "remote.origin.url", filepath.Join(e.remotes, "acme", "api.git"))
	e.git.Seeds = domain.Seeds{"acme/api": bare}
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if len(*e.warns) != 0 {
		t.Fatalf("warnings: %v", *e.warns)
	}
	if !e.has(t, e.base) || !e.has(t, e.gone) {
		t.Fatal("the bare seed was not used")
	}
}

func TestUnusableSeedFallsBackToAClone(t *testing.T) {
	t.Parallel()
	for name, mutate := range map[string]func(t *testing.T, e seedEnv) string{
		"other repository": func(t *testing.T, e seedEnv) string {
			sh(t, e.seed, "remote", "set-url", "origin", "https://example.com/acme/api.git")
			return e.seed
		},
		"no origin": func(t *testing.T, e seedEnv) string {
			sh(t, e.seed, "remote", "remove", "origin")
			return e.seed
		},
		"not a repository": func(t *testing.T, _ seedEnv) string { return t.TempDir() },
		"missing":          func(t *testing.T, _ seedEnv) string { return filepath.Join(t.TempDir(), "nope") },
		"linked worktree": func(t *testing.T, e seedEnv) string {
			wt := filepath.Join(t.TempDir(), "wt")
			sh(t, e.seed, "worktree", "add", "-q", wt)
			return wt
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newSeedEnv(t)
			e.git.Seeds = domain.Seeds{"acme/api": mutate(t, e)}
			sha, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{})
			if err != nil || sha != e.base {
				t.Fatalf("fetch: %q %v", sha, err)
			}
			if e.has(t, e.gone) {
				t.Fatal("an unusable seed was used")
			}
			if len(*e.warns) != 1 || !strings.Contains((*e.warns)[0], "acme/api") {
				t.Fatalf("warnings: %v", *e.warns)
			}
		})
	}
}

func TestCheckSeed(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	if err := e.git.CheckSeed(t.Context(), "acme/api", e.seed); err != nil {
		t.Fatal(err)
	}
	if err := e.git.CheckSeed(t.Context(), "acme/web", e.seed); !errors.Is(err, ErrSeedUnusable) {
		t.Fatalf("other repository: %v", err)
	}
	if err := e.git.CheckSeed(t.Context(), "acme/api", t.TempDir()); !errors.Is(err, ErrSeedUnusable) {
		t.Fatalf("not a repository: %v", err)
	}
}

// With an https git host every other local-path protocol stays refused: the file protocol is allowed for the
// seed's fetch only.
func TestSeedWorksWithAnHTTPSHost(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	g, err := New("https://github.com", helper(t))
	if err != nil {
		t.Fatal(err)
	}
	g.Warn = e.git.Warn
	sh(t, e.seed, "remote", "set-url", "origin", "git@github.com:acme/api.git")
	g.Seeds = domain.Seeds{"acme/api": e.seed}
	if _, err := g.run(t.Context(), nil, nil, "init", "--bare", "--quiet", "--template=", "--end-of-options", e.mirror); err != nil {
		t.Fatal(err)
	}
	g.seed(t.Context(), e.mirror, "acme/api")
	if len(*e.warns) != 0 || !e.has(t, e.gone) {
		t.Fatalf("seed not used: %v", *e.warns)
	}
	g.dropSeedRefs(t.Context(), e.mirror, "acme/api")
	if refs := sh(t, e.mirror, "for-each-ref"); refs != "" {
		t.Fatalf("refs left: %s", refs)
	}
	// A plain fetch from a local path is still refused.
	if _, err := g.mirrorRun(t.Context(), e.mirror, nil, "fetch", "--quiet", "--end-of-options", e.seed, "dev"); err == nil {
		t.Fatal("a local fetch was allowed outside the seed")
	}
}

// Review finding: a first base fetch that fails leaves the mirror without any fetched ref; the next attempt seeds
// it again instead of cloning everything.
func TestSeedIsRetriedAfterAFailedFirstFetch(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	e.git.Seeds = domain.Seeds{"acme/api": e.seed}
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "no-such-branch", app.Token{}); err == nil {
		t.Fatal("fetching a missing base succeeded")
	}
	if refs := sh(t, e.mirror, "for-each-ref"); refs != "" {
		t.Fatalf("refs left after a failed fetch: %s", refs)
	}
	sh(t, e.mirror, "gc", "-q", "--prune=now") // the copied objects are gone with their refs
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if !e.has(t, e.gone) {
		t.Fatal("the mirror was not seeded on the retry")
	}
}

// Review finding: refs a crash left behind are removed even when the seed is no longer configured.
func TestLeftoverSeedRefsAreAlwaysRemoved(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	sh(t, e.mirror, "update-ref", "refs/kindevai-seed/heads/private", e.base)
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if refs := sh(t, e.mirror, "for-each-ref", "--format=%(refname)"); refs != "refs/remotes/origin/dev" {
		t.Fatalf("refs: %s", refs)
	}
}

// Review finding: a seed borrowing objects from elsewhere (objects/info/alternates) is refused: upload-pack could
// run its core.alternateRefsCommand.
func TestSeedWithAlternatesIsRefused(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	write(t, filepath.Join(e.seed, ".git", "objects", "info", "alternates"), filepath.Join(e.remotes, "acme", "api.git", "objects")+"\n")
	marker := filepath.Join(t.TempDir(), "ran")
	sh(t, e.seed, "config", "core.alternateRefsCommand", "touch "+marker)
	if err := e.git.CheckSeed(t.Context(), "acme/api", e.seed); !errors.Is(err, ErrSeedUnusable) {
		t.Fatalf("check: %v", err)
	}
	e.git.Seeds = domain.Seeds{"acme/api": e.seed}
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the seed's alternateRefsCommand ran")
	}
	if len(*e.warns) != 1 {
		t.Fatalf("warnings: %v", *e.warns)
	}
}

// A remote URL carrying credentials never shows up in a warning.
func TestSeedWarningsNeverCarryTheRemoteURL(t *testing.T) {
	t.Parallel()
	e := newSeedEnv(t)
	sh(t, e.seed, "remote", "set-url", "origin", "https://user:s3cr3t-token@example.com/acme/api.git")
	e.git.Seeds = domain.Seeds{"acme/api": e.seed}
	if _, err := e.git.FetchBase(t.Context(), e.mirror, "acme/api", "dev", app.Token{}); err != nil {
		t.Fatal(err)
	}
	if len(*e.warns) != 1 || strings.Contains((*e.warns)[0], "s3cr3t") {
		t.Fatalf("warnings: %v", *e.warns)
	}
}
