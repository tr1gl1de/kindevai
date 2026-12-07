//go:build unix

package outputs

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func write(t *testing.T, p string, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func collect(t *testing.T, src string, lim domain.OutputLimits) (domain.Collected, string) {
	t.Helper()
	dst := filepath.Join(t.TempDir(), domain.CollectedDir)
	c, err := Collect(t.Context(), src, dst, lim)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	var m domain.Collected
	b, err := os.ReadFile(filepath.Join(dst, domain.CollectedManifest))
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatalf("manifest: %v", err)
	}
	if len(m.Files) != len(c.Files) {
		t.Fatalf("manifest %+v differs from result %+v", m, c)
	}
	return c, dst
}

func reasons(c domain.Collected) map[string]string {
	out := map[string]string{}
	for _, s := range c.Skipped {
		out[s.Name] = s.Reason
	}
	return out
}

// AC: top-level files are returned as they are (size and SHA-256 in the manifest), a top-level directory as
// <name>.zip; names are kept, order is sorted.
func TestCollectFilesAndZipsDirectories(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	write(t, filepath.Join(src, "report.md"), "# Report")
	write(t, filepath.Join(src, "site", "index.html"), "<p>hi</p>")
	write(t, filepath.Join(src, "site", "css", "a.css"), "p{}")
	if err := os.Mkdir(filepath.Join(src, "site", "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	c, dst := collect(t, src, domain.DefaultOutputLimits())
	if len(c.Files) != 2 || c.Files[0].Name != "report.md" || c.Files[1].Name != "site.zip" || len(c.Skipped) != 0 {
		t.Fatalf("collected %+v", c)
	}
	b, _ := os.ReadFile(filepath.Join(dst, c.Files[0].File))
	sum := sha256.Sum256(b)
	if string(b) != "# Report" || c.Files[0].Size != 8 || c.Files[0].SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("file %+v = %q", c.Files[0], b)
	}
	z, err := zip.OpenReader(filepath.Join(dst, c.Files[1].File))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		if !f.FileInfo().IsDir() && f.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode %v", f.Name, f.Mode())
		}
	}
	if want := []string{"css/", "css/a.css", "empty/", "index.html"}; !slices.Equal(names, want) {
		t.Fatalf("zip entries %v, want %v", names, want)
	}
}

// AC: the zip is deterministic (same tree, same bytes).
func TestCollectZipIsDeterministic(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	write(t, filepath.Join(src, "d", "b.txt"), "b")
	write(t, filepath.Join(src, "d", "a.txt"), "a")
	c1, d1 := collect(t, src, domain.DefaultOutputLimits())
	c2, d2 := collect(t, src, domain.DefaultOutputLimits())
	b1, _ := os.ReadFile(filepath.Join(d1, c1.Files[0].File))
	b2, _ := os.ReadFile(filepath.Join(d2, c2.Files[0].File))
	if !bytes.Equal(b1, b2) || c1.Files[0].SHA256 != c2.Files[0].SHA256 {
		t.Fatal("two collections of the same tree differ")
	}
}

// AC: symlinks (to ~/.ssh, to a file outside), hardlinks to a runner file, FIFOs and invalid names are skipped
// with a reason and never followed, at the top level and inside a directory.
func TestCollectRefusesLinksAndSpecialFiles(t *testing.T) {
	t.Parallel()
	src, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, ".ssh", "id_ed25519"), "SECRET KEY")
	write(t, filepath.Join(outside, "runner.key"), "RUNNER SECRET")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(filepath.Join(outside, ".ssh"), filepath.Join(src, "ssh")))
	must(os.Symlink(filepath.Join(outside, ".ssh", "id_ed25519"), filepath.Join(src, "key.txt")))
	must(os.Link(filepath.Join(outside, "runner.key"), filepath.Join(src, "hard.txt")))
	must(syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600))
	write(t, filepath.Join(src, "bad\nname.txt"), "x")
	write(t, filepath.Join(src, "dir", "ok.txt"), "ok")
	must(os.Symlink(filepath.Join(outside, ".ssh"), filepath.Join(src, "dir", "ssh")))
	must(os.Link(filepath.Join(outside, "runner.key"), filepath.Join(src, "dir", "hard.txt")))
	must(syscall.Mkfifo(filepath.Join(src, "dir", "pipe"), 0o600))
	c, dst := collect(t, src, domain.DefaultOutputLimits())
	r := reasons(c)
	want := map[string]string{"ssh": domain.SkipSymlink, "key.txt": domain.SkipSymlink, "hard.txt": domain.SkipHardlink,
		"pipe": domain.SkipSpecial, "bad?name.txt": domain.SkipName, "dir/ssh": domain.SkipSymlink,
		"dir/hard.txt": domain.SkipHardlink, "dir/pipe": domain.SkipSpecial}
	for n, why := range want {
		if r[n] != why {
			t.Errorf("%q: reason %q, want %q (all %v)", n, r[n], why, r)
		}
	}
	if len(c.Files) != 1 || c.Files[0].Name != "dir.zip" {
		t.Fatalf("collected %+v", c.Files)
	}
	_ = filepath.Walk(dst, func(p string, fi os.FileInfo, _ error) error {
		if fi != nil && fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			if bytes.Contains(b, []byte("SECRET")) {
				t.Errorf("%s holds a secret from outside the outbox", p)
			}
		}
		return nil
	})
}

// AC: a directory beyond 10,000 entries or 32 levels, a file over the per-file limit and files beyond the count or
// the attempt's total are skipped, never truncated.
func TestCollectLimits(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	lim := domain.DefaultOutputLimits()
	lim.FileBytes, lim.Bytes, lim.Files, lim.Entries, lim.Depth = 100, 150, 3, 50, 4
	write(t, filepath.Join(src, "a-big.bin"), strings.Repeat("x", 101))
	write(t, filepath.Join(src, "b.txt"), strings.Repeat("b", 80))
	write(t, filepath.Join(src, "c.txt"), strings.Repeat("c", 80)) // over the total
	write(t, filepath.Join(src, "d.txt"), "d")
	write(t, filepath.Join(src, "e.txt"), "e")
	write(t, filepath.Join(src, "f.txt"), "f") // the fourth file
	for i := range 51 {
		write(t, filepath.Join(src, "0many", strings.Repeat("n", 1+i%7)+string(rune('a'+i%26))+string(rune('a'+i/26))), "")
	}
	write(t, filepath.Join(src, "0deep", "1", "2", "3", "4", "5", "x.txt"), "x")
	c, _ := collect(t, src, lim)
	r := reasons(c)
	for n, why := range map[string]string{"a-big.bin": domain.SkipTooLarge, "c.txt": domain.SkipAttempt,
		"0many": domain.SkipEntries, "0deep": domain.SkipDepth, "f.txt": domain.SkipTooMany} {
		if r[n] != why {
			t.Errorf("%q: reason %q, want %q (all %v)", n, r[n], why, r)
		}
	}
	var got []string
	for _, f := range c.Files {
		got = append(got, f.Name)
	}
	if !slices.Equal(got, []string{"b.txt", "d.txt", "e.txt"}) {
		t.Fatalf("collected %v", got)
	}
}

// AC: a missing outbox returns nothing; a collected dir planted beforehand (a symlink) is replaced, never followed.
func TestCollectMissingOutboxAndPlantedTarget(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	victim := t.TempDir()
	write(t, filepath.Join(victim, "keep"), "keep")
	dst := filepath.Join(state, domain.CollectedDir)
	if err := os.Symlink(victim, dst); err != nil {
		t.Fatal(err)
	}
	c, err := Collect(t.Context(), filepath.Join(state, "missing"), dst, domain.DefaultOutputLimits())
	if err != nil || len(c.Files) != 0 {
		t.Fatalf("Collect = %+v, %v", c, err)
	}
	if fi, err := os.Lstat(dst); err != nil || !fi.IsDir() {
		t.Fatalf("collected dir: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
		t.Fatal("the planted symlink's target was touched")
	}
	if _, err := os.Stat(filepath.Join(victim, domain.CollectedManifest)); err == nil {
		t.Fatal("the manifest was written through the planted symlink")
	}
}

// AC: the outbox's size on disk is measured without following links (the watchdog's cap).
func TestUsage(t *testing.T) {
	t.Parallel()
	src, outside := t.TempDir(), t.TempDir()
	write(t, filepath.Join(outside, "big"), strings.Repeat("x", 1000))
	write(t, filepath.Join(src, "a"), strings.Repeat("a", 10))
	write(t, filepath.Join(src, "d", "b"), strings.Repeat("b", 20))
	if err := os.Symlink(outside, filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	lim := domain.DefaultOutputLimits()
	if why := Over(src, lim); why != "" {
		t.Fatalf("Over = %q", why)
	}
	lim.Disk = 25
	if why := Over(src, lim); why == "" {
		t.Fatal("an outbox over its cap was not reported")
	}
	if why := Over(filepath.Join(src, "missing"), lim); why != "" {
		t.Fatalf("missing outbox: %q", why)
	}
}

// AC: a directory of more than 10,000 entries (the default limit) is skipped as a whole.
func TestCollectSkipsATenThousandFileDirectory(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	dir := filepath.Join(src, "flood")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range domain.DefaultOutputLimits().Entries + 1 {
		f, err := os.Create(filepath.Join(dir, strconv.Itoa(i)))
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	c, _ := collect(t, src, domain.DefaultOutputLimits())
	if len(c.Files) != 0 || reasons(c)["flood"] != domain.SkipEntries {
		t.Fatalf("collected %+v", c)
	}
}
