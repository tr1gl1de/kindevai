package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-216: the boot sequence and the schedule's holds (KB KIN-A-30 §12/§13, KIN-A-31 §3.9/§3.10).

// powerCycle is a host reboot without the agent seeing it (power loss, kill -9 then reboot): the containers are
// stopped (restart policy no), the boot id changes, and a new agent opens the same state.
func (h *harness) powerCycle(t *testing.T, boot string) {
	t.Helper()
	h.engine.mu.Lock()
	for _, b := range h.engine.boxes {
		b.running, b.worker = false, false
	}
	h.engine.mu.Unlock()
	h.boot = boot
	h.m = h.manager(t)
}

func (h *harness) startCount(id string) int { return h.engine.count("start " + id) }

func bootHarness(t *testing.T, onBoot string, runners ...protocol.WorkloadRunner) *harness {
	t.Helper()
	h := newHarness(t)
	h.boot = "boot-1"
	h.m = h.manager(t)
	a := apply(1, runners...)
	a.OnBoot = onBoot
	if err := h.m.Apply(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	return h
}

func TestFirstBootIDIsRecordedWithoutHoldingRunners(t *testing.T) {
	t.Parallel()
	h := newHarness(t) // an agent from before KIN-216: no boot id stored
	h.deploy(t, 1, runnerSpec("r1"))
	h.boot = "boot-1"
	h.m = h.manager(t)
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle || !h.engine.box("r1").running {
		t.Fatalf("an upgrade must not stop runners: %+v", r)
	}
	if _, ok := h.m.Governed(); !ok {
		t.Fatal("not governed")
	}
	if g, _ := h.m.Governed(); !g.SettleUntil.IsZero() {
		t.Fatalf("settle = %v", g.SettleUntil)
	}
}

func TestAgentRestartWithoutRebootAdoptsRunningRunners(t *testing.T) {
	t.Parallel()
	h := bootHarness(t, "", runnerSpec("r1"))
	starts := h.startCount("r1")
	h.m = h.manager(t) // kill -9 and systemd restart: same boot id, containers still run
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle || h.startCount("r1") != starts {
		t.Fatalf("runner = %+v, starts %d → %d", r, starts, h.startCount("r1"))
	}
}

func TestRebootRespectPolicyHoldsRunnersUntilTheGovernorStartsThem(t *testing.T) {
	t.Parallel()
	h := bootHarness(t, "", runnerSpec("r1"), runnerSpec("r2"), runnerSpec("r3"))
	h.action(t, "a1", "r2", protocol.OpStop) // manual off
	if err := h.m.Suspend("r3", protocol.ReasonMemoryPressure, false); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	before := h.clock.Now()
	h.cp.mu.Lock()
	h.cp.down = true // the Control Plane is unreachable after the reboot
	h.cp.mu.Unlock()
	h.powerCycle(t, "boot-2")
	h.reconcile(t)
	for _, id := range []string{"r1", "r2", "r3"} {
		if h.engine.box(id).running {
			t.Fatalf("%s started right after the boot", id)
		}
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonHostShutdown {
		t.Fatalf("r1 = %+v", r)
	}
	if r := h.runner(t, "r2"); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual {
		t.Fatalf("manual off lost: %+v", r)
	}
	if r := h.runner(t, "r3"); r.Reason != protocol.ReasonMemoryPressure {
		t.Fatalf("the governor's hold lost: %+v", r)
	}
	g, _ := h.m.Governed()
	if want := before.Add(DefaultBootSettle); !g.SettleUntil.Equal(want) {
		t.Fatalf("settle until %v, want %v", g.SettleUntil, want)
	}
	holds := map[string]string{}
	for _, r := range g.Runners {
		holds[r.Spec.ID] = r.Hold
	}
	if holds["r1"] != HoldBoot || holds["r2"] != HoldManual || holds["r3"] != protocol.ReasonMemoryPressure {
		t.Fatalf("holds = %v", holds)
	}
	// The governor lifts the boot hold: the runner starts.
	if err := h.m.Resume("r1", HoldBoot); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle || !h.engine.box("r1").running {
		t.Fatalf("r1 after the start = %+v", r)
	}
	// A second agent restart in the same boot does not hold again.
	h.m = h.manager(t)
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("held again without a reboot: %+v", r)
	}
}

func TestRebootStayOffKeepsRunnersOffUntilStartedByHand(t *testing.T) {
	t.Parallel()
	h := bootHarness(t, protocol.OnBootStayOff, runnerSpec("r1"))
	h.powerCycle(t, "boot-2")
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonHostShutdown ||
		h.engine.box("r1").running {
		t.Fatalf("r1 = %+v", r)
	}
	if err := h.m.Resume("r1", HoldBoot); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("the governor lifted a stay_off hold: %v", err)
	}
	h.action(t, "a1", "r1", protocol.OpStart)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("manual start = %+v", r)
	}
}

func TestRebootResumeHoldsEveryRunnerForTheSequencedStartButNotManualOnes(t *testing.T) {
	t.Parallel()
	off := runnerSpec("r2")
	off.ManualOff = true
	h := bootHarness(t, protocol.OnBootResume, runnerSpec("r1"), off)
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	h.powerCycle(t, "boot-2")
	g, _ := h.m.Governed()
	holds := map[string]string{}
	for _, r := range g.Runners {
		holds[r.Spec.ID] = r.Hold
	}
	if holds["r1"] != HoldBoot || holds["r2"] != "" {
		t.Fatalf("holds = %v", holds)
	}
	h.reconcile(t)
	if r := h.runner(t, "r2"); r.Reason != protocol.ReasonManual || h.engine.box("r2") != nil && h.engine.box("r2").running {
		t.Fatalf("manual off runner = %+v", r)
	}
}

func TestScheduleHoldDrainsAndReportsSchedule(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	if err := h.m.Suspend("r1", HoldSchedule, false); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonSchedule ||
		h.engine.box("r1").running {
		t.Fatalf("r1 = %+v", r)
	}
	// The governor cannot stack a resource hold over it, and lifts only the schedule's.
	if err := h.m.Resume("r1", protocol.ReasonCPUPressure); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("lifted another hold: %v", err)
	}
	if err := h.m.Resume("r1", HoldSchedule); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("r1 = %+v", r)
	}
}

func TestScheduleHoldReplacesOnlyABootHold(t *testing.T) {
	t.Parallel()
	h := bootHarness(t, "", runnerSpec("r1"), runnerSpec("r2"))
	h.action(t, "a1", "r2", protocol.OpStop)
	h.powerCycle(t, "boot-2")
	if err := h.m.Suspend("r1", HoldSchedule, false); err != nil {
		t.Fatalf("schedule over the boot hold: %v", err)
	}
	if err := h.m.Suspend("r2", HoldSchedule, false); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("schedule over a manual hold: %v", err)
	}
	if err := h.m.Suspend("r1", protocol.ReasonCPUPressure, false); !errors.Is(err, ErrNotGoverned) {
		t.Fatalf("resource hold over the schedule's on a stopped runner: %v", err)
	}
	g, _ := h.m.Governed()
	if g.Runners[0].Hold != HoldSchedule || g.Runners[1].Hold != HoldManual {
		t.Fatalf("holds = %+v", g.Runners)
	}
}

func TestGovernedCarriesTheSchedules(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	own := runnerSpec("r1")
	own.Schedule = &protocol.Schedule{Timezone: "UTC"}
	a := apply(1, own)
	a.Schedule = &protocol.Schedule{Timezone: "Europe/Berlin",
		Windows: []protocol.ScheduleWindow{{Days: []string{"mon"}, Start: "09:00", Stop: "18:00"}}}
	if err := h.m.Apply(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	g, _ := h.m.Governed()
	if g.Schedule == nil || g.Schedule.Timezone != "Europe/Berlin" || g.Runners[0].Spec.Schedule == nil {
		t.Fatalf("governed = %+v", g)
	}
}

// Review finding: a new schedule for a runner stopped by hand must not start it (manual > schedule).
func TestScheduleChangeDoesNotLiftAManualStop(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.action(t, "a1", "r1", protocol.OpStop)
	night := runnerSpec("r1")
	night.Schedule = &protocol.Schedule{Timezone: "UTC",
		Windows: []protocol.ScheduleWindow{{Days: protocol.Weekdays, Start: "22:00", Stop: "06:00"}}}
	h.deploy(t, 2, night)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual ||
		h.engine.box("r1").running {
		t.Fatalf("a schedule edit started a manually stopped runner: %+v", r)
	}
}

// Review finding: an agent restarted during the stabilization period (crash, kill -9) keeps the period's end.
func TestAgentRestartDuringSettleKeepsTheSettleDeadline(t *testing.T) {
	t.Parallel()
	h := bootHarness(t, "", runnerSpec("r1"))
	h.powerCycle(t, "boot-2")
	g, _ := h.m.Governed()
	until := g.SettleUntil
	if until.IsZero() {
		t.Fatal("no settle after the boot")
	}
	h.m = h.manager(t) // same boot id
	if g, _ := h.m.Governed(); !g.SettleUntil.Equal(until) {
		t.Fatalf("settle after the agent restart = %v, want %v", g.SettleUntil, until)
	}
}
