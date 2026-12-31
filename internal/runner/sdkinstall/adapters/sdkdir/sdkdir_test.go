//go:build unix

package sdkdir

import (
	"archive/tar"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/sdktest"
)

var linux = domain.Platform{OS: "linux", Arch: "amd64"}

func release(sdk string, major, minor, patch int) domain.Release {
	return domain.Release{SDK: sdk, Version: protocol.Version{Major: major, Minor: minor, Patch: patch}, Platform: linux}
}

var (
	go1275  = release(domain.SDKGo, 1, 27, 5)
	node26  = release(domain.SDKNode, 26, 15, 1)
	someSum = strings.Repeat("ab", 32)
	at      = time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
)

// newDir is an SDK directory below a data directory that does not exist yet.
func newDir(t *testing.T) Dir {
	t.Helper()
	d := Dir{Root: filepath.Join(t.TempDir(), "data", "sdks"), Free: func(string) (uint64, error) { return 8 << 30, nil }}
	t.Cleanup(func() { _ = d.Destroy() }) // releases are read-only
	return d
}

// install runs a whole install of the archive.
func install(t *testing.T, d Dir, rel domain.Release, archive []byte) (domain.Installed, error) {
	t.Helper()
	s, err := d.Begin(t.Context(), rel)
	if err != nil {
		return domain.Installed{}, err
	}
	defer s.Close()
	if _, err := s.Write(archive); err != nil {
		return domain.Installed{}, err
	}
	if err := s.Unpack(t.Context(), rel); err != nil {
		return domain.Installed{}, err
	}
	if err := s.Check(t.Context(), rel); err != nil {
		return domain.Installed{}, err
	}
	return s.Activate(rel, someSum, true, at)
}

// names lists what is in dir, without the lock.
func names(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), lockPrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// An install needs no root: everything lands below the data directory, private to the runner's user, read-only,
// and appears under its version only when it is complete.
func TestInstallIntoThePrivateDirectory(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("the runner does not install as root")
	}
	d := newDir(t)
	for _, rel := range []domain.Release{go1275, node26} {
		in, err := install(t, d, rel, sdktest.Archive(t, rel))
		if err != nil {
			t.Fatalf("%s: %v", rel.SDK, err)
		}
		if in.Release != rel || in.SHA256 != someSum || !in.InstalledAt.Equal(at) || !in.UsedAt.Equal(at) {
			t.Fatalf("%s: installed %+v", rel.SDK, in)
		}
		got, err := d.Lookup(rel)
		if err != nil || got != in {
			t.Fatalf("%s: lookup %+v, %v", rel.SDK, got, err)
		}
	}
	for p, want := range map[string]os.FileMode{
		d.Root:                                    os.ModeDir | 0o700,
		filepath.Join(d.Root, "go"):               os.ModeDir | 0o700,
		filepath.Join(d.Root, "go/1.27.5"):        os.ModeDir | 0o700,
		filepath.Join(d.Root, "go/1.27.5/bin"):    os.ModeDir | 0o555,
		d.BinDir(go1275) + "/go":                  0o555,
		filepath.Join(d.Root, "go/1.27.5/src"):    os.ModeDir | 0o555,
		d.Root + "/go/1.27.5/src/fmt/print.go":    0o444,
		d.BinDir(node26) + "/node":                0o555,
		d.BinDir(node26) + "/npm":                 os.ModeSymlink | 0o777,
		filepath.Join(d.Root, "node/26.15.1/lib"): os.ModeDir | 0o555,
	} {
		fi, err := os.Lstat(p)
		if err != nil || fi.Mode() != want {
			t.Errorf("%s: mode %v, %v; want %v", p, fi.Mode(), err, want)
		}
	}
	if got, _ := os.Readlink(d.BinDir(node26) + "/npx"); got != "../lib/node_modules/npm/bin/npx-cli.js" {
		t.Errorf("npx leads to %q", got)
	}
	if got := names(t, d.Root); len(got) != 2 { // no staging directory, no archive
		t.Errorf("left in the directory: %v", got)
	}
	// Nobody writes into a release, the task that runs with it included.
	if err := os.WriteFile(d.BinDir(node26)+"/evil", []byte("x"), 0o755); err == nil {
		t.Error("a file was added to an installed release")
	}
	if got := d.Installed(domain.SDKGo, linux); len(got) != 1 || got[0].Release != go1275 {
		t.Errorf("installed Go: %+v", got)
	}
}

func TestSeveralVersionsLiveSideBySideNewestFirst(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	for _, patch := range []int{4, 5, 0} {
		rel := release(domain.SDKGo, 1, 27, patch)
		if _, err := install(t, d, rel, sdktest.Archive(t, rel)); err != nil {
			t.Fatal(err)
		}
	}
	got := d.Installed(domain.SDKGo, linux)
	if len(got) != 3 || got[0].Release.Version.Patch != 5 || got[1].Release.Version.Patch != 4 || got[2].Release.Version.Patch != 0 {
		t.Fatalf("installed: %+v", got)
	}
	if got := d.Installed(domain.SDKNode, linux); len(got) != 0 {
		t.Fatalf("installed Node: %+v", got)
	}
}

// An archive that leaves its directory, brings links or is larger than an SDK is rejected with the code "package"
// and nothing of it appears among the installed releases.
func TestUnacceptableArchivesAreRejected(t *testing.T) {
	t.Parallel()
	goEntries := func(extra ...sdktest.Entry) []sdktest.Entry { return append(sdktest.Entries(go1275), extra...) }
	nodeEntries := func(extra ...sdktest.Entry) []sdktest.Entry { return append(sdktest.Entries(node26), extra...) }
	many := sdktest.Entries(go1275)
	for i := range domain.MaxFiles {
		many = append(many, sdktest.Entry{Name: "go/pkg/" + strings.Repeat("d", 1+i%7) + "/", Type: tar.TypeDir})
	}
	for _, c := range []struct {
		name    string
		rel     domain.Release
		archive []byte
	}{
		{"a name that climbs out", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/../../evil", Body: "x"}))},
		{"a name that climbs out of the SDK directory", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/bin/../../../../evil", Body: "x"}))},
		{"an absolute name", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "/etc/cron.d/evil", Body: "x"}))},
		{"a file beside the top directory", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "evil", Body: "x"}))},
		{"another top directory", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go2/bin/go", Body: "x"}))},
		{"a symbolic link in Go", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/bin/sh", Type: tar.TypeSymlink, Link: "/bin/sh"}))},
		{"a link out of the directory", node26, sdktest.Tar(t, nodeEntries(sdktest.Entry{Name: node26.Top() + "/bin/evil", Type: tar.TypeSymlink, Link: "../../../../../etc/passwd"}))},
		{"a known link with another target", node26, sdktest.Tar(t, append([]sdktest.Entry{{Name: node26.Top() + "/bin/npm", Type: tar.TypeSymlink, Link: "/bin/sh"}}, sdktest.Entries(node26)[:5]...))},
		{"a known link to a missing file", node26, sdktest.Tar(t, append(sdktest.Entries(node26)[:3], sdktest.Entry{Name: node26.Top() + "/bin/corepack", Type: tar.TypeSymlink, Link: "../lib/node_modules/corepack/dist/corepack.js"}))},
		{"a hard link", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/bin/go2", Type: tar.TypeLink, Link: "go/bin/go"}))},
		{"a device", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/dev", Type: tar.TypeChar}))},
		{"a pipe", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/pipe", Type: tar.TypeFifo}))},
		{"the same file twice", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/bin/go", Body: sdktest.Script("evil"), Mode: 0o755}))},
		{"a file through a link", node26, sdktest.Tar(t, nodeEntries(sdktest.Entry{Name: node26.Top() + "/bin/npm/x", Body: "x"}))},
		{"more bytes than an SDK unpacks to", go1275, sdktest.Tar(t, goEntries(sdktest.Entry{Name: "go/big", Size: domain.MaxUnpacked + 1}))},
		{"more entries than an SDK has", go1275, sdktest.Tar(t, many)},
		{"no command", go1275, sdktest.Tar(t, []sdktest.Entry{{Name: "go/VERSION", Body: "go1.27.5"}})},
		{"a command that is not executable", go1275, sdktest.Tar(t, []sdktest.Entry{{Name: "go/bin/go", Body: sdktest.Script("go1.27.5")}})},
		{"another SDK's archive", node26, sdktest.Archive(t, go1275)},
		{"not an archive", go1275, []byte("<html>blocked by the proxy</html>")},
		{"a cut archive", go1275, sdktest.Archive(t, go1275)[:60]},
		{"another version", go1275, sdktest.Archive(t, release(domain.SDKGo, 1, 27, 4))},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDir(t)
			_, err := install(t, d, c.rel, c.archive)
			if err == nil || domain.CodeOf(err) != domain.ErrPackage {
				t.Fatalf("install: %v, want the code %s", err, domain.ErrPackage)
			}
			if got := names(t, d.Root); len(got) != 0 {
				t.Errorf("left in the directory: %v", got)
			}
			if _, err := d.Lookup(c.rel); err == nil {
				t.Error("the release is installed")
			}
			if got := names(t, filepath.Dir(filepath.Dir(d.Root))); len(got) != 1 { // only data/
				t.Errorf("written outside the data directory: %v", got)
			}
		})
	}
}

func TestACommandThatDoesNotStartIsNotInstalled(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	broken := sdktest.Tar(t, []sdktest.Entry{{Name: "go/bin/go", Body: "#!/bin/sh\nexit 3\n", Mode: 0o755}})
	if _, err := install(t, d, go1275, broken); domain.CodeOf(err) != domain.ErrDoesNotRun {
		t.Fatalf("install: %v", err)
	}
	if _, err := d.Lookup(go1275); err == nil {
		t.Error("the release is installed")
	}
}

func TestNoSpaceAndABusyDirectory(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	d.Free = func(string) (uint64, error) { return domain.MinFree - 1, nil }
	if _, err := d.Begin(t.Context(), go1275); domain.CodeOf(err) != domain.ErrNoSpace {
		t.Fatalf("begin: %v", err)
	}
	if got := names(t, d.Root); len(got) != 0 {
		t.Fatalf("left in the directory: %v", got)
	}
	d.Free = func(string) (uint64, error) { return domain.MinFree, nil }
	first, err := d.Begin(t.Context(), go1275)
	if err != nil {
		t.Fatal(err)
	}
	// A second install of the release waits for the first one, and gives up with its context.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := d.Begin(ctx, go1275); err == nil || ctx.Err() == nil {
		t.Fatalf("second begin: %v", err)
	}
	// Another SDK and another version of this one do not wait, and leave the running install's files alone.
	for _, rel := range []domain.Release{node26, release(domain.SDKGo, 1, 27, 4)} {
		other, err := d.Begin(t.Context(), rel)
		if err != nil {
			t.Fatalf("begin of %s %s next to a running install: %v", rel.SDK, rel.Version, err)
		}
		other.Close()
	}
	if _, err := first.Write([]byte("archive")); err != nil {
		t.Fatalf("the running install after another one began: %v", err)
	}
	if _, err := os.Stat(first.dir); err != nil {
		t.Fatalf("the running install's staging directory: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		s, err := d.Begin(t.Context(), go1275)
		if err == nil {
			s.Close()
		}
		done <- err
	}()
	first.Close()
	if err := <-done; err != nil {
		t.Fatalf("begin after the first install ended: %v", err)
	}
	if ents, _ := os.ReadDir(d.Root); len(ents) != 0 { // no lock file stays behind
		t.Fatalf("left in the directory: %v", ents)
	}
}

func TestBeginClearsWhatAKilledInstallLeft(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	if _, err := install(t, d, go1275, sdktest.Archive(t, go1275)); err != nil {
		t.Fatal(err)
	}
	for _, left := range []string{stagingPrefix + "123/release/bin", stagingPrefix + "go-1.27.5-77/release/bin", stagingPrefix + "node-26.15.1-5/release/lib",
		trashPrefix + "9/release/src"} {
		if err := os.MkdirAll(filepath.Join(d.Root, left), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(d.Root, left), 0o555); err != nil { // as a release's directories are
			t.Fatal(err)
		}
	}
	s, err := d.Begin(t.Context(), go1275)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := names(t, d.Root); len(got) != 1 || got[0] != "go" {
		t.Fatalf("in the directory: %v", got)
	}
}

// A release is used only while it is the runner's own: a directory others can write to, a link in its place or a
// description of another release is not one.
func TestLookupRefusesWhatIsNotTheRunnersOwn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		spoil func(t *testing.T, d Dir)
	}{
		{"the directory is writable by the group", func(t *testing.T, d Dir) { chmod(t, filepath.Join(d.Root, "go/1.27.5"), 0o770) }},
		{"bin is writable by others", func(t *testing.T, d Dir) { chmod(t, d.BinDir(go1275), 0o777) }},
		{"the root is writable by others", func(t *testing.T, d Dir) { chmod(t, d.Root, 0o777) }},
		{"the command is writable by others", func(t *testing.T, d Dir) { chmod(t, d.BinDir(go1275)+"/go", 0o777) }},
		{"the command is not executable", func(t *testing.T, d Dir) { chmod(t, d.BinDir(go1275)+"/go", 0o444) }},
		{"the release is a link", func(t *testing.T, d Dir) {
			other := filepath.Join(t.TempDir(), "elsewhere")
			if err := os.Rename(filepath.Join(d.Root, "go/1.27.5"), other); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = removeTree(other) })
			if err := os.Symlink(other, filepath.Join(d.Root, "go/1.27.5")); err != nil {
				t.Fatal(err)
			}
		}},
		{"the command is a link", func(t *testing.T, d Dir) {
			chmod(t, d.BinDir(go1275), 0o700)
			if err := os.Remove(d.BinDir(go1275) + "/go"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("/bin/sh", d.BinDir(go1275)+"/go"); err != nil {
				t.Fatal(err)
			}
		}},
		{"the description is of another version", func(t *testing.T, d Dir) {
			if err := os.Rename(filepath.Join(d.Root, "go/1.27.5"), filepath.Join(d.Root, "go/1.27.4")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(d.Root, "go/1.27.4"), filepath.Join(d.Root, "go/1.27.5")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(d.Root, "go/1.27.5", metaName), []byte(`{"sdk":"go","version":"1.27.4","sha256":"`+someSum+`"}`), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"no description", func(t *testing.T, d Dir) {
			if err := os.Remove(filepath.Join(d.Root, "go/1.27.5", metaName)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := newDir(t)
			if _, err := install(t, d, go1275, sdktest.Archive(t, go1275)); err != nil {
				t.Fatal(err)
			}
			c.spoil(t, d)
			if in, err := d.Lookup(go1275); err == nil {
				t.Fatalf("lookup: %+v", in)
			}
			if got := d.Installed(domain.SDKGo, linux); len(got) != 0 {
				t.Fatalf("installed: %+v", got)
			}
			// The next install replaces it.
			chmod(t, d.Root, 0o700)
			if _, err := install(t, d, go1275, sdktest.Archive(t, go1275)); err != nil {
				t.Fatalf("installing over it: %v", err)
			}
		})
	}
	d := newDir(t)
	if _, err := d.Lookup(domain.Release{SDK: "../../etc", Version: go1275.Version}); err == nil {
		t.Error("an SDK outside the list was looked up")
	}
}

func chmod(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func TestTouchAndRemove(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	if _, err := install(t, d, node26, sdktest.Archive(t, node26)); err != nil {
		t.Fatal(err)
	}
	later := at.Add(48 * time.Hour)
	if err := d.Touch(node26, later); err != nil {
		t.Fatal(err)
	}
	if in, err := d.Lookup(node26); err != nil || !in.UsedAt.Equal(later) || !in.InstalledAt.Equal(at) {
		t.Fatalf("after touch: %+v, %v", in, err)
	}
	// The release is gone with Remove; its files, moved aside, go with purge.
	purge, err := d.Remove(node26)
	if err != nil || purge == nil {
		t.Fatalf("remove: purge %v, %v", purge != nil, err)
	}
	if _, err := d.Lookup(node26); err == nil {
		t.Fatal("still installed")
	}
	if len(d.Installed(domain.SDKNode, linux)) != 0 {
		t.Fatal("still listed")
	}
	if got := names(t, d.Root); len(got) != 2 || !strings.HasPrefix(got[0], trashPrefix) || got[1] != "node" {
		t.Fatalf("in the directory before the purge: %v", got)
	}
	purge()
	if got := names(t, d.Root); len(got) != 1 || got[0] != "node" {
		t.Fatalf("in the directory: %v", got)
	}
	if purge, err := d.Remove(node26); err != nil || purge != nil {
		t.Fatalf("removing what is not there: purge %v, %v", purge != nil, err)
	}
	if err := d.Touch(node26, later); err == nil {
		t.Fatal("touched what is not there")
	}
	if err := d.Checked(node26, later); err == nil {
		t.Fatal("marked what is not there")
	}
}

// What the index said of a version when it was installed (a long-term support line or not) is kept with the
// release.
func TestStableIsKeptWithTheRelease(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	current := release(domain.SDKNode, 27, 1, 0)
	for rel, stable := range map[domain.Release]bool{node26: true, current: false} {
		s, err := d.Begin(t.Context(), rel)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = s.Write(sdktest.Archive(t, rel))
		if err := s.Unpack(t.Context(), rel); err != nil {
			t.Fatal(err)
		}
		in, err := s.Activate(rel, someSum, stable, at)
		s.Close()
		if err != nil || in.Stable != stable {
			t.Fatalf("%s: %+v, %v", rel.Version, in, err)
		}
	}
	got := d.Installed(domain.SDKNode, linux)
	if len(got) != 2 || got[0].Release != current || got[0].Stable || got[1].Release != node26 || !got[1].Stable {
		t.Fatalf("installed: %+v", got)
	}
}

// The time the index was last asked is kept with the release, apart from its last use.
func TestChecked(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	in, err := install(t, d, node26, sdktest.Archive(t, node26))
	if err != nil || !in.CheckedAt.IsZero() {
		t.Fatalf("installed: %+v, %v", in, err)
	}
	asked := at.Add(31 * 24 * time.Hour)
	if err := d.Checked(node26, asked); err != nil {
		t.Fatal(err)
	}
	if err := d.Checked(node26, asked.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if in, err := d.Lookup(node26); err != nil || !in.CheckedAt.Equal(asked.Add(time.Hour)) || !in.UsedAt.Equal(at) || !in.InstalledAt.Equal(at) {
		t.Fatalf("after the check: %+v, %v", in, err)
	}
}

// An install that begins while a release is being removed clears the trash directory the removal just made. Remove
// says the release is gone only when it is.
func TestRemoveWhileAnInstallClearsTheTrash(t *testing.T) {
	t.Parallel()
	d := newDir(t)
	if _, err := install(t, d, node26, sdktest.Archive(t, node26)); err != nil {
		t.Fatal(err)
	}
	cleared := 0
	d.onTrash = func(trash string) {
		if cleared++; cleared == 1 {
			if err := os.Remove(trash); err != nil {
				t.Error(err)
			}
		}
	}
	purge, err := d.Remove(node26)
	if err != nil || purge == nil {
		t.Fatalf("remove: purge %v, %v", purge != nil, err)
	}
	purge()
	if _, err := os.Lstat(d.path(node26)); err == nil || cleared != 2 {
		t.Fatalf("the release is still there after Remove said it is gone (%d trash directories)", cleared)
	}
	// A trash directory that goes every time: an error, not a release reported as removed.
	if _, err := install(t, d, node26, sdktest.Archive(t, node26)); err != nil {
		t.Fatal(err)
	}
	d.onTrash = func(trash string) { _ = os.Remove(trash) }
	if purge, err := d.Remove(node26); err == nil || purge != nil {
		t.Fatal("Remove reported a release it could not move as removed")
	}
	if got := names(t, d.Root); len(got) != 1 || got[0] != "node" {
		t.Fatalf("in the directory: %v", got)
	}
	if _, err := d.Lookup(node26); err != nil {
		t.Fatalf("the release: %v", err)
	}
}
