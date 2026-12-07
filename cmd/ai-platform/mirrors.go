package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

// wireMirrors wires the runner's repository mirrors (KIN-168): per-mirror disk usage on the runner page and the
// Owner's step-up-guarded "prune unused mirrors" (mirrors.prune in the runner's command log, with only the
// repositories to keep), whose results arrive on the runner's session.
func wireMirrors(inst *bootstrap.Installation, audit *auditModule, hub *runnersapp.Hub, ch *runnersapp.Channel,
	gw *runnersgw.Handler, stepUp runnershttp.StepUpFunc, modules []server.Module, logger *slog.Logger) {
	repo := runnersdb.New(inst.DB)
	m := &runnersapp.Mirrors{Repo: repo, Runners: repo, Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, Commands: ch,
		Keep:   mirrorKeep{repos: integrationsdb.New(inst.DB), work: workflowdb.New(inst.DB)},
		Online: func(_ context.Context, id string) (bool, error) { return hub.Online(id), nil },
		Now:    time.Now, NewID: func() string { return strings.ToLower(rand.Text()) }, Logger: logger}
	for _, mod := range modules {
		if h, ok := mod.(*runnershttp.Handler); ok {
			h.Mirrors, h.StepUp = m, stepUp
		}
	}
	if gw.Messages == nil {
		gw.Messages = map[string]runnersgw.MessageFunc{}
	}
	gw.Messages[protocol.TypeMirrorsPruneResult] = func(ctx context.Context, s runnersapp.Session, env protocol.Envelope) error {
		var r protocol.MirrorsPruneResult
		if err := json.Unmarshal(env.Payload, &r); err != nil || r.PruneID == "" || len(r.PruneID) > protocol.MaxIDLen {
			return fmt.Errorf("%w: %s", protocol.ErrChannelField, env.Type)
		}
		if err := m.Record(ctx, s.RunnerID, r); err != nil {
			logger.Warn("dropping mirror prune result", "runner", s.RunnerID, "prune", r.PruneID, "err", err)
		}
		return nil
	}
}

// mirrorKeep names the repositories a runner still needs: those of its projects (integrations) and those of the
// running executions it holds a step of or is pinned in (workflow).
type mirrorKeep struct {
	repos *integrationsdb.Repository
	work  *workflowdb.Repository
}

func (k mirrorKeep) Repositories(ctx context.Context, r runners.Runner) ([]string, error) {
	var out []string
	for _, p := range r.ProjectIDs {
		rs, err := k.repos.Repositories(ctx, p)
		if err != nil {
			return nil, err
		}
		for _, x := range rs {
			out = append(out, x.FullName())
		}
	}
	busy, err := k.work.RepositoriesInUseBy(ctx, r.ID)
	if err != nil {
		return nil, err
	}
	out = append(out, busy...)
	slices.Sort(out)
	return slices.Compact(out), nil
}
