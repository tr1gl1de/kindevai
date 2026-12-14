package fsstore

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var shaA, shaB = strings.Repeat("a", 40), strings.Repeat("b", 40)

func keep(t *testing.T, s Store, project, repo, sha, content string) {
	t.Helper()
	p := filepath.Join(s.workspaces(), ".reads", "s-1", ".scratch-0", "new.pack")
	mkfile(t, p, 1)
	if err := errors.Join(os.WriteFile(p, []byte(content), 0o600), s.KeepPack(project, repo, sha, p)); err != nil {
		t.Fatal(err)
	}
}

func kept(t *testing.T, s Store, project, repo string) string {
	t.Helper()
	k, err := s.OpenPack(project, repo)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Pack.Close() }()
	b, err := io.ReadAll(k.Pack)
	if err != nil || int64(len(b)) != k.Size {
		t.Fatalf("%d bytes of %d: %v", len(b), k.Size, err)
	}
	return k.SHA[:1] + " " + string(b)
}

// KIN-345: one pack per project and repository, whatever the spelling; projects never see each other's.
func TestKeptPacksAreApart(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	if ps, err := s.KeptPacks(); err != nil || len(ps) != 0 || kept(t, s, "p1", "acme/lib") != "" || s.ForgetPacks("p1", "") != nil {
		t.Fatalf("nothing kept yet: %v %v", ps, err)
	}
	keep(t, s, "p1", "acme/lib", shaA, "one")
	keep(t, s, "p1", "Acme/Lib", shaB, "two")
	keep(t, s, "p1", "acme/web", shaA, "web")
	keep(t, s, "p2", "acme/web", shaA, "other project's")
	keep(t, s, "P1", "acme/lib", shaA, "project of another case")
	for k, want := range map[[2]string]string{{"p1", "ACME/lib"}: "b two", {"p1", "acme/web"}: "a web", {"p2", "acme/web"}: "a other project's",
		{"p2", "acme/lib"}: "", {"P1", "acme/lib"}: "a project of another case", {"", "acme/lib"}: "", {"p1", "../p2"}: ""} {
		if got := kept(t, s, k[0], k[1]); got != want {
			t.Errorf("%v: %q, want %q", k, got, want)
		}
	}
	ps, err := s.KeptPacks()
	if err != nil || len(ps) != 4 {
		t.Fatalf("%+v %v", ps, err)
	}
	for _, p := range ps {
		if p.Size <= 0 || time.Since(p.Used) > time.Minute {
			t.Errorf("%+v", p)
		}
	}
	if err := s.ForgetPacks("p1", "acme/LIB"); err != nil || kept(t, s, "p1", "acme/lib") != "" || kept(t, s, "p1", "acme/web") == "" {
		t.Fatalf("forgetting one: %v", err)
	}
	if err := s.ForgetPacks("p1", ""); err != nil || kept(t, s, "p1", "acme/web") != "" || kept(t, s, "p2", "acme/web") == "" {
		t.Fatalf("forgetting a project's: %v", err)
	}
	if err := errors.Join(s.ForgetPacks("p2", ""), s.ForgetPacks("P1", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(s.workspaces(), keptDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("empty directories are left: %v", err)
	}
	for _, p := range []string{"", ".", "..", keptDir, keptDir + "/..", keptDir + "/../acme", "/etc"} {
		if s.RemovePack(p) == nil {
			t.Errorf("removed %q", p)
		}
	}
	if _, err := s.OpenPack("p1", ""); err == nil {
		t.Error("opened a whole project")
	}
}

// KIN-345: an attempt outside the strict sandbox may leave anything in the cache: no link leads out of it, nothing blocks, what
// is no pack is found to be deleted, and read-only directories do not keep it.
func TestKeptPacksOfAHostileAttempt(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	outside := filepath.Join(t.TempDir(), "outside")
	mkfile(t, filepath.Join(outside, shaA+".pack"), 1)
	repo := func(name string) string {
		keep(t, s, "p1", "acme/"+name, shaA, "good")
		rel, _ := keptPath("p1", "acme/"+name)
		return filepath.Join(s.workspaces(), rel)
	}
	link, pipe, dirlink, sealed, junk := repo("link"), repo("pipe"), repo("dirlink"), repo("sealed"), repo("junk")
	pack := shaA + ".pack"
	if err := errors.Join(os.Remove(filepath.Join(link, pack)), os.Symlink(filepath.Join(outside, pack), filepath.Join(link, pack)),
		os.Remove(filepath.Join(pipe, pack)), syscall.Mkfifo(filepath.Join(pipe, pack), 0o600),
		os.RemoveAll(dirlink), os.Symlink(outside, dirlink),
		os.Chmod(sealed, 0o500), //nolint:gosec // G302: a directory
		os.Rename(filepath.Join(junk, pack), filepath.Join(junk, "x"))); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"link", "pipe", "dirlink", "junk"} {
		if got := kept(t, s, "p1", "acme/"+n); got != "" {
			t.Errorf("%s: %q", n, got)
		}
	}
	ps, err := s.KeptPacks()
	if err != nil || len(ps) != 5 {
		t.Fatalf("%+v %v", ps, err)
	}
	for _, p := range ps {
		if p.Used.IsZero() == strings.Contains(p.Path, "/sealed/") {
			t.Errorf("%+v", p)
		}
		if err := s.RemovePack(p.Path); err != nil {
			t.Error(err)
		}
	}
	if ps, err := s.KeptPacks(); err != nil || len(ps) != 0 {
		t.Errorf("left: %+v %v", ps, err)
	}
	if _, err := os.Stat(filepath.Join(outside, pack)); err != nil {
		t.Errorf("a file outside the cache is gone: %v", err)
	}
	if err := s.KeepPack("p1", "acme/lib", shaA, filepath.Join(outside, pack)); err == nil {
		t.Error("took a file from outside the workspaces")
	}
	if err := s.KeepPack("p1", "acme/lib", "../x", filepath.Join(s.workspaces(), "x")); err == nil {
		t.Error("kept under a name that is no commit")
	}
}
