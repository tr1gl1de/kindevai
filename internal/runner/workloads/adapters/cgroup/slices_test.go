package cgroup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

type recorder struct {
	calls [][]string
	fail  map[string]error // by verb
}

func (r *recorder) run(_ context.Context, args ...string) error {
	r.calls = append(r.calls, args)
	return r.fail[args[0]]
}

func TestSystemdSliceSetsPropertiesThenStarts(t *testing.T) {
	t.Parallel()
	rec := &recorder{}
	s := &Systemd{Systemctl: rec.run, Root: "/sys/fs/cgroup"}
	res := domain.Resources{CPUMillis: 1500, MemoryBytes: 1 << 30, SwapBytes: 0, CPUWeight: 200}
	if err := s.Apply(t.Context(), "r1", res); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		append([]string{"set-property", "--runtime", "--", "kindevai-ghr-r1.slice"}, res.SystemdProperties()...),
		{"start", "--", "kindevai-ghr-r1.slice"},
	}
	if !equal(rec.calls, want) {
		t.Fatalf("calls = %v", rec.calls)
	}
	if s.Parent("r1") != "kindevai-ghr-r1.slice" ||
		s.Dir("r1") != "/sys/fs/cgroup/kindevai.slice/kindevai-ghr.slice/kindevai-ghr-r1.slice" {
		t.Fatalf("parent/dir %q %q", s.Parent("r1"), s.Dir("r1"))
	}
	rec.calls = nil
	if err := s.Remove(t.Context(), "r1"); err != nil {
		t.Fatal(err)
	}
	if !equal(rec.calls, [][]string{{"stop", "--", "kindevai-ghr-r1.slice"}, {"revert", "--", "kindevai-ghr-r1.slice"}}) {
		t.Fatalf("remove calls = %v", rec.calls)
	}
	rec.calls = nil
	if err := s.Budget(t.Context(), 4000, 0); err != nil {
		t.Fatal(err)
	}
	if !equal(rec.calls, [][]string{append([]string{"set-property", "--runtime", "--", "kindevai-ghr.slice"}, domain.BudgetProperties(4000, 0)...)}) {
		t.Fatalf("budget calls = %v", rec.calls)
	}
}

func TestSystemdRefusesBadInput(t *testing.T) {
	t.Parallel()
	rec := &recorder{fail: map[string]error{"set-property": errors.New("Access denied")}}
	s := &Systemd{Systemctl: rec.run, Root: "/sys/fs/cgroup"}
	ok := domain.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30}
	if err := s.Apply(t.Context(), "R-1", ok); !errors.Is(err, domain.ErrInvalidSpec) {
		t.Fatalf("bad id: %v", err)
	}
	if err := s.Apply(t.Context(), "r1", domain.Resources{}); !errors.Is(err, domain.ErrInvalidSpec) {
		t.Fatalf("bad resources: %v", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("systemctl called for invalid input: %v", rec.calls)
	}
	if err := s.Apply(t.Context(), "r1", ok); err == nil || !strings.Contains(err.Error(), "Access denied") {
		t.Fatalf("systemctl failure: %v", err)
	}
	if len(rec.calls) != 1 {
		t.Fatalf("started after a failed set-property: %v", rec.calls)
	}
}

func TestCgroupfsWritesLimitsUnderKindevai(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cgroup.subtree_control"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	c := &Cgroupfs{Root: root, FS: tempFS{}}
	res := domain.Resources{CPUMillis: 500, MemoryBytes: 1 << 30, SwapBytes: 1 << 20, CPUWeight: 10}
	if err := c.Apply(t.Context(), "r1", res); err != nil {
		t.Fatal(err)
	}
	if c.Parent("r1") != "/kindevai/ghr-r1" || c.Dir("r1") != filepath.Join(root, "kindevai/ghr-r1") {
		t.Fatalf("parent/dir %q %q", c.Parent("r1"), c.Dir("r1"))
	}
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for f, v := range res.CgroupfsFiles() {
		if got := read("kindevai/ghr-r1/" + f); got != v {
			t.Errorf("%s = %q, want %q", f, got, v)
		}
	}
	for _, d := range []string{"", "kindevai/", "kindevai/ghr-r1/"} {
		if got := read(d + "cgroup.subtree_control"); got != "+cpu +memory" {
			t.Errorf("%scgroup.subtree_control = %q", d, got)
		}
	}
	if err := c.Remove(t.Context(), "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Dir("r1")); !os.IsNotExist(err) {
		t.Fatalf("cgroup left behind: %v", err)
	}
	if err := c.Remove(t.Context(), "r1"); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

// cgroupFS refuses limit files until cpu and memory are enabled in the parent, like cgroupfs.
type cgroupFS struct {
	tempFS
	root string
}

func (f cgroupFS) WriteFile(p, data string) error {
	if base := filepath.Base(p); base == "cpu.max" || base == "memory.max" {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(p)), "cgroup.subtree_control"))
		if err != nil || string(b) != controllers {
			return os.ErrNotExist
		}
	}
	return f.tempFS.WriteFile(p, data)
}

func TestCgroupfsBudgetBeforeAnyRunner(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	c := &Cgroupfs{Root: root, FS: cgroupFS{root: root}}
	if err := c.Budget(t.Context(), 4000, 8<<30); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "kindevai", "cpu.max"))
	if err != nil || string(b) != "400000 100000" {
		t.Fatalf("cpu.max = %q %v", b, err)
	}
}

func TestNewPicksTheManagerOrFailsClosed(t *testing.T) {
	t.Parallel()
	run := (&recorder{}).run
	if m, err := New(domain.HostCgroup{Driver: "systemd", Version: "2"}, run); err != nil || m.Parent("a") != "kindevai-ghr-a.slice" {
		t.Fatalf("systemd v2: %v", err)
	}
	if m, err := New(domain.HostCgroup{Driver: "systemd", Version: "1"}, run); err != nil || m.Parent("a") != "kindevai-ghr-a.slice" {
		t.Fatalf("systemd v1: %v", err)
	}
	if m, err := New(domain.HostCgroup{Driver: "cgroupfs", Version: "2"}, run); err != nil || m.Parent("a") != "/kindevai/ghr-a" {
		t.Fatalf("cgroupfs v2: %v", err)
	}
	for _, h := range []domain.HostCgroup{{Driver: "cgroupfs", Version: "1"}, {Driver: "none", Version: "2"}, {}} {
		if _, err := New(h, run); !errors.Is(err, domain.ErrCgroupUnsupported) {
			t.Fatalf("%+v: %v", h, err)
		}
	}
}

func equal(a, b [][]string) bool {
	return slices.EqualFunc(a, b, func(x, y []string) bool { return slices.Equal(x, y) })
}

// tempFS: a temp dir is not cgroupfs, whose rmdir succeeds with the interface files in place.
type tempFS struct{ OSFS }

func (tempFS) Rmdir(p string) error { return os.RemoveAll(p) }

func TestSystemdRemoveMarksAFailedRevert(t *testing.T) {
	t.Parallel()
	denied := errors.New("access denied")
	s := &Systemd{Systemctl: (&recorder{fail: map[string]error{"revert": denied}}).run}
	if err := s.Remove(t.Context(), "r1"); !errors.Is(err, ErrRevert) || !errors.Is(err, denied) {
		t.Fatalf("err = %v", err)
	}
	s = &Systemd{Systemctl: (&recorder{fail: map[string]error{"stop": denied}}).run}
	if err := s.Remove(t.Context(), "r1"); err == nil || errors.Is(err, ErrRevert) {
		t.Fatalf("a failed stop must not look like a failed revert: %v", err)
	}
}
