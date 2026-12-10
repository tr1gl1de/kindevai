// Package procfs reads the runner's host metrics from Linux /proc, /sys/fs/cgroup (v2) and statfs (KIN-209). Every
// file is optional: one that is missing or unreadable leaves its metric unknown and never fails the reading.
package procfs

import (
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
)

// WorkloadsCgroup is the systemd slice of managed CI workloads (kindevai-ghr.slice, KB KIN-A-31 §3.6) under the
// cgroup v2 root: systemd nests a dashed slice name under its prefix.
const WorkloadsCgroup = "kindevai.slice/kindevai-ghr.slice"

// maxFileBytes bounds a /proc file read (cpuinfo on a large host is the biggest, ~1 KiB per thread).
const maxFileBytes = 1 << 20

// Reader implements the collector's source. FS is rooted at "/" (fixtures in tests); Statfs measures a mount point.
type Reader struct {
	FS     fs.FS
	Statfs func(path string) (diskusage.Usage, error)
	Now    func() time.Time
	// Workloads is the workloads' cgroup path relative to the cgroup root; empty: WorkloadsCgroup.
	Workloads string
}

// New reads this machine.
func New() *Reader { return &Reader{FS: os.DirFS("/"), Statfs: diskusage.Stat, Now: time.Now} }

func (r *Reader) read(name string) ([]byte, bool) {
	f, err := r.FS.Open(name)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	// /proc/pressure/* exists but fails to read with EOPNOTSUPP when PSI is disabled (psi=0): unknown.
	b, err := io.ReadAll(io.LimitReader(f, maxFileBytes))
	return b, err == nil && len(b) > 0
}

// Read takes one reading of the node's counters.
func (r *Reader) Read() domain.Raw {
	raw := domain.Raw{At: r.Now()}
	if b, ok := r.read("proc/stat"); ok {
		if t, cores, err := domain.ParseStat(b); err == nil {
			raw.CPU, raw.Cores = &t, cores
		}
	}
	if b, ok := r.read("proc/meminfo"); ok {
		if m, ok := domain.ParseMeminfo(b); ok {
			raw.Memory = &m
		}
	}
	raw.Pressure = r.pressure()
	if b, ok := r.read("proc/self/mounts"); ok {
		raw.Filesystems = r.filesystems(domain.ParseMounts(b))
	}
	if b, ok := r.read("proc/diskstats"); ok {
		raw.Disks = domain.ParseDiskstats(b)
	}
	if b, ok := r.read("proc/net/dev"); ok {
		raw.Net = domain.ParseNetDev(b)
	}
	if r.cgroupV2() {
		w := r.Workloads
		if w == "" {
			w = WorkloadsCgroup
		}
		raw.Workloads = r.cgroup(w)
		if b, ok := r.read("proc/self/cgroup"); ok {
			if p := aiCgroup(b); p != "" {
				raw.AI = r.cgroup(p)
			}
		}
	}
	return raw
}

func (r *Reader) pressure() *domain.Pressure {
	one := func(res string) *domain.PSI {
		b, ok := r.read("proc/pressure/" + res)
		if !ok {
			return nil
		}
		p, ok := domain.ParsePSI(b)
		if !ok {
			return nil
		}
		return &p
	}
	p := domain.Pressure{CPU: one("cpu"), Memory: one("memory"), IO: one("io")}
	if p.CPU == nil && p.Memory == nil && p.IO == nil {
		return nil
	}
	return &p
}

func (r *Reader) filesystems(mounts []string) []domain.Filesystem {
	if len(mounts) == 0 {
		return nil
	}
	out := make([]domain.Filesystem, 0, len(mounts))
	for _, m := range mounts {
		u, err := r.Statfs(m)
		if err != nil || u.TotalBytes <= 0 || u.TotalBytes > domain.MaxBytes || u.AvailableBytes < 0 ||
			u.AvailableBytes > u.TotalBytes {
			continue
		}
		out = append(out, domain.Filesystem{Mount: m, Total: u.TotalBytes, Available: u.AvailableBytes})
	}
	return out
}

func (r *Reader) cgroupV2() bool {
	_, err := fs.Stat(r.FS, "sys/fs/cgroup/cgroup.controllers")
	return err == nil
}

// cgroup reads a cgroup v2 group (relative path); nil when it does not exist (no CI workloads yet).
func (r *Reader) cgroup(rel string) *domain.Cgroup {
	dir := path.Join("sys/fs/cgroup", rel)
	b, ok := r.read(dir + "/cpu.stat")
	if !ok {
		return nil
	}
	usec, ok := domain.ParseCPUStat(b)
	if !ok {
		return nil
	}
	b, ok = r.read(dir + "/memory.current")
	if !ok {
		return nil
	}
	mem, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil || mem < 0 || mem > domain.MaxBytes {
		return nil
	}
	return &domain.Cgroup{UsageUsec: usec, MemoryBytes: mem}
}

// aiCgroup is the runner's own cgroup when it is a service of its own (systemd unit): it then holds exactly the
// runner and its AI sessions. In a login session or at the root it holds other processes too: unknown ("").
func aiCgroup(self []byte) string {
	p, ok := domain.ParseSelfCgroup(self)
	if !ok || !strings.HasSuffix(p, ".service") || strings.Contains(p, "..") {
		return ""
	}
	return strings.TrimPrefix(p, "/")
}

// Hardware describes the node (read rarely; the collector caches it).
func (r *Reader) Hardware() domain.Hardware {
	var hw domain.Hardware
	if b, ok := r.read("proc/cpuinfo"); ok {
		hw.CPUModel, hw.Cores, hw.Threads = domain.ParseCPUInfo(b)
	}
	if b, ok := r.read("proc/meminfo"); ok {
		if m, ok := domain.ParseMeminfo(b); ok {
			hw.MemoryBytes = m.Total
		}
	}
	if b, ok := r.read("proc/sys/kernel/osrelease"); ok {
		hw.Kernel = strings.TrimSpace(string(b))
	}
	hw.CgroupV2 = r.cgroupV2()
	return hw
}
