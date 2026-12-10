// Package domain is the runner's host metrics (KIN-209, KB KIN-A-30 §9.1, KIN-A-31 §3.6): parsers of the Linux
// /proc and cgroup v2 files and the rates computed between two readings. A source the node lacks (no PSI, cgroup
// v1, no /proc on macOS) stays nil: unknown, never 0. Pure: the files are read by adapters/procfs.
package domain

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// MaxNameLen bounds device, interface and mount names (protocol.MaxMetricNameLen); longer ones are skipped.
const MaxNameLen = 64

// MaxBytes bounds every size (protocol.MaxResourceBytes, 1 PiB): a larger one is left out as unknown.
const MaxBytes = 1 << 50

// Limits on the entries of one sample (protocol.MaxMetricsFilesystems, MaxMetricsDevices); the rest is dropped.
const (
	MaxFilesystems = 8
	MaxDevices     = 16
)

// CPUTimes are the node's cumulative CPU jiffies from /proc/stat: all states, and idle + iowait.
type CPUTimes struct{ Total, Idle uint64 }

// Memory is /proc/meminfo in bytes.
type Memory struct{ Total, Available, SwapTotal, SwapFree int64 }

// PSI is one resource's pressure averages (percent); Full is 0 where the kernel has no "full" line (CPU < 5.13).
type PSI struct{ SomeAvg10, SomeAvg60, FullAvg10, FullAvg60 float64 }

// Pressure is Linux PSI; a nil resource is unknown (no /proc/pressure, or PSI disabled with psi=0).
type Pressure struct{ CPU, Memory, IO *PSI }

// Filesystem is one mounted local filesystem's size and the space an unprivileged process can still write.
type Filesystem struct {
	Mount            string
	Total, Available int64
}

// Counter is a device's cumulative byte counters: read/write for a disk, receive/transmit for an interface.
type Counter struct {
	Name string
	A, B uint64
}

// Cgroup is a cgroup v2 group's cumulative CPU time (cpu.stat usage_usec) and current memory (memory.current).
type Cgroup struct {
	UsageUsec   uint64
	MemoryBytes int64
}

// Hardware is the node's static description, read rarely and cached.
type Hardware struct {
	CPUModel       string
	Cores, Threads int
	MemoryBytes    int64
	Kernel         string
	CgroupV2       bool
}

// Raw is one reading of the node's counters at At; nil (or a nil slice) is a source that is unknown.
type Raw struct {
	At          time.Time
	CPU         *CPUTimes
	Cores       int // online logical CPUs; 0: unknown
	Memory      *Memory
	Pressure    *Pressure
	Filesystems []Filesystem
	Disks, Net  []Counter
	// Workloads is the managed CI workloads' slice (kindevai-ghr.slice), AI the runner's own service cgroup with
	// its AI sessions.
	Workloads, AI *Cgroup
}

// Rate is a device's throughput in bytes per second (A read/receive, B write/transmit).
type Rate struct {
	Name string
	A, B int64
}

// Slice is a cgroup's CPU use as a percent of the whole node, and its memory.
type Slice struct {
	CPUPercent  float64
	MemoryBytes int64
}

// Sample is the node's metrics over Interval, ending at At.
type Sample struct {
	At          time.Time
	Interval    time.Duration
	CPUPercent  *float64
	Cores       int
	Memory      *Memory
	Pressure    *Pressure
	Filesystems []Filesystem
	Disks, Net  []Rate
	Workloads   *Slice
	AI          *Slice
}

// Compute turns two readings into a sample: rates over the time between them, levels (memory, pressure, space) from
// cur. A counter that went backwards (a reset or a replaced device) or a device missing from prev has no rate in this
// sample; a source missing from either reading stays unknown.
func Compute(prev, cur Raw) Sample {
	s := Sample{At: cur.At, Interval: cur.At.Sub(prev.At), Cores: cur.Cores, Memory: cur.Memory, Pressure: cur.Pressure,
		Filesystems: cur.Filesystems}
	sec := s.Interval.Seconds()
	if sec <= 0 {
		return s
	}
	if p, c := prev.CPU, cur.CPU; p != nil && c != nil && c.Total > p.Total && c.Idle >= p.Idle {
		busy := 100 * (1 - float64(c.Idle-p.Idle)/float64(c.Total-p.Total))
		v := clampPercent(busy)
		s.CPUPercent = &v
	}
	s.Disks = rates(prev.Disks, cur.Disks, sec)
	s.Net = rates(prev.Net, cur.Net, sec)
	s.Workloads = slice(prev.Workloads, cur.Workloads, cur.Cores, sec)
	s.AI = slice(prev.AI, cur.AI, cur.Cores, sec)
	return s
}

func rates(prev, cur []Counter, sec float64) []Rate {
	if prev == nil || cur == nil {
		return nil
	}
	out := []Rate{}
	for _, c := range cur {
		i := slices.IndexFunc(prev, func(p Counter) bool { return p.Name == c.Name })
		if i < 0 || c.A < prev[i].A || c.B < prev[i].B {
			continue
		}
		out = append(out, Rate{c.Name, int64(float64(c.A-prev[i].A) / sec), int64(float64(c.B-prev[i].B) / sec)})
	}
	return out
}

func slice(prev, cur *Cgroup, cores int, sec float64) *Slice {
	if prev == nil || cur == nil || cores <= 0 || cur.UsageUsec < prev.UsageUsec {
		return nil
	}
	pct := 100 * float64(cur.UsageUsec-prev.UsageUsec) / (sec * 1e6 * float64(cores))
	return &Slice{CPUPercent: clampPercent(pct), MemoryBytes: cur.MemoryBytes}
}

func clampPercent(v float64) float64 { return min(max(v, 0), 100) }

// validName: a name fits on the wire (protocol metricName) — non-empty, short, no control characters.
func validName(v string) bool {
	return v != "" && len(v) <= MaxNameLen && strings.IndexFunc(v, unicode.IsControl) < 0
}
