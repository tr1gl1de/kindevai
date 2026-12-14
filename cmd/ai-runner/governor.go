package main

import (
	"context"
	"log/slog"
	"path/filepath"

	"github.com/tr1gl1de/kindevai/internal/runner/governor/adapters/journal"
	governor "github.com/tr1gl1de/kindevai/internal/runner/governor/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
)

// newGovernor is the Resource Governor of a runner with CI workloads (KIN-215): it reads the host metrics collector
// in-process and acts only through the workload manager, so it can stop nothing but the node's managed GitHub
// runners (never third-party applications, the agent's AI sessions or the agent itself), and it runs whether or
// not the Control Plane is reachable (the policy is the last valid desired state on disk).
func newGovernor(d *datadir.Dir, node string, ci *ciWorkloads, metrics governor.Metrics, logger *slog.Logger) *governor.Governor {
	return &governor.Governor{Node: node, Metrics: metrics, Workloads: ci.manager,
		Journal: &journal.File{Path: filepath.Join(filepath.Dir(workloadsStatePath(d)), "governor-decisions.jsonl")},
		Logger:  logger.With("component", "governor")}
}

// runGovernor runs it until ctx ends.
func runGovernor(ctx context.Context, g *governor.Governor) {
	if err := g.Run(ctx); err != nil {
		slog.Default().Error("resource governor stopped", "err", err)
	}
}
