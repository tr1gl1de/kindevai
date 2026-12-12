//go:build unix

package clidir_test

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/clidir"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm/npmtest"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

func pkg(t *testing.T, v string) domain.Package {
	t.Helper()
	s, _ := domain.SpecOf("codex")
	ver, _ := protocol.ParseVersion(v)
	p, err := s.Package(domain.Platform{OS: "linux", Arch: "amd64"}, ver)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func script(v string) string { return "#!/bin/sh\necho codex-cli " + v + "\n" }

func dir(t *testing.T) clidir.Dir {
	t.Helper()
	return clidir.Dir{Root: filepath.Join(t.TempDir(), "home", ".local", "share", "kindevai-clis"),
		Free: func(string) (uint64, error) { return 10 << 30, nil }}
}

func install(t *testing.T, d clidir.Dir, p domain.Package, entries ...npmtest.Entry) error {
	t.Helper()
	s, err := d.Begin()
	if err != nil {
		return err
	}
	defer s.Close()
	if _, err := s.Write(npmtest.Tarball(entries...)); err != nil {
		return err
	}
	if err := s.Unpack(t.Context(), p); err != nil {
		return err
	}
	if err := s.Check(t.Context(), p); err != nil {
		return err
	}
	return s.Activate(p)
}

func bin(p domain.Package, body string) npmtest.Entry {
	return npmtest.Entry{Name: p.Entry, Body: body, Mode: 0o755}
}

func notFound(string) (string, error) { return "", errors.New("not on the PATH") }

func TestInstallAndUpdate(t *testing.T) {
	t.Parallel()
	d := dir(t)
	if _, err := d.LookPath(notFound)("codex"); err == nil {
		t.Fatal("found before the install")
	}
	versions := []string{"0.170.0", "0.171.0", "0.172.0"}
	for _, v := range versions {
		p := pkg(t, v)
		if err := install(t, d, p, bin(p, script(v)), npmtest.Entry{Name: "vendor/x86_64-unknown-linux-musl/codex-path/rg", Body: "x", Mode: 0o755}); err != nil {
			t.Fatal(err)
		}
		if got, ok := d.Release("codex"); !ok || got.String() != v {
			t.Fatalf("release %v, %v; want %s", got, ok, v)
		}
	}
	path, err := d.LookPath(notFound)("codex")
	if err != nil || path != filepath.Join(d.Root, "bin", "codex") || !d.Owns(path) {
		t.Fatalf("look up: %s, %v", path, err)
	}
	// The package keeps npm's layout, so the sandbox exposes it as a whole.
	target, _ := filepath.EvalSymlinks(path)
	if !strings.Contains(target, "/node_modules/@openai/codex/vendor/") {
		t.Fatalf("target %s", target)
	}
	// The previous release stays for running tasks, older ones and the staging directory are gone.
	for rel, want := range map[string]bool{"codex/0.172.0": true, "codex/0.171.0": true, "codex/0.170.0": false} {
		if _, err := os.Stat(filepath.Join(d.Root, rel)); (err == nil) != want {
			t.Errorf("%s: %v", rel, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(d.Root, ".staging-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestThePATHComesFirst(t *testing.T) {
	t.Parallel()
	d, p := dir(t), pkg(t, "0.170.0")
	if err := install(t, d, p, bin(p, script("0.170.0"))); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(own, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: an executable
		t.Fatal(err)
	}
	got, err := d.LookPath(func(string) (string, error) { return own, nil })("codex")
	if err != nil || got != own || d.Owns(got) {
		t.Fatalf("%s, %v", got, err)
	}
	if _, err := d.LookPath(notFound)("git"); err == nil {
		t.Fatal("another tool was looked up in the CLI directory")
	}
}

func TestAFailedInstallChangesNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		entries func(domain.Package) []npmtest.Entry
		code    string
	}{
		"does not start":  {func(p domain.Package) []npmtest.Entry { return []npmtest.Entry{bin(p, "#!/bin/sh\nexit 3\n")} }, protocol.InstallErrDoesNotRun},
		"another release": {func(p domain.Package) []npmtest.Entry { return []npmtest.Entry{bin(p, script("0.1.0"))} }, protocol.InstallErrPackage},
		"no binary":       {func(domain.Package) []npmtest.Entry { return []npmtest.Entry{{Name: "README.md", Body: "hi"}} }, protocol.InstallErrPackage},
		"a path outside": {func(p domain.Package) []npmtest.Entry {
			return []npmtest.Entry{bin(p, script("0.171.0")), {Name: "../../evil", Body: "x"}}
		}, protocol.InstallErrPackage},
		"an absolute path": {func(p domain.Package) []npmtest.Entry {
			return []npmtest.Entry{{Name: "/tmp/evil", Raw: true, Body: "x"}}
		}, protocol.InstallErrPackage},
		"a symlink": {func(p domain.Package) []npmtest.Entry {
			return []npmtest.Entry{{Name: p.Entry, Type: tar.TypeSymlink, Link: "/bin/sh"}}
		}, protocol.InstallErrPackage},
		"the same file twice": {func(p domain.Package) []npmtest.Entry { return []npmtest.Entry{bin(p, script("0.171.0")), bin(p, "x")} }, protocol.InstallErrDirectory},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, old, p := dir(t), pkg(t, "0.170.0"), pkg(t, "0.171.0")
			if err := install(t, d, old, bin(old, script("0.170.0"))); err != nil {
				t.Fatal(err)
			}
			if err := install(t, d, p, c.entries(p)...); domain.CodeOf(err) != c.code {
				t.Fatalf("%v, want %s", err, c.code)
			}
			if v, ok := d.Release("codex"); !ok || v.String() != "0.170.0" {
				t.Fatalf("current release %v, %v", v, ok)
			}
			if left, _ := filepath.Glob(filepath.Join(d.Root, ".staging-*")); len(left) != 0 {
				t.Errorf("left behind: %v", left)
			}
		})
	}
}

// KIN-285's rule: nothing that someone else could have put or changed there is run.
func TestLookupTrustsOnlyAPrivateDirectory(t *testing.T) {
	t.Parallel()
	for name, spoil := range map[string]func(d clidir.Dir, target string) error{
		"root others can write":   func(d clidir.Dir, _ string) error { return os.Chmod(d.Root, 0o777) },                       //nolint:gosec // G302: the point
		"bin group can write":     func(d clidir.Dir, _ string) error { return os.Chmod(filepath.Join(d.Root, "bin"), 0o770) }, //nolint:gosec // G302
		"binary others can write": func(_ clidir.Dir, target string) error { return os.Chmod(target, 0o777) },                  //nolint:gosec // G302
		"a link out of it": func(d clidir.Dir, _ string) error {
			l := filepath.Join(d.Root, "bin", "codex")
			return errors.Join(os.Remove(l), os.Symlink("/bin/sh", l))
		},
		"a relative link out of it": func(d clidir.Dir, _ string) error {
			l := filepath.Join(d.Root, "bin", "codex")
			return errors.Join(os.Remove(l), os.Symlink("../../../../../evil", l))
		},
		"a link on the way": func(d clidir.Dir, _ string) error {
			v := filepath.Join(d.Root, "codex", "0.170.0")
			return errors.Join(os.Rename(v, v+"-moved"), os.Symlink(v+"-moved", v))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, p := dir(t), pkg(t, "0.170.0")
			if err := install(t, d, p, bin(p, script("0.170.0"))); err != nil {
				t.Fatal(err)
			}
			target, _ := filepath.EvalSymlinks(filepath.Join(d.Root, "bin", "codex"))
			if err := spoil(d, target); err != nil {
				t.Fatal(err)
			}
			if got, err := d.Lookup("codex"); err == nil {
				t.Fatalf("trusted %s", got)
			}
		})
	}
}

func TestBeginChecksSpaceAndLock(t *testing.T) {
	t.Parallel()
	d := dir(t)
	full := clidir.Dir{Root: d.Root, Free: func(string) (uint64, error) { return 100 << 20, nil }}
	if _, err := full.Begin(); domain.CodeOf(err) != protocol.InstallErrNoSpace {
		t.Fatal(err)
	}
	stale := filepath.Join(d.Root, ".staging-old")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := d.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := os.Stat(stale); err == nil {
		t.Error("a killed install's files stayed")
	}
	if _, err := d.Begin(); err == nil {
		t.Fatal("two installs at once")
	}
}
