package fsstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

func mkfile(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
}

// KIN-168: only real mirror directories with valid owner/name are listed; symlinks and stray entries never are.
func TestMirrorsListsValidMirrorDirectoriesOnly(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	mkfile(t, filepath.Join(s.MirrorPath("acme", "api"), "HEAD"), 10)
	mkfile(t, filepath.Join(s.MirrorPath("other", "lib"), "HEAD"), 10)
	mkfile(t, filepath.Join(s.DataDir, "repos", "acme", "notes.git"), 10) // a file, not a mirror
	mkfile(t, filepath.Join(s.DataDir, "repos", ".trash-x", "a.git", "HEAD"), 10)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(s.DataDir, "repos", "acme", "link.git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.DataDir, "repos", "evil")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(outside, "x.git", "HEAD"), 10)
	got, err := s.Mirrors()
	if err != nil || !slices.Equal(got, []string{"acme/api", "other/lib"}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := (Store{DataDir: t.TempDir()}).Mirrors(); err != nil || len(got) != 0 {
		t.Fatalf("no repos dir: %v %v", got, err)
	}
}

func TestMirrorInUseSeesWorktreesAndWorkspaceRecords(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	if u, err := s.MirrorInUse("acme", "api"); err != nil || u {
		t.Fatalf("fresh: %v %v", u, err)
	}
	mkfile(t, filepath.Join(s.WorktreePath("acme", "api", "KIN-1--s1"), "f"), 1)
	if u, _ := s.MirrorInUse("acme", "api"); !u {
		t.Fatal("a worktree must keep the mirror")
	}
	if err := os.MkdirAll(filepath.Join(s.DataDir, "workspaces", "acme", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.MirrorInUse("acme", "empty"); u {
		t.Fatal("an empty worktree directory keeps nothing")
	}
	if err := s.SaveMeta(app.Meta{Step: "s1", Fence: 1, Repository: "Acme/Web"}); err != nil {
		t.Fatal(err)
	}
	if u, _ := s.MirrorInUse("acme", "web"); !u {
		t.Fatal("a workspace record must keep the mirror")
	}
}

func TestRemoveMirrorDeletesOnlyTheMirrorAndReportsItsSize(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	mkfile(t, filepath.Join(s.MirrorPath("acme", "old"), "objects", "pack", "p"), 64<<10)
	mkfile(t, filepath.Join(s.MirrorPath("acme", "api"), "HEAD"), 10)
	outside := t.TempDir()
	mkfile(t, filepath.Join(outside, "keep"), 10)
	if err := os.Symlink(outside, filepath.Join(s.MirrorPath("acme", "old"), "link")); err != nil {
		t.Fatal(err)
	}
	freed, err := s.RemoveMirror("acme", "old")
	if err != nil || freed < 64<<10 {
		t.Fatalf("%d %v", freed, err)
	}
	if _, err := os.Lstat(s.MirrorPath("acme", "old")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("mirror still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatal("a symlink inside the mirror was followed")
	}
	if _, err := os.Stat(s.MirrorPath("acme", "api")); err != nil {
		t.Fatal("another mirror was touched")
	}
	entries, _ := os.ReadDir(filepath.Join(s.DataDir, "repos"))
	if len(entries) != 1 {
		t.Fatalf("leftovers in repos: %v", entries)
	}
}

func TestRemoveMirrorRefusesInvalidNamesAndSymlinks(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	outside := t.TempDir()
	mkfile(t, filepath.Join(outside, "victim.git", "HEAD"), 10)
	if err := os.MkdirAll(filepath.Join(s.DataDir, "repos"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.DataDir, "repos", "evil")); err != nil {
		t.Fatal(err)
	}
	mkfile(t, filepath.Join(s.DataDir, "repos", "acme", "x"), 1)
	if err := os.Symlink(filepath.Join(outside, "victim.git"), s.MirrorPath("acme", "link")); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"evil", "victim"}, {"acme", "link"}, {"..", "x"}, {"acme", "../../x"}, {"acme", "missing"}} {
		if _, err := s.RemoveMirror(c[0], c[1]); err == nil {
			t.Fatalf("%v removed", c)
		}
	}
	if _, err := os.Stat(filepath.Join(outside, "victim.git", "HEAD")); err != nil {
		t.Fatal("a path outside repos was deleted")
	}
}

// KIN-168 end to end on disk: the manager deletes only the unused mirror outside the keep set.
func TestPruneMirrorsOnDisk(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	for _, r := range [][2]string{{"acme", "api"}, {"acme", "busy"}, {"acme", "old"}, {"other", "seeded"}} {
		mkfile(t, filepath.Join(s.MirrorPath(r[0], r[1]), "HEAD"), 4096)
	}
	mkfile(t, filepath.Join(s.WorktreePath("acme", "busy", "KIN-1--s1"), "main.go"), 10)
	m := &app.Manager{Store: s}
	rep, err := m.PruneMirrors(t.Context(), []string{"acme/api"}, []string{s.MirrorPath("other", "seeded")})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Removed) != 1 || rep.Removed[0].Repository != "acme/old" || rep.Removed[0].Bytes == 0 || rep.Skipped != 2 {
		t.Fatalf("report %+v", rep)
	}
	got, _ := s.Mirrors()
	if !slices.Equal(got, []string{"acme/api", "acme/busy", "other/seeded"}) {
		t.Fatalf("left %v", got)
	}
}
