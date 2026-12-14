package fsstore

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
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
	for _, p := range []string{"", ".", "..", keptDir + "/..", keptDir + "/../acme", "/etc"} {
		if s.RemovePack(domain.KeptPack{Path: p}) == nil {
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
		if err := s.RemovePack(p); err != nil {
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

// KIN-345 review: a pipe or a link in place of a directory of the cache neither blocks the runner nor leads a deletion to
// another directory of the workspaces; keeping a pack afterwards works.
func TestKeptDirectoriesReplacedByAHostileAttempt(t *testing.T) {
	t.Parallel()
	for depth, name := range []string{"cache", "project", "owner", "repository"} {
		for kind, plant := range map[string]func(p, victim string) error{
			"pipe": func(p, _ string) error { return syscall.Mkfifo(p, 0o600) },
			"link": func(p, victim string) error {
				rel, err := filepath.Rel(filepath.Dir(p), victim)
				return errors.Join(err, os.Symlink(rel, p))
			},
		} {
			t.Run(kind+" for the "+name, func(t *testing.T) {
				t.Parallel()
				s := Store{DataDir: t.TempDir()}
				keep(t, s, "p1", "acme/lib", shaA, "good")
				victim := filepath.Join(s.workspaces(), "acme")
				work := filepath.Join(victim, "lib", "work")
				mkfile(t, work, 1)
				if err := os.Chmod(filepath.Dir(work), 0o500); err != nil { //nolint:gosec // G302: a directory
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(filepath.Dir(work), 0o700) }) //nolint:gosec // G302: a directory
				rel, _ := keptPath("p1", "acme/lib")
				p := filepath.Join(s.workspaces(), filepath.Join(strings.Split(rel, "/")[:depth+1]...))
				if err := errors.Join(os.RemoveAll(p), plant(p, victim)); err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				go func() {
					defer close(done)
					if k, err := s.OpenPack("p1", "acme/lib"); err == nil {
						_ = k.Pack.Close()
						t.Error("opened a pack")
					}
					ps, err := s.KeptPacks()
					if err != nil {
						t.Error(err)
					}
					for _, k := range ps {
						if err := s.RemovePack(k); err != nil {
							t.Error(err)
						}
					}
					if err := s.ForgetPacks("p1", "acme/lib"); err != nil {
						t.Error(err)
					}
				}()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
					t.Fatal("the runner hangs")
				}
				fi, err := os.Stat(filepath.Dir(work))
				if _, werr := os.Stat(work); err != nil || werr != nil || fi.Mode().Perm() != 0o500 {
					t.Fatalf("another workspace was touched: %v %v %v", fi, err, werr)
				}
				keep(t, s, "p1", "acme/lib", shaB, "again")
				if got := kept(t, s, "p1", "acme/lib"); got != "b again" {
					t.Errorf("%q", got)
				}
			})
		}
	}
}

// KIN-345 review: neither a deep tree of read-only directories nor a flood of entries stays, hides packs from the limits or
// keeps the runner from keeping new ones.
func TestKeptDirectoriesFilledByAHostileAttempt(t *testing.T) {
	t.Parallel()
	for name, fill := range map[string]func(t *testing.T, s Store, repo string){
		"deep and read-only": func(t *testing.T, _ Store, repo string) {
			mkfile(t, filepath.Join(repo, "x", "y", "z", "w", "f"), 1)
			for _, d := range []string{"x/y/z/w", "x/y/z", "x/y", "x", "."} {
				if err := os.Chmod(filepath.Join(repo, d), 0o500); err != nil { //nolint:gosec // G302: a directory
					t.Fatal(err)
				}
			}
		},
		"many files for the repository": func(t *testing.T, _ Store, repo string) {
			for i := range maxListed + 5 {
				mkfile(t, filepath.Join(repo, strconv.Itoa(i)), 0)
			}
		},
		"many directories in the cache": func(t *testing.T, s Store, _ string) {
			for i := range maxListed + 5 {
				mkfile(t, filepath.Join(s.workspaces(), keptDir, strconv.Itoa(i), "f"), 0)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := Store{DataDir: t.TempDir()}
			keep(t, s, "p1", "acme/lib", shaA, "good")
			rel, _ := keptPath("p1", "acme/lib")
			fill(t, s, filepath.Join(s.workspaces(), rel))
			ps, err := s.KeptPacks()
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range ps {
				if p.Used.IsZero() {
					if err := s.RemovePack(p); err != nil {
						t.Error(err)
					}
				}
			}
			if err := s.EmptyTrash(); err != nil {
				t.Error(err)
			}
			if ps, err = s.KeptPacks(); err != nil || len(ps) > 1 || len(ps) == 1 && ps[0].Used.IsZero() {
				t.Errorf("left: %+v %v", ps, err)
			}
			keep(t, s, "p1", "acme/lib", shaB, "again")
			if got := kept(t, s, "p1", "acme/lib"); got != "b again" {
				t.Errorf("%q", got)
			}
			if _, err := os.Lstat(filepath.Join(s.workspaces(), trashDir)); err == nil {
				if err := s.EmptyTrash(); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

// KIN-345 review: emptying the trash at the same time never makes forgetting a pack fail.
func TestForgettingWhileTheTrashIsEmptied(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					_ = s.EmptyTrash()
				}
			}
		})
	}
	for range 300 {
		keep(t, s, "p1", "acme/lib", shaA, "good")
		if err := s.ForgetPacks("p1", ""); err != nil {
			t.Error(err)
			break
		}
		if got := kept(t, s, "p1", "acme/lib"); got != "" {
			t.Errorf("still there: %q", got)
			break
		}
	}
	close(stop)
	wg.Wait()
	if err := s.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if es, err := os.ReadDir(filepath.Join(s.workspaces(), trashDir)); err != nil || len(es) != 0 {
		t.Errorf("left in the trash: %v %v", es, err)
	}
}

// KIN-345 review: a pack that was kept or used after it was listed is not the one to delete.
func TestRemovePackLeavesANewerOne(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	keep(t, s, "p1", "acme/lib", shaA, "old")
	rel, _ := keptPath("p1", "acme/lib")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(s.workspaces(), rel, shaA+".pack"), old, old); err != nil {
		t.Fatal(err)
	}
	listed, err := s.KeptPacks()
	if err != nil || len(listed) != 1 {
		t.Fatalf("%+v %v", listed, err)
	}
	keep(t, s, "p1", "acme/lib", shaA, "new")
	if err := s.RemovePack(listed[0]); err != nil || kept(t, s, "p1", "acme/lib") != "a new" {
		t.Fatalf("the newer pack is gone: %v", err)
	}
	if listed, err = s.KeptPacks(); err != nil || len(listed) != 1 {
		t.Fatalf("%+v %v", listed, err)
	}
	if err := s.RemovePack(listed[0]); err != nil || kept(t, s, "p1", "acme/lib") != "" {
		t.Fatalf("still there: %v", err)
	}
}
