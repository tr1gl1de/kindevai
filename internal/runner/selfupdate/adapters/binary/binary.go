// Package binary stages, checks and swaps the ai-runner binary (KIN-232): the downloaded archive is verified
// against the expected SHA-256 before anything is extracted, only the regular file "ai-runner" is taken from it
// (bounded, no links), the new binary must report the expected version, and the swap is a rename in the binary's
// own directory with the previous binary kept as <binary>.prev.
package binary

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/execbusy"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// Errors of staging.
var (
	ErrChecksum = errors.New("checksum mismatch: the download does not match SHA256SUMS")
	ErrArchive  = errors.New("the release archive does not contain a usable ai-runner")
	ErrSmoke    = errors.New("the new binary did not report the expected version")
)

// maxEntries bounds the archive entries read before ai-runner is found.
const maxEntries = 256

// Binary is the installed ai-runner at Exe (os.Executable resolved).
type Binary struct {
	Exe string
	// TempDir holds the downloaded archive ("" : the system temp dir).
	TempDir string
	// Run executes a program and returns its stdout; nil: exec with a timeout.
	Run func(ctx context.Context, path string, args ...string) ([]byte, error)
	// Sleep pauses between retries of a busy executable; nil: time.Sleep.
	Sleep func(time.Duration)
}

func (b Binary) newPath() string  { return b.Exe + ".new" }
func (b Binary) prevPath() string { return b.Exe + ".prev" }

// downloadPattern names the archive files Stage creates in TempDir.
const downloadPattern = "kindevai-runner-update-*.tar.gz"

// Stage downloads the archive through fill into a temp file, checks its SHA-256 against want and extracts ai-runner
// to <Exe>.new (mode 0755). Archives an earlier, killed download left in TempDir are removed first (KIN-259).
func (b Binary) Stage(ctx context.Context, want [32]byte, fill func(io.Writer) error) error {
	b.removeStale()
	f, err := os.CreateTemp(b.TempDir, downloadPattern)
	if err != nil {
		return fmt.Errorf("creating the download file: %w", err)
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	h := sha256.New()
	if err := fill(io.MultiWriter(f, h)); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(h.Sum(nil), want[:]) != 1 {
		return ErrChecksum
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return b.extract(ctx, f)
}

// removeStale removes leftover downloads in TempDir (only the update unit's own directory: the shared system temp
// dir is never swept). os.Remove deletes a planted link itself, never its target. Only one updater runs at a time
// (a oneshot unit), so nothing in use is removed.
func (b Binary) removeStale() {
	if b.TempDir == "" {
		return
	}
	old, _ := filepath.Glob(filepath.Join(b.TempDir, downloadPattern))
	for _, p := range old {
		_ = os.Remove(p)
	}
}

func (b Binary) extract(ctx context.Context, r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrArchive, err)
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	for range maxEntries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: %w", ErrArchive, err)
		}
		if path.Clean(hdr.Name) != "ai-runner" {
			continue
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Size <= 0 || hdr.Size > domain.MaxBinary {
			return fmt.Errorf("%w: ai-runner is not a regular file of a sane size", ErrArchive)
		}
		return b.writeNew(tr, hdr.Size)
	}
	return ErrArchive
}

func (b Binary) writeNew(r io.Reader, size int64) error {
	dst := b.newPath()
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) { // a leftover (or a planted link)
		return fmt.Errorf("removing %s: %w", dst, err)
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755) //nolint:gosec // G302,G304: an executable next to the binary
	if err != nil {
		return fmt.Errorf("creating %s: %w", dst, err)
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if err == nil && n != size {
		err = fmt.Errorf("%w: truncated", ErrArchive)
	}
	if err == nil {
		err = f.Chmod(0o755) //nolint:gosec // G302: an executable
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(dst)
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

// Smoke runs `<Exe>.new version` and checks it reports v.
func (b Binary) Smoke(ctx context.Context, v protocol.Version) error {
	run := b.Run
	if run == nil {
		run = execRun
	}
	// The file was just written: a child forked meanwhile may still hold it open, and exec says ETXTBSY (KIN-526).
	out, err := execbusy.Retry(ctx, b.Sleep, func() ([]byte, error) { return run(ctx, b.newPath(), "version") })
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		return fmt.Errorf("%w: %w", ErrSmoke, err)
	}
	if !domain.VersionOutputMatches(out, v) {
		return ErrSmoke
	}
	return nil
}

// Swap keeps the installed binary as <Exe>.prev, runs before (the updater records its pending marker there, KIN-259:
// .prev is then the binary a recovery restores) and renames <Exe>.new over it; an error of before stops the swap.
func (b Binary) Swap(before func() error) error {
	if err := copyFile(b.Exe, b.prevPath()); err != nil {
		return fmt.Errorf("keeping the previous binary: %w", err)
	}
	if err := before(); err != nil {
		return err
	}
	if err := os.Rename(b.newPath(), b.Exe); err != nil {
		return fmt.Errorf("replacing %s: %w", b.Exe, err)
	}
	return syncDir(filepath.Dir(b.Exe))
}

// Rollback restores <Exe>.prev over the binary (the .prev file stays).
func (b Binary) Rollback() error {
	tmp := b.Exe + ".rollback"
	if err := copyFile(b.prevPath(), tmp); err != nil {
		return fmt.Errorf("restoring the previous binary: %w", err)
	}
	if err := os.Rename(tmp, b.Exe); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("restoring the previous binary: %w", err)
	}
	return syncDir(filepath.Dir(b.Exe))
}

// Discard removes a staged binary that was not installed.
func (b Binary) Discard() { _ = os.Remove(b.newPath()) }

// copyFile copies the regular file src to dst atomically (temp + rename), mode 0755.
func copyFile(src, dst string) error {
	in, err := os.Open(src) //nolint:gosec // G304: the installed binary
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	tmp := dst + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755) //nolint:gosec // G302,G304: an executable next to the binary
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(0o755) //nolint:gosec // G302: an executable
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: the binary's directory
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	_ = d.Sync() // best effort: not every filesystem syncs directories
	return nil
}

func execRun(ctx context.Context, p string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, args...) //nolint:gosec // G204: the staged, checksum-verified binary
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	return cmd.Output()
}
