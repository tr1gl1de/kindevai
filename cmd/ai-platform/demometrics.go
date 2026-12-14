package main

import (
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// demoNodeMetrics is a demo runner's runner.metrics (KIN-209) for the Servers pages (KIN-218): a steady, believable
// machine, the same numbers every time so the screenshots never move. No CI workloads slice: the demo deploys no
// GitHub runners, and a node without them has no kindevai-ghr.slice to measure. Only Linux runners have the collector; nil for
// the others. withHardware adds the static inventory, which a real runner sends on the first sample of a link.
func demoNodeMetrics(r demoRunner, withHardware bool) *protocol.Metrics {
	if r.OS != "linux" || r.Total == 0 {
		return nil
	}
	m := &protocol.Metrics{
		IntervalSec: 10,
		AgeSeconds:  4,
		CPU:         &protocol.CPUMetrics{UsagePercent: 37.5, Cores: 16},
		Memory: &protocol.MemoryMetrics{TotalBytes: 64 * gib, AvailableBytes: 39 * gib, SwapTotalBytes: 8 * gib,
			SwapUsedBytes: gib / 4},
		Pressure: &protocol.PressureMetrics{
			CPU:    &protocol.PSI{SomeAvg10: 4.2, SomeAvg60: 3.1},
			Memory: &protocol.PSI{SomeAvg10: 0.4, SomeAvg60: 0.2},
			IO:     &protocol.PSI{SomeAvg10: 1.6, SomeAvg60: 1.1, FullAvg10: 0.5, FullAvg60: 0.3},
		},
		Filesystems: []protocol.FilesystemUsage{{Mount: "/", TotalBytes: r.Total, AvailableBytes: r.Avail}},
		Disks:       []protocol.DiskIO{{Device: "nvme0n1", ReadBytesPerSec: 3_400_000, WriteBytesPerSec: 9_800_000}},
		Network:     []protocol.NetIO{{Interface: "eth0", RxBytesPerSec: 2_600_000, TxBytesPerSec: 740_000}},
		AI:          &protocol.UsageSlice{CPUPercent: 9.5, MemoryBytes: 5 * gib},
	}
	if withHardware {
		m.Hardware = &protocol.Hardware{CPUModel: "AMD EPYC 7313P 16-Core Processor", Cores: 8, Threads: 16,
			MemoryBytes: 64 * gib, Kernel: "6.8.0-49-generic", CgroupV2: true}
	}
	return m
}
