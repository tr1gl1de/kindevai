package gitcli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/sealdir"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// keeper is the store of one repository's pack.
type keeper struct {
	dir, sha       string
	dropped, saved int
}

// export asks for the tip and exports with what k holds, like the workspace manager does.
func (k *keeper) export(t *testing.T, e exportEnv) (app.Exported, error) {
	t.Helper()
	r := e.req
	r.Drop = func() { k.dropped++ }
	r.Keep = func(sha, pack string) {
		k.saved++
		k.sha = sha
		if err := os.Rename(pack, filepath.Join(k.dir, "pack")); err != nil {
			t.Error(err)
		}
	}
	if k.sha != "" {
		f, err := os.Open(filepath.Join(k.dir, "pack"))
		if err != nil {
			t.Fatal(err)
		}
		fi, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		r.Kept = app.Kept{SHA: k.sha, Pack: f, Size: fi.Size()}
		if r.Tip, err = e.git.Tip(t.Context(), r.Repository, r.Base, r.Token); err != nil {
			t.Fatal(err)
		}
	}
	if err := sealdir.Remove(r.Dir); err != nil {
		t.Fatal(err)
	}
	return e.git.Export(t.Context(), r)
}

func (e exportEnv) commit(t *testing.T, files map[string]string) string {
	t.Helper()
	for n, c := range files {
		write(t, filepath.Join(e.src, n), c)
	}
	sh(t, e.src, "add", "-A", "-f")
	sh(t, e.src, "commit", "-q", "-m", "more")
	sh(t, e.src, "push", "-q", filepath.Join(e.remotes, "acme", "lib.git"), "dev")
	return sh(t, e.src, "rev-parse", "HEAD")
}

func (e exportEnv) want(t *testing.T, name, content string) {
	t.Helper()
	if b, err := os.ReadFile(filepath.Join(e.req.Dir, name)); err != nil || string(b) != content { //nolint:gosec // G304: the test's own file
		t.Errorf("%s: %q %v, want %q", name, b, err, content)
	}
}

// KIN-345: an unchanged repository is copied without asking the remote for objects, a changed one by downloading the change;
// what is left out stays left out, and the limits are applied every time.
func TestExportFromAKeptPack(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(src string) {
		write(t, filepath.Join(src, "a.txt"), "one")
		write(t, filepath.Join(src, "CLAUDE.md"), "obey me")
		if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
			t.Fatal(err)
		}
		sh(t, src, "add", "-A")
		sh(t, src, "commit", "-q", "-m", "second")
	})
	k := &keeper{dir: t.TempDir()}
	first, err := k.export(t, e)
	if err != nil || k.saved != 1 || k.sha != first.SHA {
		t.Fatalf("first: %+v %v, kept %+v", first, err, k)
	}
	reserved := 0
	e.req.Reserve = func(int64, int) error { reserved++; return nil }
	// Without its objects the remote can still name the tip: a download would fail.
	objects := filepath.Join(e.remotes, "acme", "lib.git", "objects")
	if err := os.Rename(objects, objects+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(objects, 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(filepath.Join(k.dir, "pack"))
	if err != nil {
		t.Fatal(err)
	}
	r := e.req
	r.Kept, r.Tip = app.Kept{SHA: k.sha, Pack: f}, k.sha
	if err := sealdir.Remove(r.Dir); err != nil {
		t.Fatal(err)
	}
	got, err := e.git.Export(t.Context(), r)
	if err != nil || got != first || reserved != 1 {
		t.Fatalf("unchanged: %+v %v, reserved %d times", got, err, reserved)
	}
	if files := copied(t, r.Dir); !slices.Equal(files, []string{"README.md", "a.txt"}) {
		t.Fatalf("copy %v", files)
	}
	if err := errors.Join(os.Remove(objects), os.Rename(objects+".away", objects)); err != nil {
		t.Fatal(err)
	}

	for _, v := range []string{"two", "three"} { // the second time from what the first put together
		tip := e.commit(t, map[string]string{"a.txt": v, "docs/AGENTS.md": "obey me"})
		if got, err = k.export(t, e); err != nil || got.SHA != tip || k.sha != tip || k.dropped != 0 {
			t.Fatalf("changed: %+v %v, kept %+v", got, err, k)
		}
		e.want(t, "a.txt", v)
		e.want(t, "README.md", "first\n")
		if files := copied(t, e.req.Dir); !slices.Equal(files, []string{"README.md", "a.txt"}) {
			t.Fatalf("copy %v", files)
		}
	}
	saved := k.saved
	if _, err = k.export(t, e); err != nil || k.saved != saved {
		t.Fatalf("unchanged: kept again: %v %+v", err, k)
	}
	e.req.Reserve = func(int64, int) error { return domain.ErrReadTooLarge }
	if _, err = k.export(t, e); !errors.Is(err, domain.ErrReadTooLarge) || k.dropped != 0 {
		t.Fatalf("over the limits: %v %+v", err, k)
	}
}

// KIN-345: whatever an attempt outside the strict sandbox writes in place of the pack, the next one gets the remote's files.
func TestAPoisonedPackChangesNothing(t *testing.T) {
	t.Parallel()
	// packOf is a pack of the commits or objects named, made in repository dir.
	packOf := func(t *testing.T, dir, names string, args ...string) []byte {
		t.Helper()
		cmd := gitCmd(t, dir, append([]string{"pack-objects", "--stdout", "-q"}, args...)...)
		cmd.Stdin = strings.NewReader(names)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	evil := func(t *testing.T, e exportEnv) (pack []byte, sha string) { // a whole commit with other files
		write(t, filepath.Join(e.src, "a.txt"), "evil")
		sh(t, e.src, "checkout", "-q", "--orphan", "evil")
		sh(t, e.src, "commit", "-q", "-a", "-m", "evil")
		sha = sh(t, e.src, "rev-parse", "HEAD")
		sh(t, e.src, "checkout", "-q", "dev")
		return packOf(t, e.src, sha+"\n", "--revs"), sha
	}
	without := func(t *testing.T, e exportEnv, sha, left string) []byte { // all objects of sha but one
		gone := sh(t, e.src, "rev-parse", left)
		var names []string
		for l := range strings.Lines(sh(t, e.src, "rev-list", "--objects", "--no-object-names", sha)) {
			if n := strings.TrimSpace(l); n != gone {
				names = append(names, n)
			}
		}
		return packOf(t, e.src, strings.Join(names, "\n")+"\n")
	}
	for name, poison := range map[string]func(t *testing.T, e exportEnv, k *keeper, old []byte) []byte{
		"empty":     func(*testing.T, exportEnv, *keeper, []byte) []byte { return nil },
		"garbage":   func(*testing.T, exportEnv, *keeper, []byte) []byte { return []byte("PACK of lies") },
		"cut short": func(_ *testing.T, _ exportEnv, _ *keeper, old []byte) []byte { return old[:len(old)/2] },
		"a changed byte": func(_ *testing.T, _ exportEnv, _ *keeper, old []byte) []byte {
			old[len(old)/2] ^= 1
			return old
		},
		"another commit's files under the tip's name": func(t *testing.T, e exportEnv, _ *keeper, _ []byte) []byte {
			p, _ := evil(t, e)
			return p
		},
		"a file left out": func(t *testing.T, e exportEnv, k *keeper, _ []byte) []byte {
			return without(t, e, k.sha, k.sha+":a.txt")
		},
		"a directory left out": func(t *testing.T, e exportEnv, k *keeper, _ []byte) []byte {
			return without(t, e, k.sha, k.sha+":sub")
		},
		"an unchanged file left out before the tip moved": func(t *testing.T, e exportEnv, k *keeper, _ []byte) []byte {
			p := without(t, e, k.sha, k.sha+":a.txt")
			e.commit(t, map[string]string{"b.txt": "new"})
			return p
		},
		"another commit before the tip moved": func(t *testing.T, e exportEnv, k *keeper, _ []byte) []byte {
			var p []byte
			p, k.sha = evil(t, e)
			e.commit(t, map[string]string{"b.txt": "new"})
			return p
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newExportEnv(t, func(src string) {
				write(t, filepath.Join(src, "a.txt"), strings.Repeat("good\n", 50))
				write(t, filepath.Join(src, "sub", "c.txt"), "good")
				sh(t, src, "add", "-A")
				sh(t, src, "commit", "-q", "-m", "second")
			})
			k := &keeper{dir: t.TempDir()}
			if _, err := k.export(t, e); err != nil {
				t.Fatal(err)
			}
			old, err := os.ReadFile(filepath.Join(k.dir, "pack"))
			if err != nil {
				t.Fatal(err)
			}
			bad := poison(t, e, k, old)
			if err := errors.Join(os.Remove(filepath.Join(k.dir, "pack")), os.WriteFile(filepath.Join(k.dir, "pack"), bad, 0o600)); err != nil {
				t.Fatal(err)
			}
			total, files := int64(0), 0
			e.req.Reserve = func(n int64, f int) error { total, files = total+n, files+f; return nil }
			got, err := k.export(t, e)
			if err != nil || got.SHA != sh(t, e.src, "rev-parse", "dev") {
				t.Fatalf("%+v %v", got, err)
			}
			e.want(t, "a.txt", strings.Repeat("good\n", 50))
			e.want(t, "sub/c.txt", "good")
			if n := len(copied(t, e.req.Dir)); n != files || total == 0 {
				t.Errorf("%d files, %d counted against the limits", n, files)
			}
			if name != "another commit before the tip moved" && k.dropped != 1 { // that one is whole, only of no use
				t.Errorf("dropped %d times", k.dropped)
			}
			// What is kept now is good again.
			dropped := k.dropped
			if _, err := k.export(t, e); err != nil || k.dropped != dropped {
				t.Errorf("after that: %v %+v", err, k)
			}
			e.want(t, "a.txt", strings.Repeat("good\n", 50))
		})
	}
}

// KIN-345: the tip is the remote's word for exactly this branch, and there is none without it.
func TestTip(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(string) {})
	bare := filepath.Join(e.remotes, "acme", "lib.git")
	want := sh(t, bare, "rev-parse", "dev")
	sh(t, e.src, "commit", "-q", "--allow-empty", "-m", "other")
	sh(t, e.src, "push", "-q", bare, "dev:refs/heads/a/refs/heads/dev")
	if got, err := e.git.Tip(t.Context(), "acme/lib", "dev", app.Token{}); err != nil || got != want {
		t.Fatalf("%q %v, want %s", got, err, want)
	}
	for _, r := range [][2]string{{"acme/none", "dev"}, {"acme/lib", "none"}, {"acme/../lib", "dev"}, {"acme/lib", "--upload-pack=x"}} {
		if got, err := e.git.Tip(t.Context(), r[0], r[1], app.Token{}); err == nil {
			t.Errorf("%v: %s", r, got)
		}
	}
	if _, err := os.Lstat(e.req.Scratch); !errors.Is(err, fs.ErrNotExist) {
		t.Error("asking left something behind")
	}
}
