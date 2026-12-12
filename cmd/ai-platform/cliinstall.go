package main

import (
	"crypto/rand"
	"log/slog"
	"maps"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// wireCLIInstalls wires installing Claude Code and Codex on a runner from the panel (KIN-290): the Owner's request (the
// handler's step-up guards it) queues cli.install with the CLI's id, and the outcome in the runner's CLI status is recorded
// and audited.
func wireCLIInstalls(inst *bootstrap.Installation, audit *auditModule, hub *runnersapp.Hub, ch *runnersapp.Channel,
	tel *runnersapp.Telemetry, gw *runnersgw.Handler, modules []server.Module, logger *slog.Logger) {
	repo := runnersdb.New(inst.DB)
	i := &runnersapp.CLIInstalls{Runners: repo, Caps: repo, Commands: ch, Online: hub.Online, Statuses: tel.CLIs, Log: repo,
		Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, NewID: func() string { return strings.ToLower(rand.Text()) },
		Now: time.Now, Logger: logger}
	for _, mod := range modules {
		if h, ok := mod.(*runnershttp.Handler); ok {
			h.CLIInstalls = i
		}
	}
	maps.Copy(gw.Messages, runnersgw.CLIStatusMessages(tel.CLIs, i, logger))
}
