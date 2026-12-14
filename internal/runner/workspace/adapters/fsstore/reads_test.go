package fsstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// KIN-329: the copies of a running attempt survive the sweep; those a crash left behind, sealed or not, go.
func TestSweepRemovesOnlyAbandonedReads(t *testing.T) {
	t.Parallel()
	s := Store{DataDir: t.TempDir()}
	if err := s.SweepReads(); err != nil {
		t.Fatalf("nothing to sweep: %v", err)
	}
	paths := map[string]string{}
	for _, step := range []string{"live", "dead-step"} {
		p, err := s.ReadsPath(step, 2)
		if err != nil {
			t.Fatal(err)
		}
		mkfile(t, filepath.Join(p, "acme", "lib", "f"), 1)
		if err := s.SealReads(step, 2); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o500 {
			t.Fatalf("not sealed: %v %v", fi, err)
		}
		paths[step] = p
	}
	stray := filepath.Join(s.reads(), "stray")
	mkfile(t, filepath.Join(stray, "f"), 1)
	if err := s.SaveMeta(app.Meta{Step: "live", Fence: 2}); err != nil {
		t.Fatal(err)
	}
	if err := s.SweepReads(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(paths["live"], "acme", "lib", "f")); err != nil {
		t.Errorf("the running attempt lost its copies: %v", err)
	}
	for _, p := range []string{paths["dead-step"], stray} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is left", p)
		}
	}
	if err := s.RemoveReads("live", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadsPath("../x", 1); err == nil {
		t.Error("a step that leaves the directory")
	}
}
