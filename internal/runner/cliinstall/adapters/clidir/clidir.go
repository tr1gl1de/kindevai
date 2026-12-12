//go:build unix

// Package clidir is the runner's own directory of AI CLIs (KIN-290):
//
//	<root>/bin/claude → ../claude/2.1.332/node_modules/@anthropic-ai/…/claude
//
// Everything in it belongs to the runner's user and no one else can write there; a CLI in it is used only while that
// holds. Nothing outside the root is ever written. A release is unpacked and tried next to the others and becomes
// current by one rename; the previous one stays for the tasks that still run it.
package clidir

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
)

const (
	stagingPrefix = ".staging-"
	lockName      = ".lock"
	checkTimeout  = time.Minute
)

// Dir is the install directory at Root (domain.Dir of the CLIs' HOME).
type Dir struct {
	Root string
	Free func(dir string) (uint64, error) // free space; nil: statfs
}

// ErrNotFound: the directory has no such CLI the runner may use.
var ErrNotFound = errors.New("not installed by the runner")

// Lookup is the CLI called name installed here.
func (d Dir) Lookup(name string) (string, error) {
	if _, ok := domain.SpecOf(name); !ok {
		return "", ErrNotFound
	}
	link := filepath.Join(d.Root, "bin", name)
	target, err := os.Readlink(link)
	if err != nil {
		return "", ErrNotFound
	}
	rel, err := filepath.Rel(d.Root, filepath.Join(d.Root, "bin", target))
	if err != nil || filepath.IsAbs(target) || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s leads out of the directory", link)
	}
	if err := private(filepath.Join(d.Root, "bin"), fs.ModeDir); err != nil {
		return "", err
	}
	p := d.Root
	if err := private(p, fs.ModeDir); err != nil {
		return "", err
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts { // no link on the way, nothing others can change
		p = filepath.Join(p, part)
		typ := fs.ModeDir
		if i == len(parts)-1 {
			typ = 0
		}
		if err := private(p, typ); err != nil {
			return "", err
		}
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm()&0o100 == 0 {
		return "", ErrNotFound
	}
	return link, nil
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

// LookPath looks a CLI up with next (the service's PATH) and, when it is not there, in this directory: an
// installation made by the machine's owner always comes first.
func (d Dir) LookPath(next func(string) (string, error)) func(string) (string, error) {
	return func(name string) (string, error) {
		p, err := next(name)
		if err == nil {
			return p, nil
		}
		if own, oerr := d.Lookup(name); oerr == nil {
			return own, nil
		}
		return p, err
	}
}

// Owns reports that the binary at p was installed here.
func (d Dir) Owns(p string) bool {
	root, err := filepath.EvalSymlinks(d.Root)
	if err != nil {
		return false
	}
	r, err := filepath.EvalSymlinks(p)
	return err == nil && strings.HasPrefix(r, root+string(filepath.Separator))
}

// Release is the current release of cli installed here.
func (d Dir) Release(cli string) (protocol.Version, bool) {
	link, err := d.Lookup(cli)
	if err != nil {
		return protocol.Version{}, false
	}
	target, err := os.Readlink(link) // ../<cli>/<release>/…
	parts := strings.Split(target, string(filepath.Separator))
	if err != nil || len(parts) < 3 {
		return protocol.Version{}, false
	}
	return protocol.ParseVersion(parts[2])
}

// Staging is one install in progress; Close removes what is left of it.
type Staging struct {
	d       Dir
	lock    *os.File
	dir     string
	archive *os.File
}

// Begin prepares the directory (only one install at a time, also across processes), clears what a killed install
// left and checks the free space.
func (d Dir) Begin() (*Staging, error) {
	if err := secfile.EnsureDir(d.Root); err != nil {
		return nil, fsErr(err)
	}
	lock, err := os.OpenFile(filepath.Join(d.Root, lockName), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fsErr(err)
	}
	s := &Staging{d: d, lock: lock}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil { //nolint:gosec // G115: a file descriptor fits int
		_ = lock.Close()
		return nil, domain.Fail(protocol.InstallErrInternal, "another install is running in %s", d.Root)
	}
	if err := s.prepare(); err != nil {
		s.Close()
		return nil, fsErr(err)
	}
	return s, nil
}

func (s *Staging) prepare() error {
	old, _ := filepath.Glob(filepath.Join(s.d.Root, stagingPrefix+"*"))
	for _, p := range old {
		_ = os.RemoveAll(p)
	}
	free := s.d.Free
	if free == nil {
		free = statfs
	}
	if n, err := free(s.d.Root); err != nil {
		return err
	} else if n < domain.MinFree {
		return domain.Fail(protocol.InstallErrNoSpace, "%d MiB free in %s, %d needed", n>>20, s.d.Root, domain.MinFree>>20)
	}
	var err error
	if s.dir, err = os.MkdirTemp(s.d.Root, stagingPrefix); err != nil {
		return err
	}
	s.archive, err = os.OpenFile(filepath.Join(s.dir, "package.tgz"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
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

// Write appends to the package's tarball.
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
		_ = os.RemoveAll(s.dir)
	}
	// Unlocked explicitly: a process started right now may still hold a copy of the descriptor.
	_ = unix.Flock(int(s.lock.Fd()), unix.LOCK_UN) //nolint:gosec // G115: a file descriptor fits int
	_ = s.lock.Close()
}

// tree is the directory the package is unpacked to: the release's, until it is activated.
func (s *Staging) tree() string { return filepath.Join(s.dir, "release") }

// pkgRel is the package below its release directory.
func pkgRel(p domain.Package) string {
	rel, _ := filepath.Rel(filepath.Join(p.CLI, p.Release.String()), p.Rel())
	return rel
}

// Unpack extracts the (verified) tarball: regular files only, all of them below package/.
func (s *Staging) Unpack(ctx context.Context, p domain.Package) error {
	bad := func(format string, args ...any) error {
		return domain.Fail(protocol.InstallErrPackage, format, args...)
	}
	if _, err := s.archive.Seek(0, io.SeekStart); err != nil {
		return fsErr(err)
	}
	dst := filepath.Join(s.tree(), pkgRel(p))
	if err := os.MkdirAll(dst, 0o700); err != nil {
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
	var files int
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
		if h.Typeflag == tar.TypeDir || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, ok := strings.CutPrefix(h.Name, "package/")
		if h.Typeflag != tar.TypeReg || !ok || !filepath.IsLocal(name) {
			return bad("unexpected entry %q", h.Name)
		}
		files++
		if total += h.Size; files > domain.MaxFiles || h.Size < 0 || total > domain.MaxUnpacked {
			return bad("the package is larger than expected")
		}
		if err := writeFile(root, name, h.FileInfo().Mode(), tr); err != nil {
			return err
		}
	}
	if fi, err := root.Lstat(p.Entry); err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o100 == 0 {
		return bad("no executable %s in the package", p.Entry)
	}
	return nil
}

func writeFile(root *os.Root, name string, mode fs.FileMode, r io.Reader) error {
	perm := fs.FileMode(0o600)
	if mode.Perm()&0o111 != 0 {
		perm = 0o700
	}
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return fsErr(err)
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return fsErr(err)
	}
	src := &source{r: r}
	_, err = io.Copy(f, src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if src.err != nil {
		return domain.Fail(protocol.InstallErrPackage, "%w", src.err)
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

// Check runs the unpacked CLI's --version with an empty HOME and none of the runner's environment: it must start on
// this machine and be the release asked for.
func (s *Staging) Check(ctx context.Context, p domain.Package) error {
	home, err := os.MkdirTemp(s.dir, "home-")
	if err != nil {
		return fsErr(err)
	}
	out, err := runVersion(ctx, filepath.Join(s.tree(), pkgRel(p), filepath.FromSlash(p.Entry)), home)
	// Another process this one starts right now may still hold the new file open for writing for a moment.
	for i := 0; i < 20 && errors.Is(err, syscall.ETXTBSY) && ctx.Err() == nil; i++ {
		time.Sleep(50 * time.Millisecond)
		out, err = runVersion(ctx, filepath.Join(s.tree(), pkgRel(p), filepath.FromSlash(p.Entry)), home)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return domain.Fail(protocol.InstallErrDoesNotRun, "%s --version: %w: %q", p.CLI, err, out.String())
	}
	if !slices.Contains(strings.Fields(out.String()), p.Release.String()) {
		return domain.Fail(protocol.InstallErrPackage, "%s --version says %q, expected %s", p.CLI, out.String(), p.Release)
	}
	return nil
}

func runVersion(ctx context.Context, bin, home string) (*head, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version") //nolint:gosec // G204: the verified package's binary
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1", "DISABLE_AUTOUPDATER=1"}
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

// Activate makes the unpacked release the current one and drops releases older than the one it replaces.
func (s *Staging) Activate(p domain.Package) error {
	prev, hadPrev := s.d.Release(p.CLI)
	dst := filepath.Join(s.d.Root, p.CLI, p.Release.String())
	bin := filepath.Join(s.d.Root, "bin")
	for _, dir := range []string{filepath.Dir(dst), bin} {
		if err := secfile.EnsureDir(dir); err != nil {
			return fsErr(err)
		}
	}
	if err := os.RemoveAll(dst); err != nil { // a leftover: the current release is never installed again
		return fsErr(err)
	}
	if err := os.Rename(s.tree(), dst); err != nil {
		return fsErr(err)
	}
	tmp := filepath.Join(s.dir, "link")
	if err := os.Symlink(filepath.Join("..", p.Rel(), filepath.FromSlash(p.Entry)), tmp); err != nil {
		return fsErr(err)
	}
	if err := os.Rename(tmp, filepath.Join(bin, p.CLI)); err != nil {
		return fsErr(err)
	}
	if _, err := s.d.Lookup(p.CLI); err != nil {
		return domain.Fail(protocol.InstallErrDirectory, "%w", err)
	}
	ents, _ := os.ReadDir(filepath.Dir(dst))
	for _, e := range ents {
		if v, ok := protocol.ParseVersion(e.Name()); ok && v != p.Release && (!hadPrev || v != prev) {
			_ = os.RemoveAll(filepath.Join(filepath.Dir(dst), e.Name()))
		}
	}
	return nil
}

// fsErr gives an error of the file system its code.
func fsErr(err error) error {
	if _, ok := errors.AsType[*domain.Error](err); ok || err == nil {
		return err
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return domain.Fail(protocol.InstallErrNoSpace, "%w", err)
	}
	return domain.Fail(protocol.InstallErrDirectory, "%w", err)
}
