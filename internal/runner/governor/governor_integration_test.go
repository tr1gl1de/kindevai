//go:build integration && linux

// Package governor_test runs the Resource Governor (KIN-215) on the real node: the host metrics collector reads
// /proc, a container puts the node under memory pressure (a tmpfs file in its /dev/shm takes memory away from
// MemAvailable for every process), and the governor suspends the managed runner, then resumes it once the
// container is gone. There is no Control Plane at all: the governor works from the policy it was given.
package governor_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/adapters/journal"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/app"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/adapters/procfs"
	hmapp "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/app"
	wapp "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	wdomain "github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

const stressImage = "busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

// workloads is the workload manager's governor port, in memory.
type workloads struct {
	mu        sync.Mutex
	g         wapp.Governed
	calls     []string
	decisions []protocol.GovernorDecision
}

func (w *workloads) Governed() (wapp.Governed, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	g := w.g
	g.Runners = slices.Clone(w.g.Runners)
	return g, true
}

func (w *workloads) set(id, hold string, st wdomain.State, call string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.calls = append(w.calls, call)
	for k := range w.g.Runners {
		if w.g.Runners[k].Spec.ID == id {
			w.g.Runners[k].Hold, w.g.Runners[k].Actual = hold, st
			w.g.Runners[k].ChangedAt = time.Now().UnixMilli()
		}
	}
}

func (w *workloads) Suspend(id, reason string, force bool) error {
	w.set(id, reason, wdomain.Suspended, "suspend "+id+" "+reason)
	return nil
}

func (w *workloads) Resume(id, reason string) error {
	w.set(id, "", wdomain.Idle, "resume "+id+" "+reason)
	return nil
}

func (w *workloads) Record(d protocol.GovernorDecision) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.decisions = append(w.decisions, d)
}

func (w *workloads) snapshot() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.calls)
}

func docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func waitFor(t *testing.T, what string, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestGovernorSuspendsUnderRealLoadAndResumesWithoutTheControlPlane(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	if out, err := docker(ctx, "info", "--format", "{{.ServerVersion}}"); err != nil {
		if os.Getenv("KINDEV_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker: %v: %s", err, out)
		}
		t.Skipf("docker unavailable: %v", err)
	}
	if out, err := docker(ctx, "pull", "-q", stressImage); err != nil {
		t.Fatalf("pull: %v: %s", err, out)
	}

	metrics := &hmapp.Collector{Source: procfs.New(), Interval: 500 * time.Millisecond}
	mctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	t.Cleanup(func() { stop(); wg.Wait() })
	wg.Go(func() { _ = metrics.Run(mctx) })

	// Baseline: the lowest available memory over four consecutive samples.
	var base int64
	var last time.Time
	for k := 0; k < 4; k++ {
		waitFor(t, "a sample", 10*time.Second, func() bool {
			s, ok := metrics.Latest()
			return ok && s.Memory != nil && s.At.After(last)
		})
		s, _ := metrics.Latest()
		last = s.At
		if base == 0 || s.Memory.Available < base {
			base = s.Memory.Available
		}
	}
	if base < 3<<30 {
		t.Skipf("not enough free memory for a controlled load (%d MiB available)", base>>20)
	}
	fill := min(int64(3)<<30, base/3)
	threshold := base - fill/2 // the load takes the node below it; without it the node is well above recovery
	p := protocol.ResourcePolicy{Enabled: true, CheckIntervalSec: 1, CooldownSec: 1, AutoSuspend: true,
		AutoResume: true, Suspend: protocol.SuspendThresholds{MinAvailableMemoryBytes: threshold, SustainedSec: 2},
		Recovery: protocol.RecoveryThresholds{SustainedSec: 2, StartupIntervalSec: 1}}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	w := &workloads{g: wapp.Governed{Policy: p, Runners: []wapp.GovernedRunner{{
		Spec: protocol.WorkloadRunner{ID: "r1", Desired: protocol.DesiredEnabled, Priority: 50,
			Resources: protocol.WorkloadResources{CPUMillis: 1000, MemoryBytes: 1 << 30}},
		Actual: wdomain.Idle}}}}
	jpath := filepath.Join(t.TempDir(), "governor-decisions.jsonl")
	g := &app.Governor{Node: "it-node", Metrics: metrics, Workloads: w, Journal: &journal.File{Path: jpath}}
	wg.Go(func() { _ = g.Run(mctx) })

	time.Sleep(3 * time.Second) // observing a steady state (not synchronisation): nothing happens without load
	if calls := w.snapshot(); len(calls) != 0 {
		t.Fatalf("acted without load: %v", calls)
	}

	var b [6]byte
	_, _ = rand.Read(b[:])
	name := "kdv-gov-stress-" + hex.EncodeToString(b[:])
	t.Cleanup(func() { _, _ = docker(context.Background(), "rm", "-f", name) })
	mib := fill >> 20
	if out, err := docker(ctx, "run", "-d", "--rm", "--name", name, "--label", "kindevai.test=governor",
		fmt.Sprintf("--shm-size=%dm", mib+16), stressImage, "sh", "-c",
		fmt.Sprintf("dd if=/dev/zero of=/dev/shm/fill bs=1M count=%d && sleep 600", mib)); err != nil {
		t.Fatalf("stress: %v: %s", err, out)
	}
	waitFor(t, "the suspend", 90*time.Second, func() bool {
		return slices.Contains(w.snapshot(), "suspend r1 "+protocol.ReasonMemoryPressure)
	})

	if out, err := docker(ctx, "rm", "-f", name); err != nil {
		t.Fatalf("removing the load: %v: %s", err, out)
	}
	waitFor(t, "the resume and its decision", 90*time.Second, func() bool {
		w.mu.Lock()
		n := len(w.decisions)
		w.mu.Unlock()
		return slices.Contains(w.snapshot(), "resume r1 "+protocol.ReasonMemoryPressure) && n >= 2
	})
	if calls := w.snapshot(); !slices.Equal(calls, []string{"suspend r1 memory_pressure", "resume r1 memory_pressure"}) {
		t.Fatalf("calls = %v", calls)
	}

	w.mu.Lock()
	ds := slices.Clone(w.decisions)
	w.mu.Unlock()
	st := protocol.WorkloadsStatus{Runners: []protocol.WorkloadRunnerStatus{}, Decisions: ds}
	if err := st.Validate(); err != nil || len(ds) != 2 || ds[0].Action != protocol.DecisionSuspend ||
		ds[1].Action != protocol.DecisionResume {
		t.Fatalf("decisions %+v: %v", ds, err)
	}
	raw, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if j := string(raw); strings.Count(j, "\n") != 2 || !strings.Contains(j, `"node":"it-node"`) ||
		!strings.Contains(j, "mem avail") || !strings.Contains(j, `"outcome":"applied"`) {
		t.Fatalf("journal = %s", j)
	}
}
