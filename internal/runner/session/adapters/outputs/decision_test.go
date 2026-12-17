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

const decision = `{"version":1,"kind":"confirm","question":"Drop the old table?"}`

// KIN-480: the decision request file is taken out of the artifacts into the collected directory (next to the tracker
// actions file), where the runner reads it back; it is never uploaded as a file for the user.
func TestCollectTakesTheDecisionRequestApart(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	write(t, filepath.Join(src, "report.md"), "# Report")
	write(t, filepath.Join(src, domain.DecisionRequestFile), decision)
	write(t, filepath.Join(src, domain.TrackerActionsFile), actions)
	c, dst := collect(t, src, domain.DefaultOutputLimits())
	if len(c.Files) != 1 || c.Files[0].Name != "report.md" || len(c.Skipped) != 0 {
		t.Fatalf("collected %+v", c)
	}
	if raw, why := ReadDecisionRequest(dst); why != "" || string(raw) != decision {
		t.Fatalf("read %q (%s)", raw, why)
	}
	if raw, why := ReadTrackerActions(dst); why != "" || string(raw) != actions {
		t.Fatalf("tracker actions %q (%s)", raw, why)
	}
	if raw, why := ReadDecisionRequest(filepath.Join(t.TempDir(), "none")); raw != nil || why != "" {
		t.Fatalf("no collected dir: %q %q", raw, why)
	}
}

// KIN-480: only a regular, single-link file of at most 8 KiB inside the outbox is read; a link, a hardlink, a FIFO or a
// bigger file is skipped with its reason, never followed.
func TestCollectRefusesABadDecisionRequest(t *testing.T) {
	t.Parallel()
	secret := filepath.Join(t.TempDir(), "runner.key")
	write(t, secret, decision)
	for name, tc := range map[string]struct {
		plant func(p string)
		why   string
	}{
		"symlink":   {func(p string) { _ = os.Symlink(secret, p) }, domain.SkipSymlink},
		"hardlink":  {func(p string) { _ = os.Link(secret, p) }, domain.SkipHardlink},
		"fifo":      {func(p string) { _ = syscall.Mkfifo(p, 0o600) }, domain.SkipSpecial},
		"too large": {func(p string) { write(t, p, decision+strings.Repeat(" ", domain.MaxDecisionBytes)) }, domain.SkipTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			src := t.TempDir()
			tc.plant(filepath.Join(src, domain.DecisionRequestFile))
			c, dst := collect(t, src, domain.DefaultOutputLimits())
			if r := reasons(c); len(c.Files) != 0 || r[domain.DecisionRequestFile] != tc.why {
				t.Fatalf("collected %+v, reasons %v", c.Files, r)
			}
			if raw, _ := ReadDecisionRequest(dst); raw != nil {
				t.Fatalf("read %q", raw)
			}
			// The collected directory is distrusted the same way.
			if err := os.Remove(filepath.Join(dst, domain.CollectedDecisionRequest)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			tc.plant(filepath.Join(dst, domain.CollectedDecisionRequest))
			if raw, why := ReadDecisionRequest(dst); raw != nil || why != tc.why {
				t.Fatalf("collected copy read %q (%q), want %q", raw, why, tc.why)
			}
		})
	}
}
