package binary

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type entry struct {
	name string
	typ  byte
	body string
}

func archive(t *testing.T, es ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o755, Size: int64(len(e.body))}
		if e.typ != tar.TypeReg {
			h.Size, h.Linkname = 0, "/etc/shadow"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func install(t *testing.T) Binary {
	t.Helper()
	dir := t.TempDir()
	exe := filepath.Join(dir, "ai-runner")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil { //nolint:gosec // test executable
		t.Fatal(err)
	}
	return Binary{Exe: exe, TempDir: t.TempDir()}
}

func feed(b []byte) func(io.Writer) error {
	return func(w io.Writer) error { _, err := w.Write(b); return err }
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p) //nolint:gosec // test path
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

func TestStageSwapRollback(t *testing.T) {
	t.Parallel()
	b := install(t)
	a := archive(t, entry{"LICENSE", tar.TypeReg, "MIT"}, entry{"./ai-runner", tar.TypeReg, "new"})
	if err := b.Stage(context.Background(), sha256.Sum256(a), feed(a)); err != nil {
		t.Fatal(err)
	}
	if read(t, b.Exe+".new") != "new" {
		t.Fatal("not staged")
	}
	if err := b.Swap(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if read(t, b.Exe) != "new" || read(t, b.Exe+".prev") != "old" {
		t.Fatalf("after swap: %q %q", read(t, b.Exe), read(t, b.Exe+".prev"))
	}
	if st, _ := os.Stat(b.Exe); st.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", st.Mode())
	}
	if err := b.Rollback(); err != nil {
		t.Fatal(err)
	}
	if read(t, b.Exe) != "old" || read(t, b.Exe+".prev") != "old" {
		t.Fatal("rollback did not restore the previous binary")
	}
}

// KIN-232: a download that does not match SHA256SUMS is never extracted; a link or a missing ai-runner is refused.
func TestStageRefuses(t *testing.T) {
	t.Parallel()
	good := archive(t, entry{"ai-runner", tar.TypeReg, "new"})
	for name, tc := range map[string]struct {
		a    []byte
		want [32]byte
		err  error
	}{
		"checksum mismatch": {good, sha256.Sum256([]byte("other")), ErrChecksum},
		"symlink":           {archive(t, entry{"ai-runner", tar.TypeSymlink, ""}), [32]byte{}, ErrArchive},
		"missing":           {archive(t, entry{"README.md", tar.TypeReg, "x"}), [32]byte{}, ErrArchive},
		"not gzip":          {[]byte("plain"), [32]byte{}, ErrArchive},
	} {
		b := install(t)
		want := tc.want
		if want == ([32]byte{}) {
			want = sha256.Sum256(tc.a)
		}
		if err := b.Stage(context.Background(), want, feed(tc.a)); !errors.Is(err, tc.err) {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := os.Stat(b.Exe + ".new"); err == nil {
			t.Errorf("%s: staged anyway", name)
		}
	}
}

func TestSmoke(t *testing.T) {
	t.Parallel()
	v, _ := protocol.ParseVersion("1.5.0")
	for out, ok := range map[string]bool{"ai-runner 1.5.0 linux/amd64\n": true, "ai-runner 1.4.0 linux/amd64\n": false} {
		b := Binary{Exe: "/x/ai-runner", Run: func(_ context.Context, p string, args ...string) ([]byte, error) {
			if p != "/x/ai-runner.new" || len(args) != 1 || args[0] != "version" {
				t.Errorf("ran %s %v", p, args)
			}
			return []byte(out), nil
		}}
		if err := b.Smoke(context.Background(), v); (err == nil) != ok {
			t.Errorf("%q: %v", out, err)
		}
	}
}

// KIN-259: a download killed mid-way leaves its archive in the state dir; the next Stage removes such leftovers
// (only this updater's own pattern, never other files, and never through a link).
func TestStageRemovesStaleDownloads(t *testing.T) {
	t.Parallel()
	b := install(t)
	stale := filepath.Join(b.TempDir, "kindevai-runner-update-123.tar.gz")
	keep := filepath.Join(b.TempDir, "update-result.json")
	outside := filepath.Join(t.TempDir(), "victim")
	for _, p := range []string{stale, keep, outside} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(b.TempDir, "kindevai-runner-update-link.tar.gz")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	a := archive(t, entry{"ai-runner", tar.TypeReg, "new"})
	if err := b.Stage(context.Background(), sha256.Sum256(a), feed(a)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{stale, link} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s left behind: %v", filepath.Base(p), err)
		}
	}
	for _, p := range []string{keep, outside} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed: %v", p, err)
		}
	}
	left, _ := filepath.Glob(filepath.Join(b.TempDir, "kindevai-runner-update-*"))
	if len(left) != 0 {
		t.Fatalf("downloads left: %v", left)
	}
}

// KIN-259 review: the hook runs after the previous binary is kept and before the rename; its error stops the swap.
func TestSwapHook(t *testing.T) {
	t.Parallel()
	b := install(t)
	a := archive(t, entry{"ai-runner", tar.TypeReg, "new"})
	if err := b.Stage(context.Background(), sha256.Sum256(a), feed(a)); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("no marker")
	if err := b.Swap(func() error {
		if read(t, b.Exe+".prev") != "old" || read(t, b.Exe) != "old" {
			t.Error("hook ran at the wrong moment")
		}
		return boom
	}); !errors.Is(err, boom) || read(t, b.Exe) != "old" {
		t.Fatalf("Swap = %v, exe %q", err, read(t, b.Exe))
	}
}

// KIN-526: the new binary was just written; exec says ETXTBSY while a forked child still holds it open. Smoke retries.
func TestSmokeRetriesATextFileBusy(t *testing.T) {
	t.Parallel()
	v, _ := protocol.ParseVersion("1.5.0")
	calls, slept := 0, 0
	b := Binary{Exe: "/x/ai-runner", Sleep: func(time.Duration) { slept++ }, Run: func(context.Context, string, ...string) ([]byte, error) {
		if calls++; calls < 3 {
			return nil, &os.PathError{Op: "fork/exec", Path: "/x/ai-runner.new", Err: syscall.ETXTBSY}
		}
		return []byte("ai-runner 1.5.0 linux/amd64\n"), nil
	}}
	if err := b.Smoke(context.Background(), v); err != nil || calls != 3 || slept != 2 {
		t.Fatalf("err %v calls %d slept %d", err, calls, slept)
	}
}

func TestSmokeGivesUpOnAPersistentlyBusyFile(t *testing.T) {
	t.Parallel()
	v, _ := protocol.ParseVersion("1.5.0")
	b := Binary{Exe: "/x/ai-runner", Sleep: func(time.Duration) {}, Run: func(context.Context, string, ...string) ([]byte, error) {
		return nil, syscall.ETXTBSY
	}}
	if err := b.Smoke(context.Background(), v); !errors.Is(err, ErrSmoke) || !errors.Is(err, syscall.ETXTBSY) {
		t.Fatalf("err %v", err)
	}
}

func TestSmokeReturnsTheContextErrorOnCancel(t *testing.T) {
	t.Parallel()
	v, _ := protocol.ParseVersion("1.5.0")
	ctx, cancel := context.WithCancel(context.Background())
	b := Binary{Exe: "/x/ai-runner", Sleep: func(time.Duration) { cancel() }, Run: func(context.Context, string, ...string) ([]byte, error) {
		return nil, syscall.ETXTBSY
	}}
	if err := b.Smoke(ctx, v); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}
