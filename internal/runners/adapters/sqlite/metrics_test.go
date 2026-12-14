package sqlite_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

func TestNodeMetricsLatestIsReplacedAndKeepsHardware(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	runnerWith(t, r, "r1", true)

	if got, err := r.NodeMetrics(ctx, "r1"); err != nil || got != nil {
		t.Fatalf("never reported: %+v %v", got, err)
	}
	hw := &protocol.Hardware{CPUModel: "EPYC", Cores: 4, Threads: 8, MemoryBytes: 1 << 34, Kernel: "6.8", CgroupV2: true}
	first := app.NodeMetricsSnapshot{RunnerID: "r1", Hardware: hw, SampledAt: t0.Add(-2 * time.Second), ReceivedAt: t0,
		Metrics: protocol.Metrics{IntervalSec: 15, AgeSeconds: 2, CPU: &protocol.CPUMetrics{UsagePercent: 12.5, Cores: 8},
			Pressure: &protocol.PressureMetrics{IO: &protocol.PSI{SomeAvg60: 2}}}}
	if err := r.SaveNodeMetrics(ctx, first); err != nil {
		t.Fatal(err)
	}
	got, err := r.NodeMetrics(ctx, "r1")
	if err != nil || !reflect.DeepEqual(*got, first) {
		t.Fatalf("got %+v %v\nwant %+v", got, err, first)
	}
	// The next sample has no hardware (unchanged): the stored inventory stays; unknown sources stay absent.
	second := app.NodeMetricsSnapshot{RunnerID: "r1", SampledAt: t0.Add(time.Minute), ReceivedAt: t0.Add(time.Minute),
		Metrics: protocol.Metrics{IntervalSec: 15, Memory: &protocol.MemoryMetrics{TotalBytes: 10, AvailableBytes: 5}}}
	if err := r.SaveNodeMetrics(ctx, second); err != nil {
		t.Fatal(err)
	}
	got, err = r.NodeMetrics(ctx, "r1")
	want := second
	want.Hardware = hw
	if err != nil || !reflect.DeepEqual(*got, want) {
		t.Fatalf("got %+v %v\nwant %+v", got, err, want)
	}
}
