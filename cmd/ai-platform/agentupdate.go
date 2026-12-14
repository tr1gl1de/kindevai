package main

import (
	"crypto/rand"
	"log/slog"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// wireAgentUpdates wires updating runner agents from the panel (KIN-232): the Owner's step-up-guarded "Update agent"
// queues agent.update (the Control Plane's own release only) through the gated command channel, and the outcome the
// runner reports with its capabilities is audited.
func wireAgentUpdates(inst *bootstrap.Installation, audit *auditModule, ch *runnersapp.Channel, tel *runnersapp.Telemetry,
	stepUp runnershttp.StepUpFunc, modules []server.Module, logger *slog.Logger) {
	repo := runnersdb.New(inst.DB)
	u := &runnersapp.AgentUpdates{Runners: repo, Caps: repo, Commands: ch, Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service,
		Log: repo, Version: version, NewID: func() string { return strings.ToLower(rand.Text()) }, Logger: logger}
	tel.AgentUpdates = u
	for _, mod := range modules {
		if h, ok := mod.(*runnershttp.Handler); ok {
			h.AgentUpdates = u
			if h.StepUp == nil {
				h.StepUp = stepUp
			}
		}
	}
}
