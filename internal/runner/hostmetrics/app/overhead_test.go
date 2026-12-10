package app

import (
	"os"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/adapters/procfs"
)

func fixtureCollector() *Collector {
	r := &procfs.Reader{FS: os.DirFS("../adapters/procfs/testdata/v2-psi"), Now: time.Now,
		Statfs: func(string) (diskusage.Usage, error) { return diskusage.Usage{TotalBytes: 2, AvailableBytes: 1}, nil }}
	return &Collector{Source: r}
}

// One collection cycle (read every source, compute, convert for the wire) stays small: the runner samples every
// 15 s for its whole life, so its idle overhead is this cost four times a minute (KIN-209 acceptance criterion).
func TestCollectionCycleOverheadStaysSmall(t *testing.T) {
	c := fixtureCollector()
	c.Sample()
	allocs := testing.AllocsPerRun(50, func() {
		c.Sample()
		_, _, _ = c.Metrics()
	})
	if allocs > 300 {
		t.Fatalf("a collection cycle allocates %.0f times, budget 300", allocs)
	}
}

// BenchmarkCollectCycle: one cycle on the fixture tree. BenchmarkCollectCycleHost: on this machine's /proc
// (go test -bench CollectCycle ./internal/runner/hostmetrics/app/).
func BenchmarkCollectCycle(b *testing.B) {
	benchCycle(b, fixtureCollector())
}

func BenchmarkCollectCycleHost(b *testing.B) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		b.Skip("no /proc")
	}
	benchCycle(b, &Collector{Source: procfs.New()})
}

func benchCycle(b *testing.B, c *Collector) {
	c.Sample()
	b.ReportAllocs()
	for b.Loop() {
		c.Sample()
		_, _, _ = c.Metrics()
	}
}
