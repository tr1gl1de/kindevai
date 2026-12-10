package httpapi

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-209: GET /api/runners/{id}/metrics serves the latest runner.metrics (Owner only) with its hardware, freshness
// and the recent samples; an unknown source is absent, never 0.
func TestRunnerMetricsAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	path := "/api/runners/" + id + "/metrics"
	w := e.do(t, "owner", "GET", path, nil)
	if v := decode[RunnerMetrics](t, w); v.Metrics != nil || v.Hardware != nil || !v.Stale || v.History == nil ||
		v.ReceivedAt != nil {
		t.Fatalf("never reported = %s", w.Body)
	}
	m := protocol.Metrics{IntervalSec: 15, AgeSeconds: 3, CPU: &protocol.CPUMetrics{UsagePercent: 37.5, Cores: 8},
		Hardware: &protocol.Hardware{CPUModel: "AMD EPYC 7B13", Cores: 4, Threads: 8, MemoryBytes: 16 << 30, CgroupV2: true}}
	if err := e.metrics.Record(t.Context(), id, m); err != nil {
		t.Fatal(err)
	}
	w = e.do(t, "owner", "GET", path, nil)
	v := decode[RunnerMetrics](t, w)
	now := *e.now.Load()
	if v.Stale || v.Metrics == nil || v.Metrics.CPU.UsagePercent != 37.5 || v.Hardware == nil || v.Hardware.Threads != 8 ||
		!v.ReceivedAt.Equal(now) || !v.SampledAt.Equal(now.Add(-3*time.Second)) || len(v.History) != 1 ||
		v.History[0].Metrics.CPU.UsagePercent != 37.5 {
		t.Fatalf("metrics = %s", w.Body)
	}
	for _, unknown := range []string{`"memory"`, `"pressure"`, `"workloads"`, `"ai"`} {
		if strings.Contains(w.Body.String(), unknown) {
			t.Fatalf("unknown %s served as a value: %s", unknown, w.Body)
		}
	}
	if w := e.do(t, "bob", "GET", path, nil); w.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", w.Code)
	}
	if w := e.do(t, "owner", "GET", "/api/runners/nope/metrics", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown runner = %d", w.Code)
	}
	later := now.Add(3 * time.Minute)
	e.now.Store(&later)
	if v := decode[RunnerMetrics](t, e.do(t, "owner", "GET", path, nil)); !v.Stale || v.Metrics == nil {
		t.Fatalf("old sample = %+v", v)
	}
}
