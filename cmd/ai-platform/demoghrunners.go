package main

import (
	"fmt"
	"time"

	ghrunnersdb "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	ghrunnersapp "github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	ghrunners "github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// demoGHRunner is one GitHub Actions runner of the demo (KIN-219): its server, repository and last reported state.
type demoGHRunner struct {
	ID, Host, Repo     string
	Actual, Reason     string
	Detail             string
	ManualOff          bool
	CPUMillis          int64
	MemoryBytes        int64
	CPUPercent         float64 // 0 with MemUsed 0: no usage reported
	MemUsed            int64
	Priority           int
	Labels             []string
	ReportedAgo        time.Duration
	RegistrationLost   bool
	NotRegisteredYet   bool
	GitHubRunnerNumber int64
}

const demoGB = int64(1_000_000_000)

// demoRepoIDs are the demo repositories' GitHub ids (stable, as GitHub's are), in a fixed order: the seed repeats.
var demoRepoIDs = []struct {
	Name string
	ID   int64
}{
	{"acme-payments/payments-api", 81_204_117}, {"acme-payments/checkout-web", 81_204_118},
	{"atlas-mobile/atlas-app", 79_660_031}, {"nimbus-data/ingest-pipeline", 80_115_902},
}

func demoRepoID(name string) int64 {
	for _, r := range demoRepoIDs {
		if r.Name == name {
			return r.ID
		}
	}
	return 0
}

var demoGHRunners = []demoGHRunner{
	{ID: "demoghbuild2aaab", Host: "build-01", Repo: "acme-payments/payments-api", Actual: protocol.ActualBusy, CPUMillis: 4000,
		MemoryBytes: 8 * demoGB, CPUPercent: 31.4, MemUsed: 5_200_000_000, Priority: 80, Labels: []string{"self-hosted", "linux", "x64", "go"},
		ReportedAgo: time.Minute, GitHubRunnerNumber: 41},
	{ID: "demoghbuild2aaac", Host: "build-01", Repo: "acme-payments/payments-api", Actual: protocol.ActualIdle, CPUMillis: 4000,
		MemoryBytes: 8 * demoGB, CPUPercent: 0.6, MemUsed: 610_000_000, Priority: 80, Labels: []string{"self-hosted", "linux", "x64", "go"},
		ReportedAgo: time.Minute, GitHubRunnerNumber: 42},
	{ID: "demoghbuild2aaad", Host: "build-01", Repo: "acme-payments/checkout-web", Actual: protocol.ActualIdle, CPUMillis: 2000,
		MemoryBytes: 4 * demoGB, CPUPercent: 0.4, MemUsed: 480_000_000, Priority: 60, Labels: []string{"self-hosted", "linux", "node"},
		ReportedAgo: time.Minute, GitHubRunnerNumber: 43},
	{ID: "demoghbuild2aaae", Host: "build-01", Repo: "nimbus-data/ingest-pipeline", Actual: protocol.ActualSuspended,
		Reason: protocol.ReasonMemoryPressure, Detail: "MemAvailable 11% < 20% for 2m", CPUMillis: 2000, MemoryBytes: 6 * demoGB,
		Priority: 30, Labels: []string{"self-hosted", "linux", "python"}, ReportedAgo: time.Minute, GitHubRunnerNumber: 17},
	{ID: "demoghbuild2aaaf", Host: "build-01", Repo: "atlas-mobile/atlas-app", Actual: protocol.ActualDisabled,
		Reason: protocol.ReasonManual, ManualOff: true, CPUMillis: 2000, MemoryBytes: 4 * demoGB, Priority: 50,
		Labels: []string{"self-hosted", "linux", "node"}, ReportedAgo: time.Minute, GitHubRunnerNumber: 9},
	{ID: "demoghwinws2aaab", Host: "win-ws-07", Repo: "atlas-mobile/atlas-app", Actual: ghrunners.ActualOffline,
		Reason: protocol.ReasonConnectivity, CPUMillis: 2000, MemoryBytes: 4 * demoGB, Priority: 40,
		Labels: []string{"self-hosted", "linux", "wsl"}, ReportedAgo: 5 * time.Hour, GitHubRunnerNumber: 12},
	{ID: "demoghwinws2aaac", Host: "win-ws-07", Repo: "acme-payments/checkout-web", Actual: protocol.ActualFailed,
		Reason: protocol.ReasonImagePullFailed, Detail: "manifest unknown: ghcr.io/acme/runner:2.320", CPUMillis: 2000,
		MemoryBytes: 4 * demoGB, Priority: 40, Labels: []string{"self-hosted", "linux", "wsl"}, ReportedAgo: 5*time.Hour + 10*time.Minute,
		NotRegisteredYet: true},
}

// ghRunners stores the demo's GitHub runners as their servers last reported them, and the governor's decisions on
// build-01 that suspended one of them (KIN-219). No agent runs in the demo: the states stay as seeded.
func (s *demoSeeder) ghRunners(now time.Time) error {
	repo := ghrunnersdb.New(s.inst.DB)
	created := now.Add(-9 * day)
	for _, x := range demoRepoIDs {
		if err := repo.SaveRepository(s.ctx, ghrunners.Repository{ID: x.ID, InstallationID: 5_120_334, FullName: x.Name, Private: true,
			SyncedAt: now.Add(-3 * time.Minute)}); err != nil {
			return err
		}
	}
	for _, g := range demoGHRunners {
		node, ok := s.runnerIDs[g.Host]
		if !ok {
			return fmt.Errorf("GitHub runner %s: no demo server %s", g.ID, g.Host)
		}
		reported := now.Add(-g.ReportedAgo)
		usage := ""
		if g.MemUsed > 0 {
			usage = fmt.Sprintf(`{"cpuPercent":%g,"memoryBytes":%d}`, g.CPUPercent, g.MemUsed)
		}
		r := ghrunners.Runner{ID: g.ID, NodeID: node, Name: ghrunners.RunnerName(g.Host, g.ID),
			Repo: ghrunners.Repository{ID: demoRepoID(g.Repo), InstallationID: 5_120_334, FullName: g.Repo},
			Spec: ghrunners.Spec{Labels: g.Labels, Image: ghrunnersapp.DefaultImage,
				SidecarImage: ghrunnersapp.DefaultSidecarImage, // dind, as Deploy stores it (KIN-221: apply refuses unpinned images)
				Resources:    ghrunners.Resources{CPUMillis: g.CPUMillis, MemoryBytes: g.MemoryBytes, CPUWeight: 100},
				Priority:     g.Priority, DrainTimeoutSec: 3600},
			Desired: ghrunners.DesiredEnabled, ManualOff: g.ManualOff, Registration: ghrunners.RegistrationRegistered,
			GitHubRunnerID: g.GitHubRunnerNumber,
			Status: ghrunners.Status{Actual: g.Actual, Reason: g.Reason, ReasonDetail: g.Detail, ChangedAt: &reported,
				ReportedAt: &reported, UsageJSON: usage},
			CreatedBy: s.owner.UserID, CreatedAt: created, UpdatedAt: reported}
		if g.NotRegisteredYet {
			r.Registration, r.GitHubRunnerID = ghrunners.RegistrationPending, 0
		}
		if err := repo.CreateRunner(s.ctx, r); err != nil {
			return fmt.Errorf("GitHub runner %s: %w", g.ID, err)
		}
	}
	build := s.runnerIDs["build-01"]
	for _, d := range []ghrunnersapp.Decision{
		{ID: "d-0001", At: now.Add(-6 * time.Hour), Action: protocol.DecisionSkip, Reason: protocol.ReasonUnknownMetrics,
			Detail: "no metrics for 45s after restart"},
		{ID: "d-0002", RunnerID: "demoghbuild2aaae", At: now.Add(-26 * time.Minute), Action: protocol.DecisionSuspend,
			Reason: protocol.ReasonMemoryPressure, Detail: "MemAvailable 11% < 20% for 2m"},
		{ID: "d-0003", RunnerID: "demoghbuild2aaae", At: now.Add(-3 * time.Hour), Action: protocol.DecisionResume,
			Reason: protocol.ReasonRecovered, Detail: "CPU 22%, MemAvailable 41% for 5m"},
	} {
		d.NodeID, d.ReceivedAt = build, d.At.Add(time.Second)
		if _, err := repo.RecordDecision(s.ctx, d); err != nil {
			return err
		}
	}
	return nil
}
