//go:build unix

package attachments

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

type zentry struct {
	name string
	mode os.FileMode
	data []byte
}

func zipOf(t *testing.T, entries ...zentry) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(e.data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type tentry struct {
	name string
	typ  byte
	data []byte
	link string
}

func tarOf(t *testing.T, gz bool, entries ...tentry) []byte {
	t.Helper()
	var b bytes.Buffer
	var w io.Writer = &b
	var g *gzip.Writer
	if gz {
		g = gzip.NewWriter(&b)
		w = g
	}
	tw := tar.NewWriter(w)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.typ, Mode: 0o644, Size: int64(len(e.data)), Linkname: e.link}
		if e.typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			_, _ = tw.Write(e.data)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if g != nil {
		_ = g.Close()
	}
	return b.Bytes()
}

// run unpacks data into a fresh directory and returns the extracted root, files and error; it also checks that
// nothing was written next to the target.
func run(t *testing.T, data []byte, lim Limits) (string, int, error) {
	t.Helper()
	dir := t.TempDir()
	archive := filepath.Join(dir, "a")
	if err := os.WriteFile(archive, data, 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "a.d")
	n, _, err := unpack(t.Context(), archive, target, lim, lim.MaxTotal)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != "a" && e.Name() != "a.d" {
			t.Errorf("written outside the target: %s", e.Name())
		}
	}
	return target, n, err
}

// AC (KIN-124): a regular zip, tar and tar.gz unpack into the target: regular files 0600 and directories only.
func TestUnpackRegularArchives(t *testing.T) {
	t.Parallel()
	for name, data := range map[string][]byte{
		"zip": zipOf(t, zentry{name: "src/", mode: os.ModeDir | 0o755}, zentry{name: "src/main.go", data: []byte("package main")},
			zentry{name: "README.md", data: []byte("hi")}),
		"tar": tarOf(t, false, tentry{name: "src/", typ: tar.TypeDir}, tentry{name: "src/main.go", typ: tar.TypeReg, data: []byte("package main")},
			tentry{name: "./README.md", typ: tar.TypeReg, data: []byte("hi")}),
		"tar.gz": tarOf(t, true, tentry{name: "src/main.go", typ: tar.TypeReg, data: []byte("package main")},
			tentry{name: "README.md", typ: tar.TypeReg, data: []byte("hi")}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, n, err := run(t, data, DefaultLimits())
			if err != nil || n != 2 {
				t.Fatalf("unpack %d %v", n, err)
			}
			b, err := os.ReadFile(filepath.Join(root, "src", "main.go"))
			if err != nil || string(b) != "package main" {
				t.Fatalf("content %q %v", b, err)
			}
			fi, _ := os.Stat(filepath.Join(root, "README.md"))
			if fi.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v", fi.Mode())
			}
		})
	}
}

// AC: path traversal, absolute paths, links, devices, duplicates, too many entries, too much data and a high
// compression ratio refuse the whole archive; nothing lands outside the target.
func TestUnpackRefusesUnsafeArchives(t *testing.T) {
	t.Parallel()
	small := DefaultLimits()
	small.MaxEntries, small.MaxBytes = 3, 1000
	zeros := bytes.Repeat([]byte{0}, 3<<20)
	cases := map[string]struct {
		data []byte
		lim  Limits
		want error
	}{
		"zip traversal":      {zipOf(t, zentry{name: "../evil.txt", data: []byte("x")}), DefaultLimits(), errPath},
		"zip nested escape":  {zipOf(t, zentry{name: "a/../../evil.txt", data: []byte("x")}), DefaultLimits(), errPath},
		"zip absolute":       {zipOf(t, zentry{name: "/tmp/evil.txt", data: []byte("x")}), DefaultLimits(), errPath},
		"zip backslash":      {zipOf(t, zentry{name: `..\evil.txt`, data: []byte("x")}), DefaultLimits(), errPath},
		"zip symlink":        {zipOf(t, zentry{name: "link", mode: os.ModeSymlink | 0o777, data: []byte("/etc/passwd")}), DefaultLimits(), errEntryType},
		"zip duplicate":      {zipOf(t, zentry{name: "a.txt", data: []byte("1")}, zentry{name: "a.txt", data: []byte("2")}), DefaultLimits(), errClash},
		"zip file then dir":  {zipOf(t, zentry{name: "a", data: []byte("1")}, zentry{name: "a/b", data: []byte("2")}), DefaultLimits(), errClash},
		"zip entries":        {zipOf(t, zentry{name: "1"}, zentry{name: "2"}, zentry{name: "3"}, zentry{name: "4"}), small, errEntries},
		"zip size":           {zipOf(t, zentry{name: "big", data: bytes.Repeat([]byte("ab"), 600)}), small, errSize},
		"zip bomb ratio":     {zipOf(t, zentry{name: "zeros", data: zeros}), DefaultLimits(), errRatio},
		"tar symlink":        {tarOf(t, false, tentry{name: "link", typ: tar.TypeSymlink, link: "/etc/passwd"}), DefaultLimits(), errEntryType},
		"tar hardlink":       {tarOf(t, false, tentry{name: "link", typ: tar.TypeLink, link: "/etc/passwd"}), DefaultLimits(), errEntryType},
		"tar device":         {tarOf(t, false, tentry{name: "dev", typ: tar.TypeChar}), DefaultLimits(), errEntryType},
		"tar traversal":      {tarOf(t, false, tentry{name: "../../x", typ: tar.TypeReg, data: []byte("x")}), DefaultLimits(), errPath},
		"tar.gz bomb ratio":  {tarOf(t, true, tentry{name: "zeros", typ: tar.TypeReg, data: zeros}), DefaultLimits(), errRatio},
		"not an archive":     {[]byte("just some text that is not an archive at all, but long enough to be read....."), DefaultLimits(), errFormat},
		"truncated tar.gz":   {tarOf(t, true, tentry{name: "a", typ: tar.TypeReg, data: bytes.Repeat([]byte("x"), 5000)})[:40], DefaultLimits(), errFormat},
		"deep path":          {zipOf(t, zentry{name: strings.Repeat("d/", 40) + "f", data: []byte("x")}), DefaultLimits(), errPath},
		"control characters": {zipOf(t, zentry{name: "a\nb", data: []byte("x")}), DefaultLimits(), errPath},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, _, err := run(t, c.data, c.lim)
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}

func digest(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// AC: delivery downloads every file under its safe local name, verifies size and digest (a mismatch fails the
// delivery), unpacks archives next to them and keeps an unsafe archive packed with a note.
func TestDeliver(t *testing.T) {
	t.Parallel()
	good := zipOf(t, zentry{name: "x.txt", data: []byte("x")})
	bad := zipOf(t, zentry{name: "../x.txt", data: []byte("x")})
	img := []byte("\x89PNG\r\n\x1a\nimage")
	files := map[string][]byte{"i": img, "g": good, "b": bad}
	var tokens []string
	d := &Deliverer{Fetch: func(_ context.Context, id, token string, w io.Writer, max int64) error {
		tokens = append(tokens, token)
		data, ok := files[id]
		if !ok {
			return errors.New("not found")
		}
		if int64(len(data)) > max {
			return errors.New("too large")
		}
		_, err := w.Write(data)
		return err
	}}
	ref := func(id, name, kind string) domain.AttachmentRef {
		return domain.AttachmentRef{ID: id, Name: name, Size: int64(len(files[id])), SHA256: digest(files[id]), Kind: kind,
			Token: domain.NewSecret("tok-" + id)}
	}
	dir := t.TempDir()
	out, err := d.Deliver(t.Context(), dir, []domain.AttachmentRef{ref("i", "../../shot.png", "image"),
		ref("g", "src.zip", "archive"), ref("b", "evil zip.zip", "archive")})
	if err != nil {
		t.Fatal(err)
	}
	if out.Dir != filepath.Join(dir, "attachments") || len(out.Files) != 3 || strings.Join(tokens, ",") != "tok-i,tok-g,tok-b" {
		t.Fatalf("delivered %+v %v", out, tokens)
	}
	if out.Files[0].Name != "01-shot.png" || out.Files[2].Name != "03-evil_zip.zip" {
		t.Fatalf("files %+v", out.Files)
	}
	if imgs := out.Images(); len(imgs) != 1 || imgs[0] != filepath.Join(dir, "attachments", "01-shot.png") {
		t.Fatalf("images %v", imgs)
	}
	if ds, _ := filepath.Glob(filepath.Join(dir, "attachments", "*.d")); len(ds) != 0 {
		t.Fatalf("the download unpacked %v", ds) // the daemon never parses an archive
	}
	sec := out.PromptSection(false)
	if !strings.Contains(sec, "<untrusted source=\"attachments\"") || !strings.Contains(sec, "left packed") ||
		strings.Contains(sec, "../") {
		t.Fatalf("prompt section %q", sec)
	}

	// In the sandbox: the safe archive is unpacked, the unsafe one leaves nothing, the report says both.
	if err := UnpackAll(t.Context(), out.Archives(), DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	rep, _ := os.ReadFile(filepath.Join(out.Dir, domain.UnpackReport))
	if !strings.Contains(string(rep), "02-src.zip: unpacked into 02-src.zip.d (1 files)") ||
		!strings.Contains(string(rep), "03-evil_zip.zip: not unpacked") || !strings.Contains(out.PromptSection(true), domain.UnpackReport) {
		t.Fatalf("report %q", rep)
	}
	if _, err := os.Stat(filepath.Join(out.Dir, "03-evil_zip.zip.d")); !os.IsNotExist(err) {
		t.Fatal("the refused archive's directory was kept")
	}

	// A digest or size mismatch fails the delivery.
	wrong := ref("i", "a.png", "image")
	wrong.SHA256 = digest([]byte("other"))
	if _, err := d.Deliver(t.Context(), t.TempDir(), []domain.AttachmentRef{wrong}); err == nil {
		t.Fatal("digest mismatch accepted")
	}
	short := ref("i", "a.png", "image")
	short.Size++
	if _, err := d.Deliver(t.Context(), t.TempDir(), []domain.AttachmentRef{short}); err == nil {
		t.Fatal("size mismatch accepted")
	}
}

// AC (review): the ratio holds for the whole archive by its size on disk, whatever its headers claim: many entries
// each below the per-entry floor still trip it.
func TestUnpackBoundsTheWholeArchiveRatio(t *testing.T) {
	t.Parallel()
	var entries []zentry
	for i := range 12 {
		entries = append(entries, zentry{name: "z" + string(rune('a'+i)), data: bytes.Repeat([]byte{0}, 900<<10)})
	}
	if _, _, err := run(t, zipOf(t, entries...), DefaultLimits()); !errors.Is(err, errRatio) {
		t.Fatalf("got %v", err)
	}
}

// AC (review): the entry limit holds before the zip is parsed, whatever its end record declares.
func TestEntryLimitIgnoresTheDeclaredCount(t *testing.T) {
	t.Parallel()
	data := zipOf(t, zentry{name: "1"}, zentry{name: "2"}, zentry{name: "3"}, zentry{name: "4"})
	end := bytes.LastIndex(data, []byte("PK\x05\x06"))
	copy(data[end+8:], []byte{1, 0, 1, 0}) // "one entry"
	lim := DefaultLimits()
	lim.MaxEntries = 3
	if _, _, err := run(t, data, lim); !errors.Is(err, errEntries) {
		t.Fatalf("got %v", err)
	}
	// A signature across the scan's buffer boundary counts once.
	p := filepath.Join(t.TempDir(), "a")
	if err := os.WriteFile(p, append(bytes.Repeat([]byte("x"), 64<<10-2), "PK\x01\x02PK\x01\x02"...), 0o600); err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]bool{1: true, 2: false} {
		if got, err := tooManyHeaders(p, limit); err != nil || got != want {
			t.Errorf("limit %d: %v %v", limit, got, err)
		}
	}
}

// AC (review): a bomb is cut while it inflates, whatever compressed size its header claims.
func TestRatioCutsABombWhileItInflates(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "a")
	data := zipOf(t, zentry{name: "zeros", data: make([]byte, 64<<20)})
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	lim := DefaultLimits()
	_, used, err := unpack(t.Context(), p, p+".d", lim, lim.MaxTotal)
	if most := max(lim.RatioFloor, int64(len(data))*lim.MaxRatio) + 1; !errors.Is(err, errRatio) || used > most {
		t.Fatalf("wrote %d (at most %d): %v", used, most, err)
	}
}

// AC (review): a local failure is not blamed on the archive: the run fails.
func TestLocalFailuresFailTheRun(t *testing.T) {
	t.Parallel()
	if err := UnpackAll(t.Context(), []string{filepath.Join(t.TempDir(), "missing.zip")}, DefaultLimits()); err == nil {
		t.Fatal("a missing archive was reported as refused")
	}
	if refused(pathError(syscall.ENOSPC)) || !refused(pathError(syscall.ENOTDIR)) {
		t.Fatal("misclassified")
	}
}

// AC (review): every archive counts against the attempt's total, a refused one too, and a cancel stops the extraction.
func TestUnpackAllBoundsTheAttempt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var paths []string
	for _, n := range []string{"a", "b", "c"} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, zipOf(t, zentry{name: "f", data: bytes.Repeat([]byte("ab"), 300)}), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	lim := DefaultLimits()
	lim.MaxTotal = 1000
	if err := UnpackAll(t.Context(), paths, lim); err != nil {
		t.Fatal(err)
	}
	rep, _ := os.ReadFile(filepath.Join(dir, domain.UnpackReport))
	if strings.Count(string(rep), "unpacked into") != 1 || strings.Count(string(rep), "too large") != 2 {
		t.Fatalf("report %q", rep)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := UnpackAll(ctx, paths[1:], DefaultLimits()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}
