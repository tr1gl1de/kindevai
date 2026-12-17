//go:build unix

package outputs

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

const actions = `{"version":1,"actions":[{"kind":"comment","issue":"KIN-7","text":"ok"}]}`

// KIN-478: the tracker actions file is taken out of the artifacts into the collected directory, where the runner reads
// it back; it is never uploaded as a file for the user.
func TestCollectTakesTheTrackerActionsFileApart(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	write(t, filepath.Join(src, "report.md"), "# Report")
	write(t, filepath.Join(src, domain.TrackerActionsFile), actions)
	c, dst := collect(t, src, domain.DefaultOutputLimits())
	if len(c.Files) != 1 || c.Files[0].Name != "report.md" || len(c.Skipped) != 0 {
		t.Fatalf("collected %+v", c)
	}
	raw, why := ReadTrackerActions(dst)
	if why != "" || string(raw) != actions {
		t.Fatalf("read %q (%s)", raw, why)
	}
	if raw, why := ReadTrackerActions(filepath.Join(t.TempDir(), "none")); raw != nil || why != "" {
		t.Fatalf("no collected dir: %q %q", raw, why)
	}
	empty, _ := collect(t, t.TempDir(), domain.DefaultOutputLimits())
	if len(empty.Skipped) != 0 {
		t.Fatalf("no file: %+v", empty)
	}
}

// KIN-478: only a regular, single-link file of at most 16 KiB inside the outbox is read: a link (to a secret outside
// the outbox), a hardlink, a FIFO, a directory or a bigger file is skipped with its reason, never followed or read.
func TestCollectRefusesABadTrackerActionsFile(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	secret := filepath.Join(outside, "runner.key")
	write(t, secret, `{"version":1,"actions":[]} SECRET`)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		plant func(p string)
		why   string
	}{
		"symlink":   {func(p string) { must(os.Symlink(secret, p)) }, domain.SkipSymlink},
		"hardlink":  {func(p string) { must(os.Link(secret, p)) }, domain.SkipHardlink},
		"fifo":      {func(p string) { must(syscall.Mkfifo(p, 0o600)) }, domain.SkipSpecial},
		"directory": {func(p string) { write(t, filepath.Join(p, "a.json"), actions) }, domain.SkipSpecial},
		"too large": {func(p string) { write(t, p, actions+strings.Repeat(" ", domain.MaxTrackerActionsBytes)) }, domain.SkipTooLarge},
		"empty":     {func(p string) { write(t, p, "") }, domain.SkipEmpty},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := t.TempDir()
			tc.plant(filepath.Join(src, domain.TrackerActionsFile))
			c, dst := collect(t, src, domain.DefaultOutputLimits())
			if r := reasons(c); len(c.Files) != 0 || r[domain.TrackerActionsFile] != tc.why {
				t.Fatalf("collected %+v, reasons %v", c.Files, r)
			}
			if raw, _ := ReadTrackerActions(dst); raw != nil {
				t.Fatalf("read %q", raw)
			}
		})
	}
}

// KIN-478: the collected directory is writable by the agent too, so the copy is read again without following a link
// and within the bound.
func TestReadTrackerActionsDistrustsTheCollectedDir(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.json")
	write(t, secret, actions)
	for name, tc := range map[string]struct {
		plant func(p string)
		why   string
	}{
		"symlink":   {func(p string) { _ = os.Symlink(secret, p) }, domain.SkipSymlink},
		"hardlink":  {func(p string) { _ = os.Link(secret, p) }, domain.SkipHardlink},
		"fifo":      {func(p string) { _ = syscall.Mkfifo(p, 0o600) }, domain.SkipSpecial},
		"too large": {func(p string) { write(t, p, actions+strings.Repeat(" ", domain.MaxTrackerActionsBytes)) }, domain.SkipTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dst := filepath.Join(t.TempDir(), domain.CollectedDir)
			if err := os.Mkdir(dst, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.plant(filepath.Join(dst, domain.CollectedTrackerActions))
			if raw, why := ReadTrackerActions(dst); raw != nil || why != tc.why {
				t.Fatalf("read %q (%q), want %q", raw, why, tc.why)
			}
		})
	}
	link := filepath.Join(t.TempDir(), "collected")
	dst := filepath.Join(t.TempDir(), domain.CollectedDir)
	if err := os.Mkdir(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dst, domain.CollectedTrackerActions), actions)
	if err := os.Symlink(dst, link); err != nil {
		t.Fatal(err)
	}
	if raw, why := ReadTrackerActions(link); raw != nil || why == "" {
		t.Fatalf("collected dir replaced by a link: %q %q", raw, why)
	}
}

// KIN-478 review: an outbox over the entry limit does not hide the tracker actions file (the listing is cut before it
// is sorted): the file is looked up by its name.
func TestCollectFindsTheTrackerActionsFileInACrowdedOutbox(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	for i := range 20 {
		write(t, filepath.Join(src, "f"+strings.Repeat("x", i)+".md"), "x")
	}
	write(t, filepath.Join(src, domain.TrackerActionsFile), actions)
	lim := domain.DefaultOutputLimits()
	lim.Entries = 3
	_, dst := collect(t, src, lim)
	if raw, why := ReadTrackerActions(dst); why != "" || string(raw) != actions {
		t.Fatalf("read %q (%s)", raw, why)
	}
}
