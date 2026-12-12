// Package cgroup puts each managed GitHub runner into its own slice with real limits (KB KIN-A-31 §3.4):
// kindevai.slice/kindevai-ghr.slice/kindevai-ghr-<id>.slice with the systemd cgroup driver, /kindevai/ghr-<id> with
// cgroupfs. The agent sets --cgroup-parent of every container it creates for the runner (the runner, its dind
// sidecar), so everything the job starts is a descendant and the slice's cpu.max / memory.max / memory.swap.max /
// cpu.weight cap their sum.
//
// Neither manager touches the Docker daemon or its configuration. The systemd manager asks systemd itself
// (`systemctl set-property --runtime`, `start`, `stop`, `revert`): runtime drop-ins under /run/systemd/system.control
// that vanish on reboot; the agent needs root or a polkit rule allowing manage-units on kindevai*.slice. The cgroupfs
// manager writes /sys/fs/cgroup/kindevai (cgroup v2 only; root or a delegated subtree).
package cgroup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// ErrRevert: the slice stopped, but its runtime drop-ins stay until a reboot (`systemctl revert` needs
// manage-unit-files, which the polkit rule of a non-root agent does not grant). The caller may go on.
var ErrRevert = errors.New("slice stopped; its runtime properties were not reverted")

// Manager manages runner slices.
type Manager interface {
	// Parent is the --cgroup-parent for the runner's containers.
	Parent(id string) string
	// Dir is the runner's cgroup directory on this host.
	Dir(id string) string
	// Apply creates the slice if needed and sets its limits (also on a running slice).
	Apply(ctx context.Context, id string, r domain.Resources) error
	// Budget limits the parent of all runners (0: unlimited).
	Budget(ctx context.Context, cpuMillis, memoryBytes int64) error
	// Remove drops the slice and its limits; call it after the runner's containers are gone.
	Remove(ctx context.Context, id string) error
}

// Systemctl runs systemctl with args (no shell).
type Systemctl func(ctx context.Context, args ...string) error

// ExecSystemctl runs the command prefix (e.g. ["systemctl"]) with args and returns its stderr in the error.
func ExecSystemctl(prefix ...string) Systemctl {
	return func(ctx context.Context, args ...string) error {
		// G204: the prefix is the agent's own constant; args are validated unit names and rendered properties.
		cmd := exec.CommandContext(ctx, prefix[0], append(prefix[1:len(prefix):len(prefix)], args...)...) //nolint:gosec // see above
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("systemctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out[:min(len(out), 512)])))
		}
		return nil
	}
}

// DefaultRoot is the cgroup v2 mount.
const DefaultRoot = "/sys/fs/cgroup"

// New picks the manager for the Docker daemon's cgroup driver; cgroupfs on cgroup v1 and unknown drivers fail closed.
func New(h domain.HostCgroup, systemctl Systemctl) (Manager, error) {
	switch {
	case h.Driver == domain.CgroupDriverSystemd && (h.Version == "1" || h.Version == "2"):
		return &Systemd{Systemctl: systemctl, Root: DefaultRoot}, nil
	case h.Driver == domain.CgroupDriverCgroupfs && h.Version == "2":
		return &Cgroupfs{Root: DefaultRoot, FS: OSFS{}}, nil
	}
	return nil, fmt.Errorf("%w: driver %q, cgroup v%s", domain.ErrCgroupUnsupported, h.Driver, h.Version)
}

// Systemd manages runner slices through systemd.
type Systemd struct {
	Systemctl Systemctl
	Root      string // the cgroup v2 mount, for Dir
}

// Parent implements Manager.
func (s *Systemd) Parent(id string) string { return domain.SliceUnit(id) }

// Dir implements Manager (cgroup v2 layout).
func (s *Systemd) Dir(id string) string { return filepath.Join(s.Root, domain.SliceCgroupPath(id)) }

// Apply implements Manager.
func (s *Systemd) Apply(ctx context.Context, id string, r domain.Resources) error {
	if !domain.ValidRunnerID(id) {
		return fmt.Errorf("%w: runner id", domain.ErrInvalidSpec)
	}
	if err := r.Validate(); err != nil {
		return err
	}
	unit := domain.SliceUnit(id)
	if err := s.Systemctl(ctx, append([]string{"set-property", "--runtime", "--", unit}, r.SystemdProperties()...)...); err != nil {
		return fmt.Errorf("limiting %s: %w", unit, err)
	}
	if err := s.Systemctl(ctx, "start", "--", unit); err != nil {
		return fmt.Errorf("starting %s: %w", unit, err)
	}
	return nil
}

// Budget implements Manager.
func (s *Systemd) Budget(ctx context.Context, cpuMillis, memoryBytes int64) error {
	if cpuMillis < 0 || cpuMillis > domain.MaxCPUMillis || memoryBytes < 0 || memoryBytes > domain.MaxBytes {
		return fmt.Errorf("%w: budget", domain.ErrInvalidSpec)
	}
	args := append([]string{"set-property", "--runtime", "--", domain.BudgetSlice}, domain.BudgetProperties(cpuMillis, memoryBytes)...)
	if err := s.Systemctl(ctx, args...); err != nil {
		return fmt.Errorf("limiting %s: %w", domain.BudgetSlice, err)
	}
	return nil
}

// Remove implements Manager: stop (a no-op for an inactive slice) and drop the runtime drop-ins.
func (s *Systemd) Remove(ctx context.Context, id string) error {
	if !domain.ValidRunnerID(id) {
		return fmt.Errorf("%w: runner id", domain.ErrInvalidSpec)
	}
	unit := domain.SliceUnit(id)
	if err := s.Systemctl(ctx, "stop", "--", unit); err != nil {
		return fmt.Errorf("stopping %s: %w", unit, err)
	}
	if err := s.Systemctl(ctx, "revert", "--", unit); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrRevert, unit, err)
	}
	return nil
}

// FS is the file access of the cgroupfs manager.
type FS interface {
	MkdirAll(path string) error
	WriteFile(path, data string) error
	Rmdir(path string) error
}

// OSFS is FS on the real file system.
type OSFS struct{}

// MkdirAll implements FS.
func (OSFS) MkdirAll(p string) error { return os.MkdirAll(p, 0o750) }

// WriteFile implements FS (cgroup files exist; a plain write, no truncation semantics needed).
func (OSFS) WriteFile(p, data string) error { return os.WriteFile(p, []byte(data), 0o600) }

// Rmdir implements FS: a missing directory is not an error.
func (OSFS) Rmdir(p string) error {
	if err := syscall.Rmdir(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &os.PathError{Op: "rmdir", Path: p, Err: err}
	}
	return nil
}

// Cgroupfs manages runner cgroups directly (Docker's cgroupfs driver, cgroup v2).
type Cgroupfs struct {
	Root string
	FS   FS
}

// Parent implements Manager.
func (c *Cgroupfs) Parent(id string) string { return domain.CgroupfsParent(id) }

// Dir implements Manager.
func (c *Cgroupfs) Dir(id string) string { return filepath.Join(c.Root, domain.CgroupfsParent(id)) }

const controllers = "+cpu +memory"

// Apply implements Manager.
func (c *Cgroupfs) Apply(_ context.Context, id string, r domain.Resources) error {
	if !domain.ValidRunnerID(id) {
		return fmt.Errorf("%w: runner id", domain.ErrInvalidSpec)
	}
	if err := r.Validate(); err != nil {
		return err
	}
	base, dir := filepath.Join(c.Root, "kindevai"), c.Dir(id)
	steps := []func() error{
		func() error { return c.FS.WriteFile(filepath.Join(c.Root, "cgroup.subtree_control"), controllers) },
		func() error { return c.FS.MkdirAll(dir) },
		func() error { return c.FS.WriteFile(filepath.Join(base, "cgroup.subtree_control"), controllers) },
	}
	files := r.CgroupfsFiles()
	for _, f := range []string{"cpu.max", "cpu.weight", "memory.max", "memory.swap.max"} {
		steps = append(steps, func() error { return c.FS.WriteFile(filepath.Join(dir, f), files[f]) })
	}
	steps = append(steps, func() error { return c.FS.WriteFile(filepath.Join(dir, "cgroup.subtree_control"), controllers) })
	for _, step := range steps {
		if err := step(); err != nil {
			return fmt.Errorf("limiting cgroup %s: %w", dir, err)
		}
	}
	return nil
}

// Budget implements Manager: limits /kindevai.
func (c *Cgroupfs) Budget(_ context.Context, cpuMillis, memoryBytes int64) error {
	if cpuMillis < 0 || cpuMillis > domain.MaxCPUMillis || memoryBytes < 0 || memoryBytes > domain.MaxBytes {
		return fmt.Errorf("%w: budget", domain.ErrInvalidSpec)
	}
	base := filepath.Join(c.Root, "kindevai")
	if err := c.FS.WriteFile(filepath.Join(c.Root, "cgroup.subtree_control"), controllers); err != nil {
		return fmt.Errorf("enabling controllers: %w", err)
	}
	if err := c.FS.MkdirAll(base); err != nil {
		return err
	}
	cpu, mem := "max 100000", "max"
	if cpuMillis > 0 {
		cpu = fmt.Sprintf("%d 100000", cpuMillis*100)
	}
	if memoryBytes > 0 {
		mem = fmt.Sprint(memoryBytes)
	}
	for _, w := range [][2]string{{"cpu.max", cpu}, {"memory.max", mem}} {
		if err := c.FS.WriteFile(filepath.Join(base, w[0]), w[1]); err != nil {
			return fmt.Errorf("limiting cgroup %s: %w", base, err)
		}
	}
	return nil
}

// Remove implements Manager (rmdir fails while processes remain, which is the point).
func (c *Cgroupfs) Remove(_ context.Context, id string) error {
	if !domain.ValidRunnerID(id) {
		return fmt.Errorf("%w: runner id", domain.ErrInvalidSpec)
	}
	return c.FS.Rmdir(c.Dir(id))
}
