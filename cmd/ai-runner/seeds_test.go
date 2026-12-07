package main

import (
	"bytes"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// KIN-167: seeds come from --repo-seed (repeatable) or, when none is given, from KINDEV_RUNNER_REPO_SEEDS.
func TestRepoSeedsFromFlagsOrEnvironment(t *testing.T) {
	t.Parallel()
	s, err := repoSeeds([]string{"acme/api=/src/api"}, "acme/web=/src/web")
	if err != nil || len(s) != 1 || s.For("acme/api") != "/src/api" {
		t.Fatalf("flags: %v %v", s, err)
	}
	s, err = repoSeeds(nil, " acme/api=/src/api , acme/web=/src/web ")
	if err != nil || len(s) != 2 || s.For("acme/web") != "/src/web" {
		t.Fatalf("env: %v %v", s, err)
	}
	if s, err := repoSeeds(nil, ""); err != nil || len(s) != 0 {
		t.Fatalf("none: %v %v", s, err)
	}
	if _, err := repoSeeds([]string{"acme/api=src/api"}, ""); err == nil || !strings.Contains(err.Error(), "--repo-seed") {
		t.Fatalf("a relative path: %v", err)
	}
	if _, err := repoSeeds(nil, "acme/api=/a,b"); err == nil || !strings.Contains(err.Error(), "KINDEV_RUNNER_REPO_SEEDS") {
		t.Fatalf("env: %v", err)
	}
}

func TestRunRefusesAMalformedRepoSeed(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"acme/api", "acme/api=relative", "/abs/path"} {
		r := cli(t.Context(), filepath.Join(t.TempDir(), "data"), "", nil, "run", "--repo-seed", v)
		if r.err == nil || !strings.Contains(r.err.Error(), "--repo-seed") {
			t.Fatalf("%s: %v", v, r.err)
		}
	}
}

// Only seeds that are a checkout of the same repository are reported (names only); the others are logged.
func TestSessionWorkspacesReportUsableSeeds(t *testing.T) {
	t.Parallel()
	remotes := t.TempDir()
	git := func(dir string, args ...string) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=d", "GIT_AUTHOR_EMAIL=d@x",
			"GIT_COMMITTER_NAME=d", "GIT_COMMITTER_EMAIL=d@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	bare := filepath.Join(remotes, "acme", "api.git")
	git(remotes, "init", "-q", "--bare", bare)
	seed := filepath.Join(t.TempDir(), "api")
	git(filepath.Dir(seed), "clone", "-q", bare, seed)
	var log bytes.Buffer
	seeds := domain.Seeds{"acme/api": seed, "acme/web": t.TempDir()}
	ws, err := newWorkspaces(t.TempDir(), "/bin/ai-runner", "file://"+remotes, 0, seeds,
		slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if got := ws.SeededRepos(t.Context()); !slices.Equal(got, []string{"acme/api"}) {
		t.Fatalf("seeded %v", got)
	}
	ws.CheckSeeds(t.Context())
	if s := log.String(); !strings.Contains(s, "acme/web") || strings.Contains(s, "repository=acme/api") {
		t.Fatalf("log:\n%s", s)
	}
}
