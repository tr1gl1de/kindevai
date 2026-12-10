package statefile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
)

func TestSaveLoadRoundTripOwnerOnly(t *testing.T) {
	t.Parallel()
	f := File{Path: filepath.Join(t.TempDir(), "workloads", "state.json")}
	if _, ok, err := f.Load(); ok || err != nil {
		t.Fatalf("empty: %v %v", ok, err)
	}
	st := app.State{Version: app.StateVersion, Spec: &protocol.WorkloadsApply{Generation: 4},
		Runners: map[string]*app.Runner{"r1": {Actual: "idle", GitHubRunnerID: 9}}}
	if err := f.Save(st); err != nil {
		t.Fatal(err)
	}
	got, ok, err := f.Load()
	if err != nil || !ok || got.Spec.Generation != 4 || got.Runners["r1"].GitHubRunnerID != 9 {
		t.Fatalf("load = %+v %v %v", got, ok, err)
	}
	fi, err := os.Stat(f.Path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode(), err)
	}
	di, _ := os.Stat(filepath.Dir(f.Path))
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", di.Mode())
	}
	if m, _ := filepath.Glob(f.Path + ".tmp*"); len(m) != 0 {
		t.Fatalf("temp files left: %v", m)
	}
}

func TestCorruptFileIsMovedAside(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	f := File{Path: filepath.Join(dir, "state.json")}
	if err := os.WriteFile(f.Path, []byte("{nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := f.Load(); ok || err != nil {
		t.Fatalf("corrupt: %v %v", ok, err)
	}
	if _, err := os.Stat(f.Path + ".corrupt"); err != nil {
		t.Fatal("corrupt file not kept aside")
	}
}
