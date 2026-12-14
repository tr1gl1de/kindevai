package gateway

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type metricsRec struct {
	mu   sync.Mutex
	got  []protocol.Metrics
	ids  []string
	fail error
}

func (r *metricsRec) Record(_ context.Context, runnerID string, m protocol.Metrics) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got, r.ids = append(r.got, m), append(r.ids, runnerID)
	return r.fail
}

func (r *metricsRec) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

func validMetrics() protocol.Metrics {
	return protocol.Metrics{IntervalSec: 15, AgeSeconds: 2, CPU: &protocol.CPUMetrics{UsagePercent: 37.5, Cores: 8},
		Memory:   &protocol.MemoryMetrics{TotalBytes: 100, AvailableBytes: 40},
		Hardware: &protocol.Hardware{CPUModel: "EPYC", Cores: 4, Threads: 8, MemoryBytes: 100, CgroupV2: true}}
}

// The metrics grant tells the runner it may send runner.metrics: an older Control Plane (no handler) grants nothing
// and the runner stays silent instead of being disconnected for an unknown type.
func TestAuthorizedGrantsMetricsOnlyWhenTheControlPlaneHandlesThem(t *testing.T) {
	t.Parallel()
	e := newEnv(t, opts{messages: MetricsMessages(&metricsRec{}, nil)})
	e.approve(t)
	if _, a := e.connect(t); !slices.Equal(a.Capabilities, []string{protocol.GrantMetrics}) {
		t.Fatalf("authorized %+v", a)
	}
	old := newEnv(t, opts{})
	old.approve(t)
	if _, a := old.connect(t); a.Capabilities == nil || len(a.Capabilities) != 0 {
		t.Fatalf("authorized %+v", a)
	}
}

func TestMetricsReachTheRecorder(t *testing.T) {
	t.Parallel()
	rec := &metricsRec{}
	e := newEnv(t, opts{messages: MetricsMessages(rec, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeMetrics, validMetrics())
	waitFor(t, "metrics", func() bool { return rec.count() == 1 })
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.ids[0] != e.runner || rec.got[0].CPU.UsagePercent != 37.5 || rec.got[0].Hardware.CPUModel != "EPYC" {
		t.Fatalf("recorded %+v for %q", rec.got[0], rec.ids[0])
	}
}

// A store failure is the Control Plane's problem: logged, the connection stays.
func TestMetricsStoreFailureKeepsTheConnection(t *testing.T) {
	t.Parallel()
	rec := &metricsRec{fail: errors.New("disk full")}
	e := newEnv(t, opts{messages: MetricsMessages(rec, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeMetrics, validMetrics())
	send(t, c, protocol.TypeMetrics, validMetrics())
	waitFor(t, "both metrics", func() bool { return rec.count() == 2 })
}

func TestInvalidMetricsCloseTheConnection(t *testing.T) {
	t.Parallel()
	over := validMetrics()
	over.CPU.UsagePercent = 101
	avail := validMetrics()
	avail.Memory.AvailableBytes = 101
	cases := map[string]any{
		"cpu above 100":         over,
		"available above total": avail,
		"no interval":           protocol.Metrics{},
		"not an object":         "metrics",
	}
	for name, payload := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := &metricsRec{}
			e := newEnv(t, opts{messages: MetricsMessages(rec, nil)})
			e.approve(t)
			c, _ := e.connect(t)
			send(t, c, protocol.TypeMetrics, payload)
			if code := closeCode(t, c); code != protocol.CloseProtocolError {
				t.Fatalf("close %d", code)
			}
			if rec.count() != 0 {
				t.Fatal("invalid metrics recorded")
			}
		})
	}
}
