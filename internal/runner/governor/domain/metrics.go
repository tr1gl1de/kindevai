package domain

import (
	"fmt"
	"strings"
	"time"
)

// Metrics is what the governor judges: the whole node (every process, not only Kindevai's) at At. A nil field is
// unknown — never read as 0.
type Metrics struct {
	At         time.Time
	CPUPercent *float64
	Memory     *Memory
	// PSI averages over 60 s (percent); nil where the kernel has no PSI.
	PSICPUSomeAvg60    *float64
	PSIMemorySomeAvg60 *float64
	PSIIOFullAvg60     *float64
	// DiskFreeBytes is the free space of the filesystem the workloads use.
	DiskFreeBytes *int64
	// Workloads and AI are what the managed CI runners and the agent's AI sessions use (informational).
	WorkloadsCPUPercent, AICPUPercent   *float64
	WorkloadsMemoryBytes, AIMemoryBytes *int64
}

// Memory is the node's memory in bytes.
type Memory struct {
	Total, Available    int64
	SwapTotal, SwapFree int64
}

// AvailablePercent is the available memory as a percent of the total.
func (m Memory) AvailablePercent() float64 {
	if m.Total <= 0 {
		return 0
	}
	return 100 * float64(m.Available) / float64(m.Total)
}

// Fresh reports whether the metrics were taken at most maxAge before now (and are not from the future beyond it).
func (m *Metrics) Fresh(now time.Time, maxAge time.Duration) bool {
	if m == nil || m.At.IsZero() {
		return false
	}
	age := now.Sub(m.At)
	return age <= maxAge && age >= -maxAge
}

// Snapshot is the metrics in one line for the decision log ("?" is unknown).
func (m *Metrics) Snapshot() string {
	if m == nil {
		return "no metrics"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "at %s cpu %s", m.At.UTC().Format(time.RFC3339), pct(m.CPUPercent))
	if m.Memory != nil {
		fmt.Fprintf(&b, " mem avail %s/%s (%.1f%%) swap used %s", Bytes(m.Memory.Available), Bytes(m.Memory.Total),
			m.Memory.AvailablePercent(), Bytes(max(m.Memory.SwapTotal-m.Memory.SwapFree, 0)))
	} else {
		b.WriteString(" mem ?")
	}
	fmt.Fprintf(&b, " psi cpu %s mem %s io-full %s", pct(m.PSICPUSomeAvg60), pct(m.PSIMemorySomeAvg60),
		pct(m.PSIIOFullAvg60))
	if m.DiskFreeBytes != nil {
		fmt.Fprintf(&b, " disk free %s", Bytes(*m.DiskFreeBytes))
	} else {
		b.WriteString(" disk ?")
	}
	fmt.Fprintf(&b, " ci cpu %s ai cpu %s", pct(m.WorkloadsCPUPercent), pct(m.AICPUPercent))
	return b.String()
}

func pct(v *float64) string {
	if v == nil {
		return "?"
	}
	return fmt.Sprintf("%.1f%%", *v)
}
