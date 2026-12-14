package app_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	governor "github.com/tr1gl1de/kindevai/internal/runner/governor/app"
	hm "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/statefile"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
)

// KIN-216 acceptance: a reboot simulation. The agent restarts after a power loss with the Control Plane
// unreachable; it works from the state file on disk: manual off survives, a runner outside its schedule stays off,
// and the allowed runners start one by one after the stabilization period, through the governor's checks.

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type calmMetrics struct{ clock *testClock }

func (m calmMetrics) Latest() (hm.Sample, bool) {
	cpu := 10.0
	return hm.Sample{At: m.clock.Now(), CPUPercent: &cpu, Memory: &hm.Memory{Total: 16 << 30, Available: 12 << 30},
		Filesystems: []hm.Filesystem{{Mount: "/", Total: 200 << 30, Available: 100 << 30}}}, true
}

type nopJournal struct{}

func (nopJournal) Append(context.Context, governor.Entry) error { return nil }

func TestRebootWithoutTheControlPlaneStartsAllowedRunnersOneByOneAfterSettle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	clock := &testClock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}
	node := app.NewTestNode()
	store := statefile.File{Path: filepath.Join(t.TempDir(), "workloads", "state.json")}

	m := node.Manager(t, store, clock.Now, "boot-1")
	top, low, manual, night := app.RunnerSpec("top"), app.RunnerSpec("low"), app.RunnerSpec("manual"), app.RunnerSpec("night")
	top.Priority, low.Priority = 90, 10
	night.Schedule = &protocol.Schedule{Timezone: "Europe/Berlin", // 22:00-06:00 local; 13:00 local now
		Windows: []protocol.ScheduleWindow{{Days: protocol.Weekdays, Start: "22:00", Stop: "06:00"}}}
	a := protocol.WorkloadsApply{Generation: 1, Policy: protocol.ResourcePolicy{Enabled: true, CheckIntervalSec: 15,
		CooldownSec: 60, AutoSuspend: true, AutoResume: true,
		Suspend:  protocol.SuspendThresholds{CPUAbovePercent: 85, MemoryAvailableBelowPercent: 20, SustainedSec: 120},
		Recovery: protocol.RecoveryThresholds{CPUBelowPercent: 50, MemoryAvailableAbovePercent: 30, SustainedSec: 300, StartupIntervalSec: 60}},
		Runners: []protocol.WorkloadRunner{top, low, manual}}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := m.Apply(ctx, a); err != nil {
		t.Fatal(err)
	}
	m.Reconcile(ctx)
	m.Wait()
	// The Owner stops one by hand.
	if err := m.Action(ctx, protocol.WorkloadsAction{ActionID: "a1", RunnerID: "manual", Op: protocol.OpStop}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	a.Generation, a.Runners = 2, append(a.Runners, night)
	if err := m.Apply(ctx, a); err != nil {
		t.Fatal(err)
	}
	gov := &governor.Governor{Node: "node1", Metrics: calmMetrics{clock}, Workloads: m, Journal: nopJournal{},
		Now: clock.Now, Logger: slog.New(slog.DiscardHandler)}
	gov.Tick(ctx) // the schedule holds the night runner before it ever starts
	m.Reconcile(ctx)
	m.Wait()
	for id, want := range map[string]bool{"top": true, "low": true, "manual": false, "night": false} {
		if node.Running(id) != want {
			t.Fatalf("before the reboot %s running = %v", id, !want)
		}
	}

	// Power loss, reboot; the Control Plane does not come back.
	node.PowerOff()
	node.ControlPlaneDown()
	clock.add(10 * time.Minute)
	m = node.Manager(t, store, clock.Now, "boot-2")
	gov = &governor.Governor{Node: "node1", Metrics: calmMetrics{clock}, Workloads: m, Journal: nopJournal{},
		Now: clock.Now, Logger: slog.New(slog.DiscardHandler)}
	booted := clock.Now()
	var started []string
	seen := map[string]bool{}
	step := func() {
		gov.Tick(ctx)
		m.Reconcile(ctx)
		m.Wait()
		for _, id := range []string{"top", "low", "manual", "night"} {
			if node.Running(id) && !seen[id] {
				seen[id] = true
				started = append(started, id+"@"+clock.Now().Sub(booted).String())
			}
		}
		clock.add(15 * time.Second)
	}
	for clock.Now().Sub(booted) < 5*time.Minute {
		step()
	}
	if want := []string{"top@2m0s", "low@3m0s"}; !slices.Equal(started, want) {
		t.Fatalf("starts after the boot = %v, want %v", started, want)
	}
	s, _ := m.Status(ctx)
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.Runners {
		switch r.ID {
		case "manual":
			if r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual {
				t.Fatalf("manual off lost across the reboot: %+v", r)
			}
		case "night":
			if r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonSchedule {
				t.Fatalf("schedule lost across the reboot: %+v", r)
			}
		}
	}
	if s.Generation != 2 {
		t.Fatalf("generation = %d: the last valid desired state was not restored", s.Generation)
	}
}
