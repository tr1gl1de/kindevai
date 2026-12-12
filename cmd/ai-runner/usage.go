package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	usageapp "github.com/tr1gl1de/kindevai/internal/runner/usage/app"
)

// usageTracker wires the CLI usage limits (KIN-141, KB KIN-A-29 §4): every attempt's output is watched for the
// CLI's limit windows (passive, free); a cli.usage_refresh reads Codex's newest session rollout and, only when the
// operator allowed it (--usage-probe), runs Claude Code's zero-token `/usage`. Quota is never spent to poll. A CLI
// counts while it is installed (KIN-285). allowed refuses the probe while Claude may not use the network (KIN-289).
func usageTracker(g *cliagent.Agents, probe bool, allowed func(context.Context) error,
	logger *slog.Logger) *usageapp.Tracker {
	tr := &usageapp.Tracker{Refreshers: map[string]usageapp.Refresher{}, Logger: logger, Installed: func(cli string) bool {
		_, ok := g.Adapters[cli].Installed()
		return ok
	}}
	for name, a := range g.Adapters {
		tr.CLIs = append(tr.CLIs, name)
		switch name {
		case cliagent.Codex{}.Name():
			tr.Refreshers[name] = cliagent.NewCodexRollout(a)
		case cliagent.Claude{}.Name():
			if probe {
				tr.Refreshers[name] = &cliagent.ClaudeProbe{Adapter: a, Allowed: allowed}
			}
		}
	}
	slices.Sort(tr.CLIs)
	g.Usage = tr.Observe
	return tr
}

// withUsage lets the tracker take cli.usage_refresh before the next handler.
func withUsage(tr *usageapp.Tracker, next app.CommandFunc) app.CommandFunc {
	return func(ctx context.Context, c protocol.Command) error {
		if err := tr.Command(ctx, c); !errors.Is(err, usageapp.ErrNotUsageCommand) {
			return err
		}
		return next(ctx, c)
	}
}
