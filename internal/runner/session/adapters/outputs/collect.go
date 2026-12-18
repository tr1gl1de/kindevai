//go:build unix

// Package outputs collects and returns an attempt's agent artifacts (KIN-132, KB KIN-A-29). The outbox is
// untrusted: every entry is reached from its parent directory's descriptor by a single name with O_NOFOLLOW (the
// per-component equivalent of openat2's RESOLVE_BENEATH|RESOLVE_NO_SYMLINKS, on Linux and macOS alike) and checked
// with fstat after it was opened (same inode as seen before, still a regular file with one link or a directory), so
// no symlink, hardlink, device, FIFO or socket is ever followed or read, and nothing outside the outbox is reached.
package outputs

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// zipTime is every zip entry's modification time: the archive depends on the tree's names and bytes only.
var zipTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// errChanged: an entry was replaced or grew between its check and its read.
var errChanged = errors.New(domain.SkipChanged)

// errTooLarge: a file or archive went over its limit while it was written.
var errTooLarge = errors.New(domain.SkipTooLarge)

// Collect takes what the outbox src holds into dst (made anew; a planted dst is removed, never followed): each
// top-level regular file as it is, each top-level directory packed into <name>.zip, within lim; everything else is
// skipped with its reason. The manifest (domain.CollectedManifest) is written last, so its presence means the
// collection finished. A missing outbox collects nothing.
func Collect(ctx context.Context, src, dst string, lim domain.OutputLimits) (domain.Collected, error) {
	c := domain.Collected{Files: []domain.OutputFile{}}
	if err := os.RemoveAll(dst); err != nil { // a symlink is removed itself, never its target
		return c, fmt.Errorf("clearing the collected outputs: %w", err)
	}
	if err := os.Mkdir(dst, 0o700); err != nil {
		return c, fmt.Errorf("creating the collected outputs: %w", err)
	}
	out, err := openDir(dst)
	if err != nil {
		return c, fmt.Errorf("opening the collected outputs: %w", err)
	}
	defer func() { _ = out.Close() }()
	root, err := openDir(src)
	switch {
	case errors.Is(err, unix.ENOENT):
		return c, writeManifest(out, c)
	case errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR):
		c.Skip(".", domain.SkipSymlink) // the outbox itself was replaced
		return c, writeManifest(out, c)
	case err != nil:
		return c, fmt.Errorf("opening the outbox: %w", err)
	}
	defer func() { _ = root.Close() }()
	// KIN-478, KIN-480: not artifacts, read by the runner; looked up by name, so a crowded outbox cannot hide them.
	for _, f := range agentFiles {
		switch why := collectAgentFile(root, out, f); why {
		case "", trackerAbsent:
		default:
			c.Skip(f.name, why)
		}
	}
	names, over, err := readNames(root, lim.Entries)
	if err != nil {
		return c, fmt.Errorf("reading the outbox: %w", err)
	}
	if over {
		c.Skip("…", domain.SkipEntries)
	}
	var total int64
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		if isAgentFile(name) { // collected above
			continue
		}
		if !domain.ValidOutputName(name) {
			c.Skip(name, domain.SkipName)
			continue
		}
		st, err := lstatAt(root, name)
		if err != nil {
			c.Skip(name, domain.SkipUnreadable)
			continue
		}
		file := domain.CollectedFileName(len(c.Files) + 1)
		var f domain.OutputFile
		var why string
		switch mode(st) {
		case unix.S_IFLNK:
			why = domain.SkipSymlink
		case unix.S_IFREG:
			switch {
			case st.Nlink != 1:
				why = domain.SkipHardlink
			case len(c.Files) >= lim.Files:
				why = domain.SkipTooMany
			case st.Size > lim.FileBytes:
				why = domain.SkipTooLarge
			case total+st.Size > lim.Bytes:
				why = domain.SkipAttempt
			default:
				f, why = copyFile(root, name, st, out, file, lim.FileBytes)
				f.Name = name
			}
		case unix.S_IFDIR:
			if len(c.Files) >= lim.Files {
				why = domain.SkipTooMany
				break
			}
			f, why = zipDir(ctx, root, name, st, out, file, lim, &c)
			f.Name = name + ".zip"
			if why == "" && total+f.Size > lim.Bytes {
				_ = unix.Unlinkat(int(out.Fd()), file, 0)
				why = domain.SkipAttempt
			}
		default:
			why = domain.SkipSpecial
		}
		if why != "" {
			c.Skip(name, why)
			continue
		}
		if !domain.ValidOutputName(f.Name) { // the ".zip" suffix made it too long
			_ = unix.Unlinkat(int(out.Fd()), file, 0)
			c.Skip(name, domain.SkipName)
			continue
		}
		total += f.Size
		c.Files = append(c.Files, f)
	}
	return c, writeManifest(out, c)
}

func mode(st unix.Stat_t) uint32 { return uint32(st.Mode) & unix.S_IFMT } //nolint:unconvert // uint16 on darwin

func lstatAt(dir *os.File, name string) (unix.Stat_t, error) {
	var st unix.Stat_t
	err := unix.Fstatat(int(dir.Fd()), name, &st, unix.AT_SYMLINK_NOFOLLOW)
	return st, err
}

// openDir opens the directory at path without following a final symlink.
func openDir(name string) (*os.File, error) {
	fd, err := unix.Openat(unix.AT_FDCWD, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// openAt opens the entry name of dir that lstat found as want, and checks it is still that entry: the same inode,
// a regular file with a single link or a directory.
func openAt(dir *os.File, name string, want unix.Stat_t) (*os.File, error) {
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	if mode(want) == unix.S_IFDIR {
		flags |= unix.O_DIRECTORY
	}
	fd, err := unix.Openat(int(dir.Fd()), name, flags, 0)
	if err != nil {
		return nil, errChanged
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Dev != want.Dev || st.Ino != want.Ino || mode(st) != mode(want) ||
		mode(st) == unix.S_IFREG && st.Nlink != 1 {
		_ = unix.Close(fd)
		return nil, errChanged
	}
	return os.NewFile(uintptr(fd), name), nil
}

// readNames lists dir's entries, sorted; over reports more than max (the rest is not read).
func readNames(dir *os.File, limit int) (names []string, over bool, err error) {
	for {
		batch, err := dir.Readdirnames(256)
		names = append(names, batch...)
		if len(names) > limit {
			return names[:limit], true, nil
		}
		if errors.Is(err, io.EOF) || err == nil && len(batch) == 0 {
			break
		}
		if err != nil {
			return nil, false, err
		}
	}
	slices.Sort(names)
	return names, false, nil
}

// create makes a new file in the collected directory (never through a link).
func create(out *os.File, name string) (*os.File, error) {
	fd, err := unix.Openat(int(out.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), name), nil
}

// bounded counts and hashes what is written and fails beyond max bytes.
type bounded struct {
	w   io.Writer
	h   hash.Hash
	n   int64
	max int64
}

func (b *bounded) Write(p []byte) (int, error) {
	if b.n+int64(len(p)) > b.max {
		return 0, errTooLarge
	}
	n, err := b.w.Write(p)
	b.h.Write(p[:n])
	b.n += int64(n)
	return n, err
}

// copyFile copies the regular file name (seen as st) into out/file, reading at most its size plus one byte: a file
// that grew or changed meanwhile is skipped, never truncated.
func copyFile(dir *os.File, name string, st unix.Stat_t, out *os.File, file string, limit int64) (domain.OutputFile, string) {
	in, err := openAt(dir, name, st)
	if err != nil {
		return domain.OutputFile{}, domain.SkipChanged
	}
	defer func() { _ = in.Close() }()
	w, err := create(out, file)
	if err != nil {
		return domain.OutputFile{}, domain.SkipUnreadable
	}
	b := &bounded{w: w, h: sha256.New(), max: min(limit, st.Size)}
	_, err = io.Copy(b, io.LimitReader(in, st.Size+1))
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil || b.n != st.Size || st.Size == 0 {
		_ = unix.Unlinkat(int(out.Fd()), file, 0)
		switch {
		case st.Size == 0:
			return domain.OutputFile{}, domain.SkipEmpty
		case errors.Is(err, errTooLarge) || b.n != st.Size:
			return domain.OutputFile{}, domain.SkipChanged
		}
		return domain.OutputFile{}, domain.SkipUnreadable
	}
	return domain.OutputFile{File: file, Size: b.n, SHA256: hex.EncodeToString(b.h.Sum(nil))}, ""
}

// zipper packs one top-level directory.
type zipper struct {
	ctx     context.Context
	zw      *zip.Writer
	lim     domain.OutputLimits
	entries int
	read    int64
	c       *domain.Collected
}

// zipDir packs the directory name (seen as st) into out/file; the whole directory is skipped (with its reason)
// when it goes over a limit, while the links and special files inside are skipped one by one.
func zipDir(ctx context.Context, dir *os.File, name string, st unix.Stat_t, out *os.File, file string,
	lim domain.OutputLimits, c *domain.Collected) (domain.OutputFile, string) {
	sub, err := openAt(dir, name, st)
	if err != nil {
		return domain.OutputFile{}, domain.SkipChanged
	}
	defer func() { _ = sub.Close() }()
	w, err := create(out, file)
	if err != nil {
		return domain.OutputFile{}, domain.SkipUnreadable
	}
	b := &bounded{w: w, h: sha256.New(), max: lim.FileBytes}
	skips, more := len(c.Skipped), c.MoreSkipped
	z := &zipper{ctx: ctx, zw: zip.NewWriter(b), lim: lim, c: c}
	why := z.dir(sub, name+"/", "", 1)
	if err := z.zw.Close(); why == "" && err != nil {
		why = domain.SkipTooLarge
		if !errors.Is(err, errTooLarge) {
			why = domain.SkipUnreadable
		}
	}
	if err := w.Close(); why == "" && err != nil {
		why = domain.SkipUnreadable
	}
	if why != "" {
		_ = unix.Unlinkat(int(out.Fd()), file, 0)
		c.Skipped, c.MoreSkipped = c.Skipped[:skips], more // the directory's own reason replaces its entries'
		return domain.OutputFile{}, why
	}
	return domain.OutputFile{File: file, Size: b.n, SHA256: hex.EncodeToString(b.h.Sum(nil))}, ""
}

// dir adds the entries of d (shown as shown, stored under prefix) at depth; a reason fails the whole archive.
func (z *zipper) dir(d *os.File, shown, prefix string, depth int) string {
	if depth > z.lim.Depth {
		return domain.SkipDepth
	}
	names, over, err := readNames(d, z.lim.Entries-z.entries)
	switch {
	case err != nil:
		return domain.SkipUnreadable
	case over:
		return domain.SkipEntries
	}
	for _, name := range names {
		if z.ctx.Err() != nil {
			return domain.SkipUnreadable
		}
		if !domain.ValidOutputName(name) {
			z.c.Skip(shown+name, domain.SkipName)
			continue
		}
		st, err := lstatAt(d, name)
		if err != nil {
			z.c.Skip(shown+name, domain.SkipUnreadable)
			continue
		}
		switch mode(st) {
		case unix.S_IFLNK:
			z.c.Skip(shown+name, domain.SkipSymlink)
		case unix.S_IFREG:
			if st.Nlink != 1 {
				z.c.Skip(shown+name, domain.SkipHardlink)
				continue
			}
			if why := z.file(d, name, prefix+name, st); why != "" {
				return why
			}
		case unix.S_IFDIR:
			if z.entries++; z.entries > z.lim.Entries {
				return domain.SkipEntries
			}
			h := &zip.FileHeader{Name: prefix + name + "/", Modified: zipTime}
			h.SetMode(os.ModeDir | 0o755)
			if _, err := z.zw.CreateHeader(h); err != nil {
				return reasonOf(err)
			}
			sub, err := openAt(d, name, st)
			if err != nil {
				return domain.SkipChanged
			}
			why := z.dir(sub, shown+name+"/", prefix+name+"/", depth+1)
			_ = sub.Close()
			if why != "" {
				return why
			}
		default:
			z.c.Skip(shown+name, domain.SkipSpecial)
		}
	}
	return ""
}

func (z *zipper) file(d *os.File, name, stored string, st unix.Stat_t) string {
	if z.entries++; z.entries > z.lim.Entries {
		return domain.SkipEntries
	}
	if z.read += st.Size; z.read > z.lim.Disk || st.Size > z.lim.Disk {
		return domain.SkipTooLarge
	}
	in, err := openAt(d, name, st)
	if err != nil {
		return domain.SkipChanged
	}
	defer func() { _ = in.Close() }()
	h := &zip.FileHeader{Name: stored, Method: zip.Deflate, Modified: zipTime}
	h.SetMode(0o644)
	w, err := z.zw.CreateHeader(h)
	if err != nil {
		return reasonOf(err)
	}
	n, err := io.Copy(w, io.LimitReader(in, st.Size+1))
	switch {
	case err != nil:
		return reasonOf(err)
	case n != st.Size:
		return domain.SkipChanged
	}
	return ""
}

func reasonOf(err error) string {
	if errors.Is(err, errTooLarge) {
		return domain.SkipTooLarge
	}
	return domain.SkipUnreadable
}

// writeManifest writes the manifest last, atomically, in the collected directory.
func writeManifest(out *os.File, c domain.Collected) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	const tmp = domain.CollectedManifest + ".tmp"
	f, err := create(out, tmp)
	if err != nil {
		return fmt.Errorf("writing the outputs manifest: %w", err)
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = unix.Renameat(int(out.Fd()), tmp, int(out.Fd()), domain.CollectedManifest)
	}
	if err != nil {
		return fmt.Errorf("writing the outputs manifest: %w", err)
	}
	return nil
}

// Over reports why the outbox dir is over its on-disk cap lim.Disk ("" when it is not, or does not exist): the
// sizes of its regular files, counted without following a link, or too many entries to count. The runner's
// watchdog stops the attempt then (fail-closed).
func Over(dir string, lim domain.OutputLimits) string {
	d, err := openDir(dir)
	if err != nil {
		return ""
	}
	defer func() { _ = d.Close() }()
	u := usage{maxEntries: 10 * lim.Entries, maxBytes: lim.Disk}
	return u.walk(d, 0)
}

type usage struct {
	maxEntries, entries int
	maxBytes, bytes     int64
}

const maxUsageDepth = 64

func (u *usage) walk(d *os.File, depth int) string {
	if depth > maxUsageDepth {
		return "the outbox is nested too deep"
	}
	names, over, err := readNames(d, u.maxEntries-u.entries)
	if over {
		return fmt.Sprintf("the outbox holds more than %d entries", u.maxEntries)
	}
	if err != nil {
		return ""
	}
	for _, name := range names {
		u.entries++
		st, err := lstatAt(d, name)
		if err != nil {
			continue
		}
		switch mode(st) {
		case unix.S_IFREG:
			if u.bytes += st.Size; u.bytes > u.maxBytes {
				return fmt.Sprintf("the outbox holds more than %d MiB", u.maxBytes>>20)
			}
		case unix.S_IFDIR:
			sub, err := openAt(d, name, st)
			if err != nil {
				continue
			}
			why := u.walk(sub, depth+1)
			_ = sub.Close()
			if why != "" {
				return why
			}
		}
	}
	return ""
}
