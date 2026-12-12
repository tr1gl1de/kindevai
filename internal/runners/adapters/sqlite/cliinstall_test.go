package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

func TestCLIInstallLog(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	runnerWith(t, r, "r1", true)
	runnerWith(t, r, "r2", true)
	ctx := t.Context()
	for _, i := range []domain.CLIInstall{
		{RequestID: "old", RunnerID: "r1", CLI: "codex", RequestedAt: t0.Add(-100 * 24 * time.Hour)},
		{RequestID: "q1", RunnerID: "r1", CLI: "codex", RequestedAt: t0},
		{RequestID: "q2", RunnerID: "r1", CLI: "claude", RequestedAt: t0}, // the same millisecond: the later one wins
		{RequestID: "q3", RunnerID: "r2", CLI: "codex", RequestedAt: t0.Add(time.Minute)},
	} {
		if err := r.RecordCLIInstall(ctx, i); err != nil {
			t.Fatal(err)
		}
	}
	if i, err := r.CLIInstall(ctx, "r1", "old"); i != nil || err != nil {
		t.Fatalf("kept for ever: %+v, %v", i, err)
	}
	if i, err := r.CLIInstall(ctx, "r2", "q1"); i != nil || err != nil {
		t.Fatalf("another runner's request: %+v, %v", i, err)
	}
	all, err := r.LatestCLIInstalls(ctx, "", t0)
	if err != nil || len(all) != 2 || all["r1"].RequestID != "q2" || all["r1"].CLI != "claude" || all["r2"].RequestID != "q3" {
		t.Fatalf("latest %+v, %v", all, err)
	}
	if one, err := r.LatestCLIInstalls(ctx, "r1", t0.Add(time.Second)); err != nil || len(one) != 0 {
		t.Fatalf("before since: %+v, %v", one, err)
	}
	at := t0.Add(2 * time.Minute)
	done := domain.CLIInstall{RequestID: "q2", RunnerID: "r1", Status: domain.CLIInstallInstalled, Version: "2.1.400", FinishedAt: &at}
	if err := r.FinishCLIInstall(ctx, done); err != nil {
		t.Fatal(err)
	}
	later := at.Add(time.Hour)
	if err := r.FinishCLIInstall(ctx, domain.CLIInstall{RequestID: "q2", RunnerID: "r1", Status: domain.CLIInstallFailed, Code: "internal", FinishedAt: &later}); err != nil {
		t.Fatal(err)
	}
	if i, err := r.CLIInstall(ctx, "r1", "q2"); err != nil || i.Status != "installed" || i.Version != "2.1.400" || i.Code != "" || !i.FinishedAt.Equal(at) {
		t.Fatalf("the first outcome stays: %+v, %v", i, err)
	}
}
