package main

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	routingapp "github.com/tr1gl1de/kindevai/internal/routing/app"
	routing "github.com/tr1gl1de/kindevai/internal/routing/domain"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireCLIUsage wires CLI usage limits (KIN-142, KB KIN-A-29 §4): heartbeats' usage snapshots are stored, the Owner's
// runner API shows them and asks for a refresh (cli.usage_refresh in the runner's command log), a used-up CLI is
// held through routing's cli_limit hold (KIN-83) until its window resets, a runner near a limit ranks lower for the
// CLI, and cli_usage_limit_hit alerts go through the outbox. notifyHigh turns on the optional ≥90% notice.
func wireCLIUsage(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, tel *runnersapp.Telemetry,
	ch *runnersapp.Channel, rt *routingapp.Service, wf *workflowapp.Service, modules []server.Module, notifyHigh bool) *runnersapp.Usage {
	repo := runnersdb.New(inst.DB)
	u := &runnersapp.Usage{Repo: repo, Runners: repo, Tx: db.Transactor{DB: inst.DB}, Outbox: msg.Outbox,
		Audit: audit.Service, Commands: ch, Holds: usageHolds{rt}, Now: time.Now, NewID: rand.Text,
		NotifyHigh: notifyHigh, Logger: tel.Logger}
	tel.Usage = u
	for _, m := range modules {
		if h, ok := m.(*runnershttp.Handler); ok {
			h.Usage = u
		}
	}
	wf.Agents = workflowRouter{svc: rt, usage: u}
	return u
}

// usageHolds holds a used-up CLI with routing's existing rate-limit hold (no new blocking path).
type usageHolds struct{ svc *routingapp.Service }

func (h usageHolds) HoldCLI(ctx context.Context, runnerID, cli string, until time.Time, reason string) error {
	_, err := h.svc.CoolDown(ctx, runnerID, cli, routing.CauseRateLimit, until, reason)
	return err
}

// startCLIUsage resolves usage alerts after their window reset until ctx ends.
func startCLIUsage(ctx context.Context, u *runnersapp.Usage) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); u.Run(ctx) }()
	return func() { cancel(); <-done }
}
