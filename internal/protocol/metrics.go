package protocol

import "strings"

// Node metrics (KIN-208 contract, collector KIN-209, KB KIN-A-31 §3.6). The runner samples every check interval
// and sends runner.metrics (fire-and-forget) about every MetricsIntervalSeconds, only when runner.authorized granted
// GrantMetrics. A source the node lacks (no PSI, no /proc entry) is nil: "unknown", never 0. The Control Plane stamps
// the time; AgeSeconds is how long before sending the sample was taken.
const TypeMetrics = "runner.metrics" // runner → server: Metrics

// MetricsIntervalSeconds is how often a runner sends runner.metrics.
const MetricsIntervalSeconds = 60

// Bounds of runner.metrics.
const (
	MaxMetricsFilesystems = 8
	MaxMetricsDevices     = 16 // disks and network interfaces, each
	MaxMetricNameLen      = 64
)

// Metrics is the payload of runner.metrics.
type Metrics struct {
	IntervalSec int               `json:"intervalSec"` // the sampling interval
	AgeSeconds  int64             `json:"ageSeconds"`
	CPU         *CPUMetrics       `json:"cpu,omitempty"`
	Memory      *MemoryMetrics    `json:"memory,omitempty"`
	Pressure    *PressureMetrics  `json:"pressure,omitempty"` // nil: no PSI on this kernel
	Filesystems []FilesystemUsage `json:"filesystems,omitempty"`
	Disks       []DiskIO          `json:"disks,omitempty"`
	Network     []NetIO           `json:"network,omitempty"`
	Workloads   *UsageSlice       `json:"workloads,omitempty"` // managed CI workloads (kindevai-ghr.slice)
	AI          *UsageSlice       `json:"ai,omitempty"`        // the runner's AI sessions
	Hardware    *Hardware         `json:"hardware,omitempty"`  // on the first sample of a link and when it changed
}

// CPUMetrics: whole-node CPU use over the interval (/proc/stat), 0..100.
type CPUMetrics struct {
	UsagePercent float64 `json:"usagePercent"`
	Cores        int     `json:"cores"` // online logical CPUs
}

// MemoryMetrics from /proc/meminfo (MemTotal, MemAvailable, SwapTotal, SwapTotal-SwapFree).
type MemoryMetrics struct {
	TotalBytes     int64 `json:"totalBytes"`
	AvailableBytes int64 `json:"availableBytes"`
	SwapTotalBytes int64 `json:"swapTotalBytes"`
	SwapUsedBytes  int64 `json:"swapUsedBytes"`
}

// PressureMetrics is Linux PSI (/proc/pressure/*); a nil resource is unknown. CPU "full" is 0 on older kernels.
type PressureMetrics struct {
	CPU    *PSI `json:"cpu,omitempty"`
	Memory *PSI `json:"memory,omitempty"`
	IO     *PSI `json:"io,omitempty"`
}

// PSI is one resource's pressure averages, percent 0..100.
type PSI struct {
	SomeAvg10 float64 `json:"someAvg10"`
	SomeAvg60 float64 `json:"someAvg60"`
	FullAvg10 float64 `json:"fullAvg10"`
	FullAvg60 float64 `json:"fullAvg60"`
}

// FilesystemUsage is one mounted filesystem (statfs); Mount is its mount point.
type FilesystemUsage struct {
	Mount          string `json:"mount"`
	TotalBytes     int64  `json:"totalBytes"`
	AvailableBytes int64  `json:"availableBytes"`
}

// DiskIO is one block device's throughput over the interval (/proc/diskstats).
type DiskIO struct {
	Device           string `json:"device"`
	ReadBytesPerSec  int64  `json:"readBytesPerSec"`
	WriteBytesPerSec int64  `json:"writeBytesPerSec"`
}

// NetIO is one interface's throughput over the interval (/proc/net/dev).
type NetIO struct {
	Interface     string `json:"interface"`
	RxBytesPerSec int64  `json:"rxBytesPerSec"`
	TxBytesPerSec int64  `json:"txBytesPerSec"`
}

// UsageSlice is the use of a group of processes (a cgroup): CPU percent of the whole node and memory.current.
type UsageSlice struct {
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryBytes int64   `json:"memoryBytes"`
}

// Hardware is the node's static description (cached by the runner).
type Hardware struct {
	CPUModel    string `json:"cpuModel,omitempty"`
	Cores       int    `json:"cores"`
	Threads     int    `json:"threads"`
	MemoryBytes int64  `json:"memoryBytes"`
	Kernel      string `json:"kernel,omitempty"`
	CgroupV2    bool   `json:"cgroupV2"`
}

func nonNeg(vs ...int64) bool {
	for _, v := range vs {
		if v < 0 || v > MaxResourceBytes {
			return false
		}
	}
	return true
}

func (p *PSI) valid() bool {
	return p == nil || percent(p.SomeAvg10) && percent(p.SomeAvg60) && percent(p.FullAvg10) && percent(p.FullAvg60)
}

func metricName(v string) bool { return v != "" && shortText(v, MaxMetricNameLen) }

// Validate checks the metrics: ranges, consistency (available ≤ total), counts, names and the encoded size.
func (m Metrics) Validate() error {
	if m.IntervalSec < 1 || m.IntervalSec > MaxPolicySeconds || m.AgeSeconds < 0 {
		return wErr("metrics: interval")
	}
	if c := m.CPU; c != nil && (!percent(c.UsagePercent) || c.Cores < 0) {
		return wErr("metrics: cpu")
	}
	if mm := m.Memory; mm != nil && (!nonNeg(mm.TotalBytes, mm.AvailableBytes, mm.SwapTotalBytes, mm.SwapUsedBytes) ||
		mm.AvailableBytes > mm.TotalBytes || mm.SwapUsedBytes > mm.SwapTotalBytes) {
		return wErr("metrics: memory")
	}
	if p := m.Pressure; p != nil && (!p.CPU.valid() || !p.Memory.valid() || !p.IO.valid()) {
		return wErr("metrics: pressure")
	}
	if len(m.Filesystems) > MaxMetricsFilesystems || len(m.Disks) > MaxMetricsDevices || len(m.Network) > MaxMetricsDevices {
		return wErr("metrics: too many entries")
	}
	for _, f := range m.Filesystems {
		if !metricName(f.Mount) || !strings.HasPrefix(f.Mount, "/") || !nonNeg(f.TotalBytes, f.AvailableBytes) ||
			f.AvailableBytes > f.TotalBytes {
			return wErr("metrics: filesystem")
		}
	}
	for _, d := range m.Disks {
		if !metricName(d.Device) || !nonNeg(d.ReadBytesPerSec, d.WriteBytesPerSec) {
			return wErr("metrics: disk")
		}
	}
	for _, n := range m.Network {
		if !metricName(n.Interface) || !nonNeg(n.RxBytesPerSec, n.TxBytesPerSec) {
			return wErr("metrics: network")
		}
	}
	if !m.Workloads.valid() || !m.AI.valid() {
		return wErr("metrics: usage")
	}
	if h := m.Hardware; h != nil && (!shortText(h.CPUModel, 2*MaxMetricNameLen) || !shortText(h.Kernel, MaxMetricNameLen) ||
		h.Cores < 0 || h.Threads < 0 || !nonNeg(h.MemoryBytes)) {
		return wErr("metrics: hardware")
	}
	return payloadSize(m, MaxWorkloadsPayload)
}
