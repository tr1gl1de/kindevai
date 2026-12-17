package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	clistatus "github.com/tr1gl1de/kindevai/internal/runner/clistatus/app"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/httpprobe"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
)

// cliAgents wires the AI CLI adapters (KIN-32/KIN-79), run with the runner user's HOME, where the CLI keeps its local
// login. Each CLI is looked up on the runner's PATH (absolute paths only) whenever it is used, so one installed,
// updated or removed later needs no restart (KIN-285). An assignment for a CLI the runner does not have is held with
// a reason.
func cliAgents(home string, lookPath func(string) (string, error)) *cliagent.Agents {
	g := &cliagent.Agents{Adapters: map[string]*cliagent.Adapter{}}
	for _, d := range []cliagent.Dialect{cliagent.Claude{}, cliagent.Codex{}} {
		g.Adapters[d.Name()] = &cliagent.Adapter{Dialect: d, Config: cliagent.Config{LookPath: lookPath, Home: home,
			ProxyEnv: cliagent.ProxyVars(os.Environ())}}
	}
	return g
}

// agentGitCredentials is the scope of the operator's git credentials for the tools of Claude's safe mode (KIN-495):
// mode "" or "scoped" (the default) or "operator" (the opt-out), allow the extra URL prefixes (comma-separated; returned
// canonical), base the runner's git host; warning names a base the scope cannot express.
func agentGitCredentials(mode, allow, base string) (_ cliagent.GitCredentials, warning string, _ error) {
	c := cliagent.GitCredentials{BaseURL: base, Allow: splitList(allow)}
	switch mode {
	case "", "scoped":
	case "operator":
		c.Operator = true
	default:
		return c, "", fmt.Errorf("--agent-git-credentials %q: want scoped or operator", mode)
	}
	warning, err := c.Check()
	if err != nil {
		return c, "", fmt.Errorf("--agent-git-allow: %w", err)
	}
	return c, warning, nil
}

// cliWatcher logs the AI CLIs found and every change to them (KIN-285), with the sign-in warning of one that was
// added, and signals the returned channel when the capabilities must be reported again.
func cliWatcher(g *cliagent.Agents, binaries func() map[string]clistatus.Binary, logger *slog.Logger) (*clistatus.Watcher, <-chan struct{}) {
	changed := make(chan struct{}, 1)
	return &clistatus.Watcher{Binaries: binaries, Changed: func(name string, was, now clistatus.Binary) {
		switch {
		case now.Path != "" && was.Path == "":
			logger.Info("AI CLI available", "agent", name, "path", now.Path)
			logCLILogin(name, g.Adapters[name], logger, time.Now())
		case now.Path != "":
			logger.Info("AI CLI updated", "agent", name, "path", now.Path)
		case was.Path != "":
			logger.Warn("AI CLI removed: new tasks will not use it on this runner", "agent", name, "path", was.Path)
		}
		if now.Outside != "" {
			logger.Warn("AI CLI found, but its directory is not on the PATH of this service, so tasks cannot use it; add the "+
				"directory to the service's PATH and restart the runner", "agent", name, "found", now.Outside)
		}
		if now.Path != was.Path || now.ID != was.ID {
			notify(changed)
		}
	}}, changed
}

// advertise makes rep report the capabilities again on a signal from any of the sources, until ctx ends.
func advertise(ctx context.Context, rep *app.Reporter, sources ...<-chan struct{}) {
	out := make(chan struct{}, 1)
	rep.Recheck = out
	for _, c := range sources {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-c:
					notify(out)
				}
			}
		}()
	}
}

func notify(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default: // one is pending already
	}
}

// exitCheck wires the egress address check (KIN-289): the CLIs' way out as their adapters work it out, the decision and
// the addresses of the delivered network configuration.
func exitCheck(g *cliagent.Agents, config func() (protocol.ConfigUpdate, bool, error), logger *slog.Logger) *egress.ExitCheck {
	c := &egress.ExitCheck{Config: config, CLIs: slices.Sorted(maps.Keys(g.Adapters)), Measure: (&httpprobe.Prober{}).Measure, Logger: logger}
	c.Exit = func(cli string) (egress.CLIExit, error) {
		a := g.Adapters[cli]
		if a == nil {
			return egress.CLIExit{}, errors.New("unknown CLI")
		}
		p, err := a.Exit()
		return egress.CLIExit{CLI: cli, Proxy: p, Hosts: cliagent.Providers(cli)}, err
	}
	return c
}
