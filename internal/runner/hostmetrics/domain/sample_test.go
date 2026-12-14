package domain

import (
	"reflect"
	"testing"
	"time"
)

func TestComputeRatesOverTheInterval(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	mem := &Memory{Total: 100, Available: 40, SwapTotal: 10, SwapFree: 10}
	prev := Raw{At: t0, CPU: &CPUTimes{Total: 1000, Idle: 800}, Cores: 4,
		Disks: []Counter{{"sda", 0, 0}, {"sdb", 500, 500}}, Net: []Counter{{"eth0", 100, 100}},
		Workloads: &Cgroup{UsageUsec: 0, MemoryBytes: 1}, AI: &Cgroup{UsageUsec: 1_000_000, MemoryBytes: 2}}
	cur := Raw{At: t0.Add(10 * time.Second), CPU: &CPUTimes{Total: 2000, Idle: 1300}, Cores: 4, Memory: mem,
		Pressure:    &Pressure{IO: &PSI{SomeAvg60: 2}},
		Filesystems: []Filesystem{{Mount: "/", Total: 10, Available: 5}},
		Disks:       []Counter{{"sda", 10240, 20480}, {"sdb", 100, 100}, {"sdc", 1, 1}}, // sdb wrapped, sdc is new
		Net:         []Counter{{"eth0", 1100, 600}},
		Workloads:   &Cgroup{UsageUsec: 20_000_000, MemoryBytes: 300}, AI: &Cgroup{UsageUsec: 5_000_000, MemoryBytes: 400}}
	got := Compute(prev, cur)
	want := Sample{At: cur.At, Interval: 10 * time.Second, CPUPercent: ptr(50.0), Cores: 4, Memory: mem,
		Pressure: cur.Pressure, Filesystems: cur.Filesystems,
		Disks: []Rate{{"sda", 1024, 2048}}, Net: []Rate{{"eth0", 100, 50}},
		// 20 s of CPU in 10 s on 4 cores = 50 %; 4 s = 10 %.
		Workloads: &Slice{CPUPercent: 50, MemoryBytes: 300}, AI: &Slice{CPUPercent: 10, MemoryBytes: 400}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

func TestComputeLeavesUnknownSourcesNil(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	// No /proc at all (macOS) or a source that vanished between samples: nothing is guessed, nothing is 0.
	got := Compute(Raw{At: t0, CPU: &CPUTimes{Total: 10, Idle: 5}, Workloads: &Cgroup{}}, Raw{At: t0.Add(time.Second)})
	want := Sample{At: t0.Add(time.Second), Interval: time.Second}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	// A clock that did not move: no rates.
	got = Compute(Raw{At: t0, CPU: &CPUTimes{Total: 10, Idle: 5}}, Raw{At: t0, CPU: &CPUTimes{Total: 20, Idle: 5}})
	if got.CPUPercent != nil || got.Disks != nil {
		t.Fatalf("no elapsed time: got %+v", got)
	}
}

func TestComputeClampsPercentages(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	// A cgroup that used more CPU than the node reports cores for (a core went offline): at most 100 %.
	got := Compute(Raw{At: t0, Cores: 1, CPU: &CPUTimes{Total: 10, Idle: 10}, Workloads: &Cgroup{}},
		Raw{At: t0.Add(time.Second), Cores: 1, CPU: &CPUTimes{Total: 20, Idle: 10}, Workloads: &Cgroup{UsageUsec: 3_000_000}})
	if *got.CPUPercent != 100 || got.Workloads.CPUPercent != 100 {
		t.Fatalf("got cpu %v workloads %v", *got.CPUPercent, got.Workloads.CPUPercent)
	}
}

func ptr[T any](v T) *T { return &v }
