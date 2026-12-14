package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	usageapp "github.com/tr1gl1de/kindevai/internal/runner/usage/app"
)

// TestUsageWiring (KIN-141): Codex refreshes from its rollout files; Claude gets the zero-token probe only with
// --usage-probe; passive observations of the CLIs feed the heartbeat's usage.
func TestUsageWiring(t *testing.T) {
	t.Parallel()
	g := &cliagent.Agents{Adapters: map[string]*cliagent.Adapter{
		"claude": {Dialect: cliagent.Claude{}, Config: cliagent.Config{Binary: "/bin/claude", Home: "/home/r"}},
		"codex":  {Dialect: cliagent.Codex{}, Config: cliagent.Config{Binary: "/bin/codex", Home: "/home/r"}},
	}}
	tr := usageTracker(g, false, nil, slog.New(slog.DiscardHandler))
	if _, ok := tr.Refreshers["codex"].(cliagent.CodexRollout); !ok {
		t.Fatalf("codex refresher %T", tr.Refreshers["codex"])
	}
	if tr.Refreshers["claude"] != nil || len(tr.CLIs) != 2 || g.Usage == nil {
		t.Fatalf("tracker %+v", tr)
	}
	if tr = usageTracker(g, true, nil, slog.New(slog.DiscardHandler)); tr.Refreshers["claude"] == nil {
		t.Fatal("--usage-probe did not enable the probe")
	}
}

// TestWithUsageTakesOnlyItsCommand: cli.usage_refresh stops at the tracker, every other command goes on.
func TestWithUsageTakesOnlyItsCommand(t *testing.T) {
	t.Parallel()
	tr := &usageapp.Tracker{}
	var passed []string
	next := app.CommandFunc(func(_ context.Context, c protocol.Command) error { passed = append(passed, c.Kind); return nil })
	f := withUsage(tr, next)
	body, _ := json.Marshal(protocol.UsageRefresh{})
	for _, c := range []protocol.Command{{Kind: protocol.CommandUsageRefresh, Body: body}, {Kind: protocol.CommandCancel}} {
		if err := f(t.Context(), c); err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	tr.Wait()
	if len(passed) != 1 || passed[0] != protocol.CommandCancel {
		t.Fatalf("passed on %v", passed)
	}
}
