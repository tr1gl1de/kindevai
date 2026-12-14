// Package domain is the Resource Governor's decision engine (KIN-215, KB KIN-A-30 §9, KIN-A-31 §3.6): from the
// node's whole-OS metrics and the managed runners it decides, one step at a time, which runner to suspend (idle
// first, lower priority first, larger limits first; busy ones drained, killed only in a critical state when the
// policy allows) and which to resume (one at a time, after the recovery thresholds held for their window, with the
// startup interval between starts). Sustained windows, hysteresis and a cooldown keep it from flapping. Pure: no I/O,
// the clock comes in with every evaluation.
package domain

import (
	"fmt"
	"time"
)

// Reasons of a decision; the values are the wire reasons (protocol.Reason*).
const (
	ReasonCPUPressure    = "cpu_pressure"
	ReasonMemoryPressure = "memory_pressure"
	ReasonDiskPressure   = "disk_pressure"
	ReasonIOPressure     = "io_pressure"
	ReasonUnknownMetrics = "unknown_metrics"
	ReasonRecovered      = "recovered"
	ReasonSchedule       = "schedule"      // outside its schedule (KIN-216)
	ReasonHostShutdown   = "host_shutdown" // down since the host stopped; starts after the boot settles
)

// Holds that the governor does not own but sequences (KIN-216): a schedule start and a start after a boot go
// through the same checks as a recovery (fresh metrics, no overload, resources, budget, one at a time).
const (
	HoldSchedule = ReasonSchedule // outside its schedule: started when a window opens and resources allow
	HoldBoot     = "boot"         // the host booted: started after the stabilization period, one by one
)

// GovernorReason reports whether a hold reason is one the governor sets (and so may lift). Every other hold —
// manual, schedule, host shutdown — belongs to someone else and is never lifted by the governor.
func GovernorReason(r string) bool {
	switch r {
	case ReasonCPUPressure, ReasonMemoryPressure, ReasonDiskPressure, ReasonIOPressure, "network_pressure":
		return true
	}
	return false
}

// Policy is a resource policy (the node's, or a runner's override). A threshold of 0 is off.
type Policy struct {
	Enabled       bool
	CheckInterval time.Duration
	Suspend       Suspend
	Critical      Critical
	Recovery      Recovery
	// DiskMinFreeBytes: less free space on the workloads' filesystem is disk pressure.
	DiskMinFreeBytes int64
	// Cooldown is the least time between two operations of the governor on the node.
	Cooldown    time.Duration
	AutoSuspend bool
	AutoResume  bool
	// Source says where the policy comes from: SourceNode or SourceRunner (recorded with every decision).
	Source string
}

// Policy sources.
const (
	SourceNode   = "node"
	SourceRunner = "runner"
)

// Suspend thresholds: exceeded for Sustained, runners are suspended one by one.
type Suspend struct {
	CPUAbovePercent    float64
	MemoryBelowPercent float64 // of MemTotal
	// MemoryBelowBytes is the absolute minimum of available memory on a small node: the threshold is the larger of
	// it and MemoryBelowPercent of the total.
	MemoryBelowBytes   int64
	PSIMemorySomeAvg60 float64
	PSIIOFullAvg60     float64
	Sustained          time.Duration
}

// Critical thresholds: below them the governor acts at once (no sustained window, no cooldown), busy runners are
// drained too and killed only when ForceStop allows it.
type Critical struct {
	MemoryBelowPercent float64
	MemoryBelowBytes   int64
	ForceStop          bool
}

// Recovery thresholds: all of them hold for Sustained before one runner starts; StartupInterval between starts.
type Recovery struct {
	CPUBelowPercent    float64
	MemoryAbovePercent float64
	Sustained          time.Duration
	StartupInterval    time.Duration
}

// Hysteresis of available memory: recovery needs at least the suspend threshold plus a margin of a quarter of it,
// at most MaxMemoryMargin, even when the recovery percent is lower (small nodes, where the absolute minimum wins).
const MaxMemoryMargin = 512 << 20

// MemorySuspendBytes is the available memory below which the policy suspends runners on a node with total bytes
// (0: off).
func (p Policy) MemorySuspendBytes(total int64) int64 {
	return max(percentOf(total, p.Suspend.MemoryBelowPercent), p.Suspend.MemoryBelowBytes)
}

// MemoryCriticalBytes is the critical floor of available memory (0: off).
func (p Policy) MemoryCriticalBytes(total int64) int64 {
	return max(percentOf(total, p.Critical.MemoryBelowPercent), p.Critical.MemoryBelowBytes)
}

// MemoryRecoveryBytes is the available memory above which the node has recovered (0: memory not checked): the
// recovery percent, but never less than the suspend threshold plus its margin.
func (p Policy) MemoryRecoveryBytes(total int64) int64 {
	s := p.MemorySuspendBytes(total)
	floor := int64(0)
	if s > 0 {
		floor = s + min(s/4, MaxMemoryMargin)
	}
	return max(percentOf(total, p.Recovery.MemoryAbovePercent), floor)
}

// CPURecoveryPercent is the CPU use below which the node has recovered (0: CPU not checked): the recovery percent,
// or the suspend percent when only that is set.
func (p Policy) CPURecoveryPercent() float64 {
	if p.Recovery.CPUBelowPercent > 0 {
		return p.Recovery.CPUBelowPercent
	}
	return p.Suspend.CPUAbovePercent
}

// MaxDiskMargin caps the disk hysteresis: recovery needs the minimum free space plus a quarter of it, at most this.
const MaxDiskMargin = 2 << 30

// DiskRecoveryBytes is the free space the workloads' filesystem needs before a start (0: disk not checked).
func (p Policy) DiskRecoveryBytes() int64 {
	if p.DiskMinFreeBytes <= 0 {
		return 0
	}
	return p.DiskMinFreeBytes + min(p.DiskMinFreeBytes/4, MaxDiskMargin)
}

// PSIRecoveryFactor: a pressure stall average has recovered below this share of its suspend threshold (the policy
// has no separate recovery thresholds for PSI; half keeps a hysteresis band).
const PSIRecoveryFactor = 0.5

func percentOf(total int64, pct float64) int64 {
	if pct <= 0 || total <= 0 {
		return 0
	}
	return int64(float64(total) * pct / 100)
}

// Describe is the policy in one short line for the decision log.
func (p Policy) Describe() string {
	return fmt.Sprintf("%s policy: suspend cpu>%g%% mem<%g%%/%s for %s; critical mem<%g%%/%s force=%t; recover cpu<%g%% mem>%g%% for %s, every %s; disk>=%s; cooldown %s; auto suspend=%t resume=%t",
		p.Source, p.Suspend.CPUAbovePercent, p.Suspend.MemoryBelowPercent, Bytes(p.Suspend.MemoryBelowBytes),
		p.Suspend.Sustained, p.Critical.MemoryBelowPercent, Bytes(p.Critical.MemoryBelowBytes), p.Critical.ForceStop,
		p.Recovery.CPUBelowPercent, p.Recovery.MemoryAbovePercent, p.Recovery.Sustained, p.Recovery.StartupInterval,
		Bytes(p.DiskMinFreeBytes), p.Cooldown, p.AutoSuspend, p.AutoResume)
}

// Bytes formats a size for people (binary units, one decimal).
func Bytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 4; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTP"[exp])
}
