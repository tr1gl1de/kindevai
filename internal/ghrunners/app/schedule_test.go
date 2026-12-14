package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-216: server-level and per-runner schedules and the on_boot policy reach the agent in workloads.apply.

func weekdays() *protocol.Schedule {
	return &protocol.Schedule{Timezone: "Europe/Berlin",
		Windows: []protocol.ScheduleWindow{{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "08:00", Stop: "20:00"}}}
}

func TestNodeScheduleAndOnBootGoToTheAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	v, err := f.svc.Schedule(t.Context(), owner, "nodea")
	if err != nil || v.Schedule != nil || v.OnBoot != protocol.OnBootRespectPolicy {
		t.Fatalf("default schedule %+v %v", v, err)
	}
	if v, err = f.svc.SetSchedule(t.Context(), owner, "nodea", weekdays(), protocol.OnBootStayOff); err != nil {
		t.Fatal(err)
	}
	if v.Schedule == nil || v.Schedule.Timezone != "Europe/Berlin" || v.OnBoot != protocol.OnBootStayOff {
		t.Fatalf("view %+v", v)
	}
	a := f.cmds.applies(t, "nodea")
	if len(a) != 1 || a[0].Schedule == nil || len(a[0].Schedule.Windows) != 1 || a[0].OnBoot != protocol.OnBootStayOff {
		t.Fatalf("apply %+v", a)
	}
	if f.audit.count(KindScheduleChanged) != 1 {
		t.Fatal("not audited")
	}
	// Clearing it: always on again, default boot policy.
	if _, err := f.svc.SetSchedule(t.Context(), owner, "nodea", nil, ""); err != nil {
		t.Fatal(err)
	}
	a = f.cmds.applies(t, "nodea")
	if last := a[len(a)-1]; last.Schedule != nil || last.OnBoot != "" {
		t.Fatalf("cleared apply %+v", last)
	}
}

func TestScheduleValidation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var ve *domain.ValidationError
	bad := &protocol.Schedule{Timezone: "Mars/Olympus", Windows: weekdays().Windows}
	if _, err := f.svc.SetSchedule(t.Context(), owner, "nodea", bad, ""); !errors.As(err, &ve) || ve.Field != "schedule" {
		t.Fatalf("bad zone: %v", err)
	}
	cross := &protocol.Schedule{Timezone: "UTC", Windows: []protocol.ScheduleWindow{{Days: []string{"fri"}, Start: "22:00", Stop: "06:00"}}}
	if _, err := f.svc.SetSchedule(t.Context(), owner, "nodea", cross, ""); err != nil {
		t.Fatalf("a window across midnight is valid: %v", err)
	}
	if _, err := f.svc.SetSchedule(t.Context(), owner, "nodea", nil, "sometimes"); !errors.As(err, &ve) || ve.Field != "onBoot" {
		t.Fatalf("bad onBoot: %v", err)
	}
	if _, err := f.svc.SetSchedule(t.Context(), member, "nodea", nil, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
}

func TestRunnerScheduleOverridesTheNodes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	night := &protocol.Schedule{Timezone: "UTC", Windows: []protocol.ScheduleWindow{{Days: protocol.Weekdays, Start: "22:00", Stop: "06:00"}}}
	x, err := f.svc.SetRunnerSchedule(t.Context(), owner, r.ID, night)
	if err != nil {
		t.Fatal(err)
	}
	if s, err := RunnerSchedule(x); err != nil || s == nil || s.Windows[0].Start != "22:00" {
		t.Fatalf("runner schedule %+v %v", s, err)
	}
	a := f.cmds.applies(t, "nodea")
	last := a[len(a)-1]
	if len(last.Runners) != 1 || last.Runners[0].Schedule == nil || last.Runners[0].Schedule.Windows[0].Stop != "06:00" {
		t.Fatalf("apply %+v", last)
	}
	if _, err := f.svc.SetRunnerSchedule(t.Context(), owner, r.ID, nil); err != nil {
		t.Fatal(err)
	}
	a = f.cmds.applies(t, "nodea")
	if a[len(a)-1].Runners[0].Schedule != nil {
		t.Fatal("override not cleared")
	}
	if _, err := f.svc.SetRunnerSchedule(t.Context(), member, r.ID, nil); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
}

func TestScheduledSuspensionRaisesNoAlert(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 1, "nodea")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualSuspended,
		Reason: protocol.ReasonSchedule})
	if n := len(f.out.topic(TopicAlertRaised)); n != 0 {
		t.Fatalf("%d alerts for a planned stop", n)
	}
}

func TestHostShutdownSuspensionRaisesNoAlert(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 1, "nodea")
	f.status(t, "nodea", 1, protocol.WorkloadRunnerStatus{ID: rs[0].ID, Actual: protocol.ActualSuspended,
		Reason: protocol.ReasonHostShutdown})
	if n := len(f.out.topic(TopicAlertRaised)); n != 0 {
		t.Fatalf("%d alerts for a reboot", n)
	}
}
