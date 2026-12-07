package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// KIN-168: a prune never deletes a --repo-seed checkout, also when the data dir or the seed is reached through a
// symlink: the seeds are compared in every spelling.
func TestSeedPathsCoverSymlinkedSpellings(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "data")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(resolved(dir), "repos", "acme", "api.git")
	if err := os.MkdirAll(seed, 0o700); err != nil {
		t.Fatal(err)
	}
	ws, err := newWorkspaces(link, "/bin/true", "https://github.com", 0,
		workspacedomain.Seeds{"acme/api": seed}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := seedPaths(ws, link)
	if !slices.Contains(got, filepath.Join(link, "repos", "acme", "api.git")) || !slices.Contains(got, seed) {
		t.Fatalf("seed paths %v", got)
	}
}
