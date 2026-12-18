package main

import (
	"context"
	"database/sql"
	"log/slog"

	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// newAgentQueues serves GET /api/agent-queues (KIN-243): the scheduler's read-only projection over the workflow's
// tables and the runners' directory (status, presence and live sessions).
func newAgentQueues(d *sql.DB, wf *workflowapp.Service, tel *runnersapp.Telemetry, hub *runnersapp.Hub,
	logger *slog.Logger) *workflowhttp.QueuesHandler {
	return &workflowhttp.QueuesHandler{Logger: logger, Queues: &workflowapp.Queues{Service: wf, Repo: workflowdb.New(d),
		Runners: runnerDirectory{tel: tel, online: hub.Online}}}
}

// runnerDirectory lists every runner with its availability as the queues show it.
type runnerDirectory struct {
	tel    *runnersapp.Telemetry
	online func(runnerID string) bool
}

func (r runnerDirectory) QueueRunners(ctx context.Context) ([]workflowapp.QueueRunner, error) {
	rs, err := r.tel.Runners.Runners(ctx)
	if err != nil {
		return nil, err
	}
	pres, err := r.tel.Presence(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]workflowapp.QueueRunner, 0, len(rs))
	for _, x := range rs {
		p, seen := pres[x.ID]
		flag := 0
		var tools []string
		var goos string
		wsl := false
		if p.Capabilities != nil {
			flag, goos, wsl = p.Capabilities.MaxParallelSteps, p.Capabilities.OS, p.Capabilities.WSL
			for _, t := range p.Capabilities.Tools {
				tools = append(tools, t.Name)
			}
		}
		q := workflowapp.QueueRunner{ID: x.ID, Name: x.Metadata.Hostname, ProjectIDs: x.ProjectIDs,
			MaxParallel: runnersdomain.EffectiveMaxParallelSteps(x.MaxParallelSteps, flag, r.tel.SlotCeiling), Tools: tools, OS: goos, WSL: wsl}
		switch {
		case x.Status == runnersdomain.StatusPending:
			q.Availability = workflowapp.RunnerPending
		case x.Status == runnersdomain.StatusRevoked:
			q.Availability = workflowapp.RunnerRevoked
		case x.Status == runnersdomain.StatusDisabled:
			q.Availability = workflowapp.RunnerDisabled
		case seen && p.Availability == runnersdomain.AvailabilityOnline && r.online != nil && r.online(x.ID):
			q.Availability = workflowapp.RunnerOnline
		default:
			q.Availability = workflowapp.RunnerOffline
		}
		out = append(out, q)
	}
	return out, nil
}
