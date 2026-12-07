package gitcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Seed repositories (KIN-167). A new mirror copies the objects of the operator's local repository for the same
// repository first, then fetches its base from the real remote as always, so only the difference crosses the
// network. The seed is only ever read, by git upload-pack under the same hardening config as every other command
// (no system/global config, hooks off, fsmonitor off); `protocol.file` is allowed for that one fetch only. The
// objects are copied into the mirror (no objects/info/alternates), so a sandboxed attempt never needs the seed's
// path. Of a checkout only its remote-tracking refs (refs/remotes/origin/*) are copied, never its local branches;
// of a bare repository (a `git clone --mirror`/`--bare` of the remote) its branches too. The copied refs are
// deleted after every fetch (also after a failed one or a crash); a mirror whose first fetch failed is seeded again.
// A seed borrowing objects (objects/info/alternates) is refused. Anything going wrong only means a normal clone.

// ErrSeedUnusable: the configured seed is not a git repository of the same repository on the git host.
var ErrSeedUnusable = errors.New("repository seed is not usable")

// seedRefs holds the seed's refs while a new mirror is first fetched.
const seedRefs = "refs/kindevai-seed/"

// seedGitDir finds the repository at p: a checkout's .git directory, or p itself when it is a bare repository.
// A .git file (a linked worktree or a submodule) is refused: its object store lives elsewhere.
func seedGitDir(p string) (dir string, bare bool, err error) {
	dotGit := filepath.Join(p, ".git")
	if fi, err := os.Lstat(dotGit); err == nil {
		if !fi.IsDir() {
			return "", false, fmt.Errorf("%w: %s/.git is not a directory (a linked worktree or submodule: use the "+
				"main checkout)", ErrSeedUnusable, p)
		}
		dir = dotGit
	} else {
		for _, e := range []string{"HEAD", "objects", "refs", "config"} {
			if _, err := os.Lstat(filepath.Join(p, e)); err != nil {
				return "", false, fmt.Errorf("%w: %s is not a git repository", ErrSeedUnusable, p)
			}
		}
		dir, bare = p, true
	}
	// A repository borrowing objects from another one is refused: upload-pack would run its
	// core.alternateRefsCommand, and the objects are not all its own.
	if _, err := os.Lstat(filepath.Join(dir, "objects", "info", "alternates")); err == nil {
		return "", false, fmt.Errorf("%w: %s borrows objects from another repository (objects/info/alternates)",
			ErrSeedUnusable, p)
	}
	return dir, bare, nil
}

// CheckSeed validates the seed path of repository: a git repository (a checkout or a bare one) whose
// remote.origin.url names repository on the git host. Its config file is only parsed (includes are not followed).
func (g *Git) CheckSeed(ctx context.Context, repository, path string) error {
	_, _, err := g.checkSeed(ctx, repository, path)
	return err
}

func (g *Git) checkSeed(ctx context.Context, repository, path string) (gitDir string, bare bool, err error) {
	if _, _, err := domain.SplitRepository(repository); err != nil {
		return "", false, err
	}
	if gitDir, bare, err = seedGitDir(path); err != nil {
		return "", false, err
	}
	out, err := g.run(ctx, nil, nil, "config", "--file", filepath.Join(gitDir, "config"), "--get", "remote.origin.url")
	if err != nil {
		return "", false, fmt.Errorf("%w: %s has no remote origin", ErrSeedUnusable, path)
	}
	// The remote URL is not printed: it may carry credentials.
	if !domain.RemoteMatches(strings.TrimSpace(string(out)), g.base.String(), repository) {
		return "", false, fmt.Errorf("%w: the remote origin of %s is not %s", ErrSeedUnusable, path, g.URL(repository))
	}
	// git must be willing to serve it (e.g. a directory owned by another user is refused as "dubious ownership").
	if _, err := g.run(ctx, nil, []string{"protocol.file.allow=always"}, "ls-remote", "--quiet", "--end-of-options",
		gitDir, "HEAD"); err != nil {
		return "", false, fmt.Errorf("%w: git cannot read %s: %w", ErrSeedUnusable, path, err)
	}
	return gitDir, bare, nil
}

// fetched reports whether the mirror completed a fetch of the remote (it holds a remote-tracking ref).
func (g *Git) fetched(ctx context.Context, mirror string) bool {
	out, err := g.mirrorRun(ctx, mirror, nil, "for-each-ref", "--count=1", "--format=x", "refs/remotes/origin/")
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

// seed copies the objects of repository's seed (if one is configured) into the new mirror; a seed that cannot be
// used is reported through Warn and skipped.
func (g *Git) seed(ctx context.Context, mirror, repository string) {
	p := g.Seeds.For(repository)
	if p == "" {
		return
	}
	gitDir, bare, err := g.checkSeed(ctx, repository, p)
	if err == nil {
		args := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--end-of-options", gitDir,
			"+refs/remotes/origin/*:" + seedRefs + "remotes/*"}
		if bare {
			args = append(args, "+refs/heads/*:"+seedRefs+"heads/*")
		}
		if _, err = g.mirrorRun(ctx, mirror, []string{"protocol.file.allow=always"}, args...); err != nil {
			err = fmt.Errorf("%w: copying its objects: %w", ErrSeedUnusable, err)
		}
	}
	if err != nil {
		g.warn("repository seed not used, cloning from the remote instead", "repository", repository, "err", err)
	}
}

// dropSeedRefs deletes the seed's refs from the mirror (the objects stay).
func (g *Git) dropSeedRefs(ctx context.Context, mirror, repository string) {
	out, err := g.mirrorRun(ctx, mirror, nil, "for-each-ref", "--format=delete %(refname)", seedRefs)
	if err == nil && len(out) > 0 {
		_, err = g.runStdin(ctx, bytes.NewReader(out), nil, nil, "--git-dir="+mirror, "update-ref", "--no-deref", "--stdin")
	}
	if err != nil {
		g.warn("removing a repository seed's refs from the mirror", "repository", repository, "err", err)
	}
}

func (g *Git) warn(msg string, args ...any) {
	if g.Warn != nil {
		g.Warn(msg, args...)
	}
}
