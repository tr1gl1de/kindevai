package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

func TestGovernedListsTheRunnersWithTheNodePolicy(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if _, ok := h.m.Governed(); ok {
		t.Fatal("governed before any desired state")
	}
	a := apply(1, runnerSpec("r1"), runnerSpec("r2"))
	a.Policy = protocol.ResourcePolicy{Enabled: true, CheckIntervalSec: 15}
	a.Budget = &protocol.WorkloadBudget{CPUMillis: 4000}
	if err := h.m.Apply(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	g, ok := h.m.Governed()
	if !ok || !g.Policy.Enabled || g.Budget == nil || g.Budget.CPUMillis != 4000 || len(g.Runners) != 2 {
		t.Fatalf("governed = %+v", g)
	}
	if r := g.Runners[0]; r.Spec.ID != "r1" || r.Actual != domain.Idle || r.Hold != "" {
		t.Fatalf("runner = %+v", r)
	}
}

func TestGovernorSuspendKeepsTheRunnerSuspendedThroughApplyAndRestart(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonCPUPressure {
		t.Fatalf("after suspend: %+v", r)
	}
	if h.engine.box("r1").running {
		t.Fatal("containers still running")
	}
	// A new spec clears only a manual hold; an agent restart keeps the governor's.
	changed := runnerSpec("r1")
	changed.Labels = []string{"linux", "big"}
	h.deploy(t, 2, changed)
	h.m = h.manager(t)
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || h.engine.box("r1").running {
		t.Fatalf("suspension lost: %+v", r)
	}
	if err := h.m.Resume("r1", protocol.ReasonCPUPressure); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle || !h.engine.box("r1").running {
		t.Fatalf("after resume: %+v", r)
	}
}

func TestGovernorSuspendDrainsABusyRunnerWithoutTheControlPlane(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.reconcile(t)
	h.cp.mu.Lock()
	h.cp.down = true // the Control Plane is away: the drain goes on without removing labels
	h.cp.mu.Unlock()
	h.clock.hook = func(n int) {
		if n == 2 {
			h.engine.setWorker("r1", false)
		}
	}
	if err := h.m.Suspend("r1", protocol.ReasonMemoryPressure, false); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if h.engine.count("kill") != 0 {
		t.Fatalf("a graceful suspend killed the job: %v", h.engine.calls)
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonMemoryPressure {
		t.Fatalf("after drain: %+v", r)
	}
}

func TestGovernorForceSuspendKillsAtOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.reconcile(t)
	if err := h.m.Suspend("r1", protocol.ReasonMemoryPressure, true); err != nil {
		t.Fatal(err)
	}
	h.m.Wait()
	if h.engine.count("kill r1") != 1 {
		t.Fatalf("not killed: %v", h.engine.calls)
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonMemoryPressure {
		t.Fatalf("after force: %+v", r)
	}
}

func TestGovernorCannotTouchManualOrOtherHolds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	manual := runnerSpec("r2")
	manual.ManualOff = true
	h.deploy(t, 1, runnerSpec("r1"), manual)
	cases := []struct {
		name   string
		call   func() error
		target error
	}{
		{"unknown runner", func() error { return h.m.Suspend("zz", protocol.ReasonCPUPressure, false) }, ErrNotGoverned},
		{"manual off", func() error { return h.m.Suspend("r2", protocol.ReasonCPUPressure, false) }, ErrNotGoverned},
		{"not a governor reason", func() error { return h.m.Suspend("r1", protocol.ReasonManual, false) }, ErrNotGoverned},
		{"resume without hold", func() error { return h.m.Resume("r1", protocol.ReasonCPUPressure) }, ErrNotGoverned},
	}
	for _, c := range cases {
		if err := c.call(); !errors.Is(err, c.target) {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
	// Stopped by hand: the governor's resume does not start it.
	h.action(t, "a1", "r1", protocol.OpStop)
	if err := h.m.Resume("r1", protocol.ReasonManual); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("resumed a manual stop: %v", err)
	}
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("suspend over a manual hold: %v", err)
	}
	// Suspended by the governor, then stopped by hand: the manual stop wins.
	h.action(t, "a2", "r1", protocol.OpStart)
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); err != nil {
		t.Fatal(err)
	}
	h.action(t, "a3", "r1", protocol.OpStop)
	if err := h.m.Resume("r1", protocol.ReasonCPUPressure); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("governor resumed over a manual stop: %v", err)
	}
}

func TestRecordedDecisionsGoOutWithTheStatus(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.m.Record(protocol.GovernorDecision{ID: "gov-1", At: 1, RunnerID: "r1", Action: protocol.DecisionSuspend,
		Reason: protocol.ReasonCPUPressure, Detail: "cpu 95% > 85%"})
	s := h.status(t)
	if len(s.Decisions) != 1 || s.Decisions[0].ID != "gov-1" {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
	if s := h.status(t); len(s.Decisions) != 0 {
		t.Fatalf("sent twice: %+v", s.Decisions)
	}
}

func TestForceSuspendUpgradesADrainAndSkipsAHoldLiftedMeanwhile(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.reconcile(t)
	// Held while an operation runs: the force stop waits for the lock; the hold is lifted before it gets it.
	l := h.m.runnerLock("r1")
	l.Lock()
	if err := h.m.Suspend("r1", protocol.ReasonMemoryPressure, true); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Resume("r1", protocol.ReasonMemoryPressure); err != nil {
		t.Fatal(err)
	}
	l.Unlock()
	h.m.Wait()
	if h.engine.count("kill r1") != 0 {
		t.Fatalf("killed after the hold was lifted: %v", h.engine.calls)
	}
	// A runner already held by the governor (draining its job) can be force stopped in a critical state.
	if err := h.m.Suspend("r1", protocol.ReasonMemoryPressure, false); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("a second graceful suspend: %v", err)
	}
	if err := h.m.Suspend("r1", protocol.ReasonMemoryPressure, true); err != nil {
		t.Fatal(err)
	}
	h.m.Wait()
	if h.engine.count("kill r1") != 1 {
		t.Fatalf("not killed: %v", h.engine.calls)
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonMemoryPressure {
		t.Fatalf("after force: %+v", r)
	}
}

func TestResumeRefusesARunnerItsSpecKeepsOff(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); err != nil {
		t.Fatal(err)
	}
	off := runnerSpec("r1")
	off.Desired = protocol.DesiredDisabled
	h.deploy(t, 2, off)
	if err := h.m.Resume("r1", protocol.ReasonCPUPressure); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("resume of a disabled runner: %v", err)
	}
}
