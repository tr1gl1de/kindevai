package domain

import (
	"strings"
	"testing"
	"time"
)

// KIN-216: schedules and the boot sequence go through the governor (KB KIN-A-30 §12, §13).

func offSchedule(r Runner) Runner {
	r.ScheduleOff = true
	return r
}

func TestScheduleStopsIdleAndDrainsBusyRunnersEvenWithoutMetrics(t *testing.T) {
	t.Parallel()
	s := newSim(t, offSchedule(runner("idle", 50, StateIdle)), offSchedule(runner("busy", 50, StateBusy)),
		runner("in", 50, StateIdle))
	ds := s.at(0, nil) // stopping is always safe: no metrics needed
	if got := acts(ds); !strings.HasPrefix(got, "suspend:idle:schedule,drain:busy:schedule") {
		t.Fatalf("decisions = %q", got)
	}
	if s.rs[0].Hold != HoldSchedule || s.rs[1].Hold != HoldSchedule || s.rs[2].Hold != "" {
		t.Fatalf("holds = %+v", s.rs)
	}
	want(t, s.at(15*time.Second, calm), "") // stays off, nothing repeated
}

func TestScheduleNeverOverridesManualOrResourceProtection(t *testing.T) {
	t.Parallel()
	manual := runner("manual", 50, StateStopped)
	manual.Manual = true
	s := newSim(t, offSchedule(manual), offSchedule(held("gov", 50, ReasonMemoryPressure)))
	want(t, s.at(0, calm), "")
	if s.rs[0].Hold != "" || s.rs[1].Hold != ReasonMemoryPressure {
		t.Fatalf("holds changed: %+v", s.rs)
	}
	// The window opens: the manual one stays off, the governor's resumes only after its recovery window.
	s.rs[0].ScheduleOff, s.rs[1].ScheduleOff = false, false
	want(t, s.at(time.Minute, calm), "")
	want(t, s.at(5*time.Minute, calm), "resume:gov:recovered")
}

func TestGovernorDoesNotResumeARunnerOutsideItsSchedule(t *testing.T) {
	t.Parallel()
	s := newSim(t, offSchedule(held("r", 50, ReasonCPUPressure)))
	for k := 0; k < 40; k++ {
		if ds := s.at(time.Duration(k)*15*time.Second, calm); len(ds) != 0 {
			t.Fatalf("decided %q outside the schedule", acts(ds))
		}
	}
}

func TestScheduleStartGoesThroughTheGovernor(t *testing.T) {
	t.Parallel()
	s := newSim(t, held("a", 90, HoldSchedule), held("b", 50, HoldSchedule))
	// No metrics: no start.
	ds := s.at(0, nil)
	if acts(ds) != "skip::unknown_metrics" {
		t.Fatalf("decisions = %q", acts(ds))
	}
	// Overloaded: no start.
	want(t, s.at(15*time.Second, overCPU), "")
	// Between the thresholds (not overloaded, not recovered): no start either.
	if ds := s.at(30*time.Second, middle); strings.Contains(acts(ds), "start") {
		t.Fatalf("started without resources: %q", acts(ds))
	}
	// Resources allow: one at a time, highest priority first, the startup interval between.
	d := s.at(45*time.Second, calm)
	want(t, d, "start:a:schedule")
	if d[0].Lifts != HoldSchedule {
		t.Fatalf("lifts = %q", d[0].Lifts)
	}
	want(t, s.at(60*time.Second, calm), "")
	want(t, s.at(105*time.Second, calm), "start:b:schedule")
}

func TestScheduleStartRespectsTheCIBudget(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("on", 50, StateIdle), held("off", 50, HoldSchedule))
	s.b = Budget{MemoryBytes: 3 * gib}
	ds := s.at(0, calm)
	if len(ds) != 1 || ds[0].Action != ActSkip || !strings.Contains(ds[0].Detail, "CI budget") {
		t.Fatalf("decisions = %+v", ds)
	}
}

func TestManualStartOutsideTheWindowLastsUntilTheNextBoundary(t *testing.T) {
	t.Parallel()
	s := newSim(t, offSchedule(runner("r", 50, StateIdle)))
	want(t, s.at(0, calm), "suspend:r:schedule")
	// The Owner starts it by hand: the schedule does not stop it again in this off period.
	s.rs[0].Hold, s.rs[0].State = "", StateIdle
	want(t, s.at(15*time.Second, calm), "")
	// The window opens and closes again: now the schedule stops it.
	s.rs[0].ScheduleOff = false
	want(t, s.at(30*time.Second, calm), "")
	s.rs[0].ScheduleOff = true
	want(t, s.at(45*time.Second, calm), "suspend:r:schedule")
}

func TestForgetRetriesAFailedScheduleStop(t *testing.T) {
	t.Parallel()
	g := New()
	in := Input{Now: t0, Runners: []Runner{offSchedule(runner("r", 50, StateIdle))}}
	if acts(g.Evaluate(in)) == "" {
		t.Fatal("no stop")
	}
	if ds := g.Evaluate(in); strings.Contains(acts(ds), "suspend") {
		t.Fatal("repeated")
	}
	g.Forget("r")
	if !strings.Contains(acts(g.Evaluate(in)), "suspend:r:schedule") {
		t.Fatal("not retried after Forget")
	}
}

func TestBootStartsWaitForTheSettlePeriodThenGoOneByOne(t *testing.T) {
	t.Parallel()
	s := newSim(t, held("low", 10, HoldBoot), held("top", 90, HoldBoot), held("mid", 50, HoldBoot))
	s.settle = t0.Add(2 * time.Minute)
	ds := s.at(0, calm)
	if len(ds) != 1 || ds[0].Action != ActSkip || ds[0].Reason != ReasonHostShutdown || !strings.Contains(ds[0].Detail, "settl") {
		t.Fatalf("decisions = %+v", ds)
	}
	want(t, s.at(time.Minute, calm), "") // noted once
	var got []string
	for k := 0; k <= 16; k++ {
		for _, d := range s.at(2*time.Minute+time.Duration(k)*15*time.Second, calm) {
			if d.Action != ActStart || d.Reason != ReasonHostShutdown || d.Lifts != HoldBoot {
				t.Fatalf("decision = %+v", d)
			}
			got = append(got, d.RunnerID+"@"+s.now.Sub(t0).String())
		}
	}
	if w := "top@2m0s,mid@3m0s,low@4m0s"; strings.Join(got, ",") != w {
		t.Fatalf("starts = %v, want %s", got, w)
	}
}

func TestBootStartNeedsMetricsAndNoOverload(t *testing.T) {
	t.Parallel()
	s := newSim(t, held("r", 50, HoldBoot))
	s.settle = t0
	if acts(s.at(0, nil)) != "skip::unknown_metrics" {
		t.Fatal("started without metrics")
	}
	want(t, s.at(15*time.Second, lowMem), "")
	want(t, s.at(30*time.Second, calm), "start:r:host_shutdown")
}

func TestBootHeldRunnerOutsideItsScheduleIsHeldBySchedule(t *testing.T) {
	t.Parallel()
	s := newSim(t, offSchedule(held("r", 50, HoldBoot)))
	ds := s.at(0, calm)
	want(t, ds, "suspend:r:schedule")
	if ds[0].Lifts != HoldBoot {
		t.Fatalf("lifts = %q", ds[0].Lifts)
	}
}

func TestAutoResumeOffDoesNotBlockScheduleOrBootStarts(t *testing.T) {
	t.Parallel()
	r := held("r", 50, HoldSchedule)
	r.Policy.AutoResume = false
	s := newSim(t, r)
	want(t, s.at(0, calm), "start:r:schedule")
}

func TestBootStartOverBudgetIsNotedWithAWireReason(t *testing.T) {
	t.Parallel()
	s := newSim(t, runner("on", 50, StateIdle), held("off", 50, HoldBoot))
	s.b = Budget{MemoryBytes: 3 * gib}
	ds := s.at(0, calm)
	if len(ds) != 1 || ds[0].Reason != ReasonHostShutdown {
		t.Fatalf("decisions = %+v", ds)
	}
}

// Review finding: a window that opens during the boot's stabilization period waits for it too.
func TestScheduleStartWaitsForTheBootToSettle(t *testing.T) {
	t.Parallel()
	s := newSim(t, offSchedule(held("r", 50, HoldBoot)))
	s.settle = t0.Add(2 * time.Minute)
	want(t, s.at(0, calm), "suspend:r:schedule")
	s.rs[0].ScheduleOff = false // the window opens at once
	if ds := s.at(15*time.Second, calm); strings.Contains(acts(ds), "start") {
		t.Fatalf("started before the boot settled: %q", acts(ds))
	}
	want(t, s.at(2*time.Minute, calm), "start:r:schedule")
}
