//go:build unix

// Package sdkdir is the runner's own directory of SDKs, below its data directory:
//
//	<root>/go/1.27.5/bin/go
//	<root>/node/26.15.1/bin/node
//
// The root belongs to the runner's user and nobody else can enter it; nothing outside it is ever written and root
// is not needed. A release is unpacked and tried in a staging directory next to the others and appears under its
// version by one rename, so a version that is there is complete. Several versions of an SDK live side by side: an
// attempt gets the bin directory of the one its checkout asks for.
//
// The files of a release are read-only, directories included (as Go's module cache): a task that runs
// `npm install -g` gets an error instead of changing the Node every other project uses. Remove and Destroy know
// how to delete such a tree; a plain os.RemoveAll (a test's t.TempDir cleanup) does not.
package sdkdir

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/platform/execbusy"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

const (
	stagingPrefix = ".staging-"
	trashPrefix   = ".trash-"
	lockPrefix    = ".lock-"
	metaName      = ".kindevai-sdk.json"
	checkedName   = ".kindevai-sdk-checked"
	checkTimeout  = time.Minute
	lockPoll      = 100 * time.Millisecond
)

// Dir is the SDK directory at Root (domain.Dir of the runner's data directory).
type Dir struct {
	Root string
	Free func(dir string) (uint64, error) // free space; nil: statfs

	onTrash func(trash string) // tests: Remove made its trash directory
}

// ErrNotFound: the directory has no such release the runner may use.
var ErrNotFound = errors.New("not installed by the runner")

// meta is what is kept about a release, inside it. Its modification time is the release's last use; that of the
// (empty) file checkedName next to it is the last time the index was asked for a newer version.
type meta struct {
	SDK         string    `json:"sdk"`
	Version     string    `json:"version"`
	File        string    `json:"file"`
	SHA256      string    `json:"sha256"`
	Stable      bool      `json:"stable,omitempty"`
	InstalledAt time.Time `json:"installedAt"`
}

func (d Dir) path(rel domain.Release) string { return filepath.Join(d.Root, rel.Rel()) }

// BinDir is the directory of the release's commands, for a session's PATH.
func (d Dir) BinDir(rel domain.Release) string { return filepath.Join(d.Root, rel.BinRel()) }

// Lookup is the release installed here: complete, the runner's own, and not writable by anyone else.
func (d Dir) Lookup(rel domain.Release) (domain.Installed, error) {
	if _, ok := domain.SpecOf(rel.SDK); !ok {
		return domain.Installed{}, ErrNotFound
	}
	dir := d.path(rel)
	if _, err := os.Lstat(dir); err != nil {
		return domain.Installed{}, ErrNotFound
	}
	for _, p := range []string{d.Root, filepath.Dir(dir), dir, filepath.Join(dir, "bin")} { // no link on the way
		if err := private(p, fs.ModeDir); err != nil {
			return domain.Installed{}, err
		}
	}
	entry := filepath.Join(dir, filepath.FromSlash(rel.Entry()))
	if err := private(entry, 0); err != nil {
		return domain.Installed{}, err
	}
	if fi, err := os.Lstat(entry); err != nil || fi.Mode().Perm()&0o100 == 0 {
		return domain.Installed{}, ErrNotFound
	}
	metaPath := filepath.Join(dir, metaName)
	if err := private(metaPath, 0); err != nil {
		return domain.Installed{}, err
	}
	fi, err := os.Lstat(metaPath)
	if err != nil {
		return domain.Installed{}, ErrNotFound
	}
	b, err := os.ReadFile(metaPath)
	var m meta
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &m) != nil || m.SDK != rel.SDK || m.Version != rel.Version.String() || len(m.SHA256) != 64 {
		return domain.Installed{}, fmt.Errorf("%s does not describe %s %s", metaPath, rel.SDK, rel.Version)
	}
	in := domain.Installed{Release: rel, SHA256: m.SHA256, Stable: m.Stable, InstalledAt: m.InstalledAt, UsedAt: fi.ModTime()}
	if checked := filepath.Join(dir, checkedName); private(checked, 0) == nil {
		if fi, err := os.Lstat(checked); err == nil {
			in.CheckedAt = fi.ModTime()
		}
	}
	return in, nil
}

// private checks that p itself has the type typ, belongs to this user and cannot be written by others.
func private(p string, typ fs.FileMode) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if fi.Mode().Type() != typ || fi.Mode().Perm()&0o022 != 0 || !ok || int64(st.Uid) != int64(os.Geteuid()) {
		return fmt.Errorf("%s is not private to the runner's user", p)
	}
	return nil
}

// Installed lists the usable releases of sdk for the platform pf, newest version first.
func (d Dir) Installed(sdk string, pf domain.Platform) []domain.Installed {
	ents, _ := os.ReadDir(filepath.Join(d.Root, sdk))
	var out []domain.Installed
	for _, e := range ents {
		v, ok := protocol.ParseVersion(e.Name())
		if !ok {
			continue
		}
		if in, err := d.Lookup(domain.Release{SDK: sdk, Version: v, Platform: pf}); err == nil {
			out = append(out, in)
		}
	}
	slices.SortFunc(out, func(a, b domain.Installed) int { return b.Release.Version.Compare(a.Release.Version) })
	return out
}

// Touch records that the release is used at t.
func (d Dir) Touch(rel domain.Release, t time.Time) error {
	if _, err := d.Lookup(rel); err != nil {
		return err
	}
	return os.Chtimes(filepath.Join(d.path(rel), metaName), t, t)
}

// Checked records that the index was asked at t for a newer version than the release.
func (d Dir) Checked(rel domain.Release, t time.Time) error {
	if _, err := d.Lookup(rel); err != nil {
		return err
	}
	p := filepath.Join(d.path(rel), checkedName)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chtimes(p, t, t)
}

// Remove takes the release away by one rename: with a nil error it is not there any more. Its files are still on
// the disk then, moved aside; purge (nil when there are none) deletes them, which takes seconds for an SDK. A purge
// that never runs loses nothing but time: the next install clears what is left.
func (d Dir) Remove(rel domain.Release) (purge func(), err error) {
	if _, ok := domain.SpecOf(rel.SDK); !ok {
		return nil, ErrNotFound
	}
	src := d.path(rel)
	for range 3 {
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		trash, err := os.MkdirTemp(d.Root, trashPrefix)
		if err != nil {
			return nil, err
		}
		if d.onTrash != nil {
			d.onTrash(trash)
		}
		if err = os.Rename(src, filepath.Join(trash, "release")); err == nil {
			return func() { _ = removeTree(trash) }, nil
		}
		_ = os.Remove(trash) // empty
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		// Either the release went meanwhile, or an install that began just now cleared the new trash directory and
		// the release is still there: look again.
	}
	return nil, fmt.Errorf("%s %s could not be moved away", rel.SDK, rel.Version)
}

// Destroy deletes the whole directory (a test's cleanup).
func (d Dir) Destroy() error { return removeTree(d.Root) }

// removeTree is os.RemoveAll for a tree with read-only directories. Nothing outside root is touched: links are
// removed, never followed.
func removeTree(root string) error {
	_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		if err == nil && e.IsDir() {
			_ = os.Chmod(p, 0o700) //nolint:gosec // G302: a directory needs the x bit to be emptied
		}
		return nil
	})
	return os.RemoveAll(root)
}

// Staging is one install in progress; Close removes what is left of it.
type Staging struct {
	d       Dir
	lock    *os.File
	dir     string
	archive *os.File
}

// Begin prepares the directory for an install of rel, clears what a killed install left and checks the free space.
// Only one install of a release runs at a time, also across processes: Begin waits for the other one until ctx
// ends. Installs of other releases (Go next to Node, two versions of one SDK) do not wait for each other.
func (d Dir) Begin(ctx context.Context, rel domain.Release) (*Staging, error) {
	if _, ok := domain.SpecOf(rel.SDK); !ok {
		return nil, ErrNotFound
	}
	if err := secfile.EnsureDir(d.Root); err != nil {
		return nil, fsErr(err)
	}
	key := rel.SDK + "-" + rel.Version.String()
	lock, err := d.lock(ctx, key, true)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fsErr(err)
	}
	s := &Staging{d: d, lock: lock}
	if err := s.prepare(ctx, key); err != nil {
		s.Close()
		return nil, fsErr(err)
	}
	return s, nil
}

var errBusy = errors.New("another install holds the lock")

// lock takes the install lock named key: an exclusive flock of a file that is there only while it is held. wait:
// until ctx ends; otherwise a lock somebody holds is errBusy.
func (d Dir) lock(ctx context.Context, key string, wait bool) (*os.File, error) {
	p := filepath.Join(d.Root, lockPrefix+key)
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
		if err != nil {
			return nil, err
		}
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) //nolint:gosec // G115: a file descriptor fits int
		if err == nil {
			here, herr := os.Lstat(p)
			mine, merr := f.Stat()
			if herr == nil && merr == nil && os.SameFile(here, mine) {
				return f, nil
			}
			_ = f.Close() // its last holder removed the file meanwhile: this is a lock nobody else would see
			continue
		}
		_ = f.Close()
		switch {
		case errors.Is(err, unix.EINTR):
			continue
		case !errors.Is(err, unix.EWOULDBLOCK):
			return nil, err
		case !wait:
			return nil, errBusy
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// unlock gives the lock back and removes its file, in that order for anyone who waits: they open the name anew.
func unlock(f *os.File) {
	_ = os.Remove(f.Name())
	// Unlocked explicitly: a process started right now may still hold a copy of the descriptor.
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN) //nolint:gosec // G115: a file descriptor fits int
	_ = f.Close()
}

// prepare clears what is left of removed releases and of installs that do not run any more: those of this release
// (its lock is held) and those of another one whose lock is free.
func (s *Staging) prepare(ctx context.Context, key string) error {
	ents, _ := os.ReadDir(s.d.Root)
	for _, e := range ents {
		p := filepath.Join(s.d.Root, e.Name())
		if strings.HasPrefix(e.Name(), trashPrefix) {
			_ = removeTree(p)
			continue
		}
		other, ok := strings.CutPrefix(e.Name(), stagingPrefix)
		if !ok {
			continue
		}
		if i := strings.LastIndexByte(other, '-'); i >= 0 { // <sdk>-<version>-<random>
			other = other[:i]
		}
		if other == key {
			_ = removeTree(p)
			continue
		}
		if l, err := s.d.lock(ctx, other, false); err == nil {
			_ = removeTree(p)
			unlock(l)
		}
	}
	free := s.d.Free
	if free == nil {
		free = statfs
	}
	if n, err := free(s.d.Root); err != nil {
		return err
	} else if n < domain.MinFree {
		return domain.Fail(domain.ErrNoSpace, "%d MiB free in %s, %d needed", n>>20, s.d.Root, domain.MinFree>>20)
	}
	var err error
	if s.dir, err = os.MkdirTemp(s.d.Root, stagingPrefix+key+"-"); err != nil {
		return err
	}
	s.archive, err = os.OpenFile(filepath.Join(s.dir, "archive.tgz"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	return err
}

func statfs(dir string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return 0, err
	}
	bs := uint64(max(st.Bsize, 1)) //nolint:gosec // G115: positive
	if st.Bavail > math.MaxUint64/bs {
		return math.MaxUint64, nil
	}
	return st.Bavail * bs, nil
}

// Write appends to the downloaded archive.
func (s *Staging) Write(b []byte) (int, error) {
	n, err := s.archive.Write(b)
	if err != nil {
		err = fsErr(err)
	}
	return n, err
}

// Close ends the install and frees the directory.
func (s *Staging) Close() {
	if s.archive != nil {
		_ = s.archive.Close()
	}
	if s.dir != "" {
		_ = removeTree(s.dir)
	}
	unlock(s.lock)
}

// tree is the directory the archive is unpacked to: the release's, until it is activated.
func (s *Staging) tree() string { return filepath.Join(s.dir, "release") }

// Unpack extracts the (verified) archive: directories and regular files below the release's one top directory, and
// of links only the release's own few with exactly their targets. Any other entry, a name that leaves the
// directory, and more files or bytes than an SDK has make the archive unacceptable; nothing is activated then.
func (s *Staging) Unpack(ctx context.Context, rel domain.Release) error {
	bad := func(format string, args ...any) error { return domain.Fail(domain.ErrPackage, format, args...) }
	if _, err := s.archive.Seek(0, io.SeekStart); err != nil {
		return fsErr(err)
	}
	dst := s.tree()
	if err := os.Mkdir(dst, 0o700); err != nil {
		return fsErr(err)
	}
	root, err := os.OpenRoot(dst) // no name leads out of it
	if err != nil {
		return fsErr(err)
	}
	defer func() { _ = root.Close() }()
	gz, err := gzip.NewReader(s.archive)
	if err != nil {
		return bad("%w", err)
	}
	tr := tar.NewReader(gz)
	links := rel.Links()
	var entries int
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return bad("%w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if entries++; entries > domain.MaxFiles {
			return bad("the archive has more entries than expected")
		}
		clean := path.Clean(h.Name)
		if clean == rel.Top() && h.Typeflag == tar.TypeDir {
			continue
		}
		name, ok := strings.CutPrefix(clean, rel.Top()+"/")
		if !ok || !filepath.IsLocal(name) || strings.ContainsRune(h.Name, 0) {
			return bad("unexpected entry %.100q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o700); err != nil {
				return entryErr(err)
			}
		case tar.TypeReg:
			if total += h.Size; h.Size < 0 || total > domain.MaxUnpacked {
				return bad("the archive unpacks to more than expected")
			}
			if err := writeFile(root, name, h.FileInfo().Mode(), tr); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if target, known := links[name]; !known || h.Linkname != target {
				return bad("unexpected link %.100q", h.Name)
			}
			if dir := path.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o700); err != nil {
					return entryErr(err)
				}
			}
			if err := root.Symlink(h.Linkname, name); err != nil {
				return entryErr(err)
			}
		default: // hard links, devices, pipes
			return bad("unexpected entry %.100q of type %q", h.Name, h.Typeflag)
		}
	}
	if fi, err := root.Lstat(rel.Entry()); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o100 == 0 {
		return bad("no executable %s in the archive", rel.Entry())
	}
	for name, target := range links { // a link the archive brought leads to a file it brought too
		if _, err := root.Lstat(name); err != nil {
			continue
		}
		if fi, err := root.Lstat(path.Join(path.Dir(name), target)); err != nil || !fi.Mode().IsRegular() {
			return bad("the link %s leads nowhere", name)
		}
	}
	return nil
}

func writeFile(root *os.Root, name string, mode fs.FileMode, r io.Reader) error {
	perm := fs.FileMode(0o444)
	if mode.Perm()&0o111 != 0 {
		perm = 0o555
	}
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return entryErr(err)
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return entryErr(err)
	}
	src := &source{r: r}
	_, err = io.Copy(f, src)
	if cerr := f.Chmod(perm); err == nil { // whatever the umask is
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if src.err != nil {
		return domain.Fail(domain.ErrPackage, "%w", src.err)
	}
	if err != nil {
		return fsErr(err)
	}
	return nil
}

// source remembers a broken archive, to tell it from a failure to write.
type source struct {
	r   io.Reader
	err error
}

func (s *source) Read(b []byte) (int, error) {
	n, err := s.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

// Check runs the unpacked SDK's version command with an empty HOME and none of the runner's environment: it must
// start on this machine and be the version asked for.
func (s *Staging) Check(ctx context.Context, rel domain.Release) error {
	home, err := os.MkdirTemp(s.dir, "home-")
	if err != nil {
		return fsErr(err)
	}
	bin := filepath.Join(s.tree(), filepath.FromSlash(rel.Entry()))
	// Another process this one starts right now may still hold the new file open for writing for a moment.
	out, err := execbusy.Retry(ctx, nil, func() (*head, error) { return runVersion(ctx, bin, home, rel.VersionArgs()) })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return domain.Fail(domain.ErrDoesNotRun, "%s %s: %w: %q", rel.SDK, strings.Join(rel.VersionArgs(), " "), err, out.String())
	}
	if !slices.Contains(strings.Fields(out.String()), rel.Tag()) {
		return domain.Fail(domain.ErrPackage, "%s says %q, expected %s", rel.SDK, out.String(), rel.Tag())
	}
	return nil
}

func runVersion(ctx context.Context, bin, home string, args []string) (*head, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // G204: the verified archive's binary with fixed arguments
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", "GOTOOLCHAIN=local", "GOENV=off"}
	cmd.Dir = home
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	out := &head{}
	cmd.Stdout, cmd.Stderr = out, out
	return out, cmd.Run()
}

// head keeps the first bytes written to it.
type head struct{ bytes.Buffer }

func (h *head) Write(b []byte) (int, error) {
	if room := 512 - h.Len(); room > 0 {
		h.Buffer.Write(b[:min(room, len(b))])
	}
	return len(b), nil
}

// Activate makes the unpacked and checked release available under its version by one rename. sha256 is the verified
// checksum of its archive, stable what the index said of the version (domain.Installed.Stable), at the time of the
// install.
func (s *Staging) Activate(rel domain.Release, sha256 string, stable bool, at time.Time) (domain.Installed, error) {
	b, err := json.Marshal(meta{SDK: rel.SDK, Version: rel.Version.String(), File: rel.File(), SHA256: sha256, Stable: stable, InstalledAt: at.UTC()})
	if err != nil {
		return domain.Installed{}, err
	}
	tree := s.tree()
	if err := os.WriteFile(filepath.Join(tree, metaName), b, 0o600); err != nil {
		return domain.Installed{}, fsErr(err)
	}
	if err := os.Chtimes(filepath.Join(tree, metaName), at, at); err != nil {
		return domain.Installed{}, fsErr(err)
	}
	if err := seal(tree); err != nil {
		return domain.Installed{}, fsErr(err)
	}
	dst := s.d.path(rel)
	if err := secfile.EnsureDir(filepath.Dir(dst)); err != nil {
		return domain.Installed{}, fsErr(err)
	}
	if _, err := os.Lstat(dst); err == nil { // a leftover that Lookup refused: a usable release is never installed again
		purge, err := s.d.Remove(rel)
		if err != nil {
			return domain.Installed{}, fsErr(err)
		}
		if purge != nil {
			defer purge()
		}
	}
	if err := os.Rename(tree, dst); err != nil {
		return domain.Installed{}, fsErr(err)
	}
	in, err := s.d.Lookup(rel)
	if err != nil {
		return domain.Installed{}, domain.Fail(domain.ErrDirectory, "%w", err)
	}
	return in, nil
}

// seal makes every directory below tree read-only. The tree's own directory stays writable for its owner: a
// directory can only be renamed and removed by someone who may write to it.
func seal(tree string) error {
	return filepath.WalkDir(tree, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && p != tree {
			return os.Chmod(p, 0o555) //nolint:gosec // G302: directories need the x bit; nobody can write
		}
		return nil
	})
}

// entryErr is the error of creating an archive's entry: a name that is there already, that goes through a file or a
// link, or that leaves the directory is the archive's fault.
func entryErr(err error) error {
	if errors.Is(err, fs.ErrExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EISDIR) ||
		strings.Contains(err.Error(), "path escapes") {
		return domain.Fail(domain.ErrPackage, "an entry of the archive cannot be placed: %w", err)
	}
	return fsErr(err)
}

// fsErr gives an error of the file system its code.
func fsErr(err error) error {
	if _, ok := errors.AsType[*domain.Error](err); ok || err == nil {
		return err
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return domain.Fail(domain.ErrNoSpace, "%w", err)
	}
	return domain.Fail(domain.ErrDirectory, "%w", err)
}
