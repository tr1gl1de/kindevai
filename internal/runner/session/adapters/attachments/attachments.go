//go:build unix

// Package attachments delivers a chat turn's attachments to the attempt (KIN-124, KB KIN-A-15). The runner daemon
// only downloads (Deliver): each file into <state dir>/attachments/NN-<name>, outside the worktree, its size and
// SHA-256 verified. Archives (zip, tar, tar.gz) are unpacked by UnpackAll, which runs only inside the attempt's
// sandbox: a pure-Go extractor that creates only regular files (0600) and directories (0700), no links or devices, no
// absolute or escaping paths, with bounded entries, depth, uncompressed size and compression ratio.
package attachments

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Limits bound unpacking.
type Limits struct {
	MaxEntries int   // entries of one archive
	MaxBytes   int64 // uncompressed bytes of one archive
	MaxTotal   int64 // uncompressed bytes of all archives of an attempt
	MaxRatio   int64 // uncompressed / compressed, checked once an entry (or a tar stream) passes RatioFloor bytes
	RatioFloor int64
	MaxDepth   int // path components
	MaxPath    int // bytes of an entry's path
}

// DefaultLimits are the KB defaults.
func DefaultLimits() Limits {
	return Limits{MaxEntries: 10_000, MaxBytes: 256 << 20, MaxTotal: 512 << 20, MaxRatio: 100, RatioFloor: 1 << 20,
		MaxDepth: 32, MaxPath: 1024}
}

// Fetch downloads attachment id with token into w (at most max bytes).
type Fetch func(ctx context.Context, id, token string, w io.Writer, max int64) error

// Deliverer is app.AttachmentDeliverer.
type Deliverer struct{ Fetch Fetch }

var _ app.AttachmentDeliverer = (*Deliverer)(nil)

// Deliver downloads list into dir/attachments; archives stay packed (UnpackAll runs in the sandbox). A download that fails or does not match
// its size and digest fails the delivery (the attempt fails; the user sends the message again).
func (d *Deliverer) Deliver(ctx context.Context, dir string, list []domain.AttachmentRef) (domain.Delivered, error) {
	out := domain.Delivered{Dir: filepath.Join(dir, domain.AttachmentsDir)}
	if err := os.RemoveAll(out.Dir); err != nil { // a delivery interrupted by a restart starts over
		return out, fmt.Errorf("clearing the attachments: %w", err)
	}
	if err := os.Mkdir(out.Dir, 0o700); err != nil {
		return out, fmt.Errorf("creating the attachments directory: %w", err)
	}
	for i, ref := range list {
		name := domain.AttachmentFileName(i+1, ref.Name)
		f := domain.DeliveredFile{Name: name, Path: filepath.Join(out.Dir, name), Kind: ref.Kind, Size: ref.Size}
		if err := d.download(ctx, ref, f.Path); err != nil {
			return out, fmt.Errorf("attachment %d (%s): %w", i+1, name, err)
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}

// UnpackAll extracts archives next to themselves (<path>.d) within lim and writes per archive what became of it to
// domain.UnpackReport in their directory. `ai-runner agent-exec` calls it inside the attempt's sandbox, right before
// the CLI; the runner daemon never parses an archive. A refused archive leaves nothing extracted. Every archive's
// bytes count against MaxTotal, refused ones too.
func UnpackAll(ctx context.Context, archives []string, lim Limits) error {
	if len(archives) == 0 {
		return nil
	}
	var rep strings.Builder
	budget := lim.MaxTotal
	for _, a := range archives {
		target := a + ".d"
		n, used, err := unpack(ctx, a, target, lim, budget)
		budget = max(0, budget-used)
		if err != nil {
			if rerr := os.RemoveAll(target); rerr != nil {
				return fmt.Errorf("removing a refused archive's files: %w", rerr)
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !refused(err) {
				return err
			}
			fmt.Fprintf(&rep, "%s: not unpacked: %v\n", filepath.Base(a), err)
			continue
		}
		fmt.Fprintf(&rep, "%s: unpacked into %s (%d files)\n", filepath.Base(a), filepath.Base(target), n)
	}
	p := filepath.Join(filepath.Dir(archives[0]), domain.UnpackReport)
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // G304: our own name
	if err != nil {
		return fmt.Errorf("writing the unpack report: %w", err)
	}
	_, err = f.WriteString(rep.String())
	return errors.Join(err, f.Close())
}

func (d *Deliverer) download(ctx context.Context, ref domain.AttachmentRef, p string) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // G304: our own name
	if err != nil {
		return fmt.Errorf("creating the file: %w", err)
	}
	h := sha256.New()
	c := &counter{w: io.MultiWriter(f, h)}
	err = d.Fetch(ctx, ref.ID, ref.Token.Reveal(), c, ref.Size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		return fmt.Errorf("downloading: %w", err)
	case c.n != ref.Size:
		return fmt.Errorf("downloaded %d bytes, expected %d", c.n, ref.Size)
	case hex.EncodeToString(h.Sum(nil)) != ref.SHA256:
		return errors.New("the download does not match its SHA-256")
	}
	return nil
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// ctxReader stops a copy once ctx ends (a cancel in the middle of a large entry).
type ctxReader struct {
	ctx context.Context //nolint:containedctx // bounds one extraction
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// Reasons an archive is not unpacked (no entry names: they are untrusted).
var (
	errFormat    = errors.New("not a readable zip or tar archive")
	errEntries   = errors.New("too many entries")
	errSize      = errors.New("too large when unpacked")
	errRatio     = errors.New("compression ratio too high (a zip bomb?)")
	errPath      = errors.New("an entry has an absolute, escaping or overlong path")
	errEntryType = errors.New("an entry is a link, device or other special file")
	errClash     = errors.New("two entries have the same path")
)

// errLocal: this machine could not read or write (a full disk): not the archive's fault, the run fails.
var errLocal = errors.New("unpacking failed on this machine")

// refused reports an error that is the archive's own.
func refused(err error) bool {
	for _, e := range []error{errFormat, errEntries, errSize, errRatio, errPath, errEntryType, errClash} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// pathError: two entries clash, a name this file system refuses, or a local failure.
func pathError(err error) error {
	switch {
	case errors.Is(err, os.ErrExist), errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.EISDIR):
		return errClash
	case errors.Is(err, syscall.ENAMETOOLONG), errors.Is(err, syscall.EILSEQ), errors.Is(err, syscall.EINVAL):
		return errPath
	}
	return fmt.Errorf("%w: %w", errLocal, err)
}

// localWriter remembers a write error, to tell it from the archive's read errors.
type localWriter struct {
	w   io.Writer
	err error
}

func (l *localWriter) Write(p []byte) (int, error) {
	n, err := l.w.Write(p)
	if err != nil {
		l.err = err
	}
	return n, err
}

func satMul(a, b int64) int64 {
	if a > (1<<62)/max(b, 1) {
		return 1 << 62
	}
	return a * b
}

// unpack extracts archive into target (new) within lim and budget bytes; it returns the files written and bytes used.
func unpack(ctx context.Context, archive, target string, lim Limits, budget int64) (int, int64, error) {
	head := make([]byte, 4)
	f, err := os.Open(archive) //nolint:gosec // G304: our own file
	if err != nil {
		return 0, 0, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return 0, 0, err
	}
	_, err = io.ReadFull(f, head)
	_ = f.Close()
	if err != nil {
		return 0, 0, errFormat
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		return 0, 0, err
	}
	x := &extractor{ctx: ctx, root: target, lim: lim, left: min(budget, lim.MaxBytes), archiveSize: max(fi.Size(), 1)}
	switch {
	case string(head) == "PK\x03\x04" || string(head) == "PK\x05\x06":
		err = x.zip(archive)
	case head[0] == 0x1f && head[1] == 0x8b:
		err = x.tarFile(archive, true)
	default:
		err = x.tarFile(archive, false)
	}
	return x.files, x.used, err
}

type extractor struct {
	ctx         context.Context //nolint:containedctx // bounds one extraction
	root        string
	lim         Limits
	left        int64 // bytes still allowed
	used        int64
	files       int
	entries     int
	archiveSize int64
}

// entryPath checks an entry's name and returns its clean relative path ("" for the root itself).
func (x *extractor) entryPath(name string) (string, error) {
	if name == "" || len(name) > x.lim.MaxPath || strings.ContainsAny(name, "\\\x00") || path.IsAbs(name) {
		return "", errPath
	}
	for _, c := range strings.Split(name, "/") {
		if c == ".." {
			return "", errPath
		}
	}
	clean := path.Clean(name)
	if clean == "." {
		return "", nil
	}
	if strings.Count(clean, "/")+1 > x.lim.MaxDepth || strings.ContainsFunc(clean, func(r rune) bool { return r < 0x20 }) {
		return "", errPath
	}
	return clean, nil
}

func (x *extractor) entry() error {
	if err := x.ctx.Err(); err != nil {
		return err
	}
	if x.entries++; x.entries > x.lim.MaxEntries {
		return errEntries
	}
	return nil
}

func (x *extractor) dir(rel string) error {
	if rel == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(x.root, filepath.FromSlash(rel)), 0o700); err != nil {
		return pathError(err)
	}
	return nil
}

// file writes one regular file from r; compressed is its compressed size when known (zip), 0 otherwise.
func (x *extractor) file(rel string, r io.Reader, compressed int64) error {
	if rel == "" {
		return errPath
	}
	p := filepath.Join(x.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return pathError(err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // G304: checked path below root
	if err != nil {
		return pathError(err)
	}
	// The ratio bounds the copy itself: a bomb is cut while it inflates, not after it was written.
	room := max(x.lim.RatioFloor, satMul(x.archiveSize, x.lim.MaxRatio)) - x.used
	w := &localWriter{w: f}
	n, err := io.Copy(w, io.LimitReader(ctxReader{x.ctx, r}, min(x.left, room)+1))
	if cerr := f.Close(); cerr != nil && w.err == nil {
		w.err = cerr
	}
	x.used += n
	x.left -= n
	switch {
	case w.err != nil:
		return fmt.Errorf("%w: %w", errLocal, w.err)
	case x.left < 0:
		return errSize
	case n > room:
		return errRatio
	case err != nil:
		return errFormat
	case compressed > 0 && n > x.lim.RatioFloor && n/compressed > x.lim.MaxRatio:
		return errRatio
	}
	x.files++
	return nil
}

func (x *extractor) zip(archive string) error {
	if many, err := tooManyHeaders(archive, x.lim.MaxEntries); err != nil {
		return fmt.Errorf("%w: %w", errLocal, err)
	} else if many {
		return errEntries
	}
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return errFormat
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > x.lim.MaxEntries {
		return errEntries
	}
	for _, zf := range zr.File {
		if err := x.entry(); err != nil {
			return err
		}
		rel, err := x.entryPath(zf.Name)
		if err != nil {
			return err
		}
		mode := zf.Mode()
		switch {
		case mode.IsDir():
			err = x.dir(rel)
		case mode.IsRegular():
			err = x.zipFile(zf, rel)
		default:
			return errEntryType
		}
		if err != nil {
			return err
		}
		if err := x.ratio(); err != nil {
			return err
		}
	}
	return nil
}

// ratio bounds what the archive unpacks to by its real size on disk (headers may lie about compressed sizes).
func (x *extractor) ratio() error {
	if x.used > x.lim.RatioFloor && x.used/x.archiveSize > x.lim.MaxRatio {
		return errRatio
	}
	return nil
}

// tooManyHeaders reports whether the file holds more than limit central directory headers. zip.OpenReader allocates
// an entry for every header it finds, whatever count the end record (or its zip64 form) declares; each one it can
// parse starts with this signature, so counting signatures bounds it before anything is allocated.
func tooManyHeaders(archive string, limit int) (bool, error) {
	f, err := os.Open(archive) //nolint:gosec // G304: our own file
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	sig := []byte("PK\x01\x02")
	buf := make([]byte, 64<<10)
	kept, n := 0, 0
	for {
		r, err := f.Read(buf[kept:])
		chunk := buf[:kept+r]
		n += bytes.Count(chunk, sig)
		if n > limit {
			return true, nil
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		kept = copy(buf, chunk[max(0, len(chunk)-len(sig)+1):]) // a signature cut by the buffer's end
	}
}

func (x *extractor) zipFile(zf *zip.File, rel string) error {
	rc, err := zf.Open()
	if err != nil {
		return errFormat
	}
	defer func() { _ = rc.Close() }()
	return x.file(rel, rc, max(int64(zf.CompressedSize64), 1)) //nolint:gosec // G115: a zip's sizes fit int64 in practice; a lie only lowers the ratio check, the size bound still holds
}

func (x *extractor) tarFile(archive string, gz bool) error {
	f, err := os.Open(archive) //nolint:gosec // G304: our own file
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = bufio.NewReader(f)
	if gz {
		g, err := gzip.NewReader(r)
		if err != nil {
			return errFormat
		}
		defer func() { _ = g.Close() }()
		r = g
	}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errFormat
		}
		if err := x.entry(); err != nil {
			return err
		}
		rel, err := x.entryPath(h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = x.dir(rel)
		case tar.TypeReg, '\x00':
			err = x.file(rel, tr, 0)
		default:
			return errEntryType
		}
		if err != nil {
			return err
		}
		if err := x.ratio(); err != nil { // a tar stream's ratio is the whole archive's (a gzip of zeros)
			return err
		}
	}
}
