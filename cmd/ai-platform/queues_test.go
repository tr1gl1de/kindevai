package main

import (
	"context"
	"slices"
	"testing"
	"time"

	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

type dirRunners []runnersdomain.Runner

func (d dirRunners) Runners(context.Context) ([]runnersdomain.Runner, error) { return d, nil }

type dirTelemetry struct {
	runnersapp.TelemetryRepo
	tel map[string]runnersdomain.RunnerTelemetry
}

func (d dirTelemetry) Telemetry(context.Context) (map[string]runnersdomain.RunnerTelemetry, error) {
	return d.tel, nil
}

// The queues' runner directory: status first (pending, disabled, revoked), then online only with fresh heartbeats
// and a live session; the parallel-step limit is the effective one (the Owner's value capped by the runner's flag).
func TestRunnerDirectoryAvailability(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	fresh := now.Add(-5 * time.Second)
	caps := &runnersdomain.Capabilities{MaxParallelSteps: 3, Tools: []runnersdomain.Tool{{Name: "git"}, {Name: "node"}}, OS: "linux", WSL: true}
	runner := func(id string, st runnersdomain.Status) runnersdomain.Runner {
		return runnersdomain.Runner{ID: id, Status: st, Metadata: runnersdomain.Metadata{Hostname: id + ".local"},
			ProjectIDs: []string{"p1"}, MaxParallelSteps: 2}
	}
	tel := &runnersapp.Telemetry{
		Runners: dirRunners{runner("on", runnersdomain.StatusApproved), runner("nosession", runnersdomain.StatusApproved),
			runner("silent", runnersdomain.StatusApproved), runner("off", runnersdomain.StatusDisabled),
			runner("new", runnersdomain.StatusPending), runner("gone", runnersdomain.StatusRevoked)},
		Repo: dirTelemetry{tel: map[string]runnersdomain.RunnerTelemetry{
			"on": {LastHeartbeatAt: &fresh, Capabilities: caps}, "nosession": {LastHeartbeatAt: &fresh},
			"off": {LastHeartbeatAt: &fresh}}},
		Now: func() time.Time { return now },
	}
	d := runnerDirectory{tel: tel, online: func(id string) bool { return id != "nosession" }}
	got, err := d.QueueRunners(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]workflowapp.RunnerAvailability{"on": workflowapp.RunnerOnline, "nosession": workflowapp.RunnerOffline,
		"silent": workflowapp.RunnerOffline, "off": workflowapp.RunnerDisabled, "new": workflowapp.RunnerPending,
		"gone": workflowapp.RunnerRevoked}
	for _, r := range got {
		if r.Availability != want[r.ID] || r.Name != r.ID+".local" || !slices.Equal(r.ProjectIDs, []string{"p1"}) {
			t.Errorf("%s: %+v, want %s", r.ID, r, want[r.ID])
		}
	}
	if !slices.Equal(got[0].Tools, []string{"git", "node"}) || got[1].Tools != nil || got[0].OS != "linux" || !got[0].WSL { // KIN-405: the blockers name what is missing
		t.Fatalf("tools %v / %v", got[0].Tools, got[1].Tools)
	}
	if got[0].MaxParallel != 2 || len(got) != 6 {
		t.Fatalf("limit %d (owner 2, flag 3), %d runners", got[0].MaxParallel, len(got))
	}
}
