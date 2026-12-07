package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

func usageSnap(t *testing.T, runner string, pct float64, age time.Duration, received time.Time) domain.UsageSnapshot {
	t.Helper()
	reset := received.Add(time.Hour)
	s, err := domain.NewUsageSnapshot(runner, "claude", "max", []domain.UsageWindow{
		{Kind: "five_hour", UsedPercent: pct, ResetsAt: &reset, WindowMinutes: 300}, {Kind: "seven_day", UsedPercent: 3}},
		domain.UsageAllowed, "stream", int64(age/time.Second), received)
	if err != nil {
		t.Fatal(err)
	}
	s.RunnerID = runner
	return s
}

func TestUsageUpsertNeverReplacesANewerSnapshot(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	runnerWith(t, r, "r1", true)

	if ok, err := r.SaveUsage(ctx, usageSnap(t, "r1", 40, 0, t0)); err != nil || !ok {
		t.Fatalf("first save = %v, %v", ok, err)
	}
	mark := domain.UsageMark{Level: domain.UsageMarkFull, Window: "five_hour", ResetsAt: t0.Add(time.Hour)}
	if err := r.SaveUsageMarks(ctx, "r1", "claude", []domain.UsageMark{mark}); err != nil {
		t.Fatal(err)
	}
	// Received later but observed earlier (a replayed passive snapshot): ignored.
	if ok, err := r.SaveUsage(ctx, usageSnap(t, "r1", 10, 10*time.Minute, t0.Add(time.Minute))); err != nil || ok {
		t.Fatalf("older save = %v, %v", ok, err)
	}
	if ok, err := r.SaveUsage(ctx, usageSnap(t, "r1", 70, 0, t0.Add(2*time.Minute))); err != nil || !ok {
		t.Fatalf("newer save = %v, %v", ok, err)
	}
	recs, err := r.Usage(ctx, "r1")
	if err != nil || len(recs) != 1 {
		t.Fatalf("usage = %+v, %v", recs, err)
	}
	s := recs[0].Snapshot
	if s.Windows[0].UsedPercent != 70 || s.Windows[0].ResetsAt == nil || s.Windows[1].ResetsAt != nil ||
		s.Account != "max" || s.Windows[0].WindowMinutes != 300 || !s.ObservedAt.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("snapshot = %+v", s)
	}
	if len(recs[0].Marks) != 1 || !recs[0].Marks[0].ResetsAt.Equal(mark.ResetsAt) {
		t.Fatalf("marks were not kept: %+v", recs[0].Marks)
	}
	if all, err := r.Usage(ctx, ""); err != nil || len(all) != 1 {
		t.Fatalf("all = %+v, %v", all, err)
	}
}

func TestUsageOfAnUnknownRunnerIsNotFound(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	if _, err := r.SaveUsage(t.Context(), usageSnap(t, "ghost", 1, 0, t0)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
