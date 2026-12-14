package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// newRunnerGateway wires the runner WebSocket endpoint (KIN-19). hub is shared with the runners service, so
// disable/revoke close live connections; plainPeers are extra "this host" peers for plain ws://.
func newRunnerGateway(inst *bootstrap.Installation, hub *runnersapp.Hub, tel *runnersapp.Telemetry, plainPeers []netip.Prefix,
	audiences []string, logger *slog.Logger) *runnersgw.Handler {
	return &runnersgw.Handler{
		Gateway: &runnersapp.Gateway{Runners: runnersdb.New(inst.DB), Hub: hub, Rand: rand.Reader, Now: time.Now,
			NewID: rand.Text, Logger: logger},
		// Reconnects back off from 1s to 60s, so 30 attempts a minute per address leaves room for NAT-shared runners.
		Limiter: ratelimit.New(ratelimit.Config{Burst: 30, Every: 2 * time.Second, MaxKeys: 10_000}, time.Now),
		Config:  runnersgw.Config{PlainPeers: plainPeers, Audiences: audiences},
		// KIN-20 heartbeat, capabilities, storage; KIN-209 runner.metrics (which also grants "metrics"); KIN-281
		// runner.cli.status (grants "cli_status").
		Messages: mergeMessages(runnersgw.TelemetryMessages(tel, time.Now, logger), runnersgw.MetricsMessages(tel.Metrics, logger),
			runnersgw.CLIStatusMessages(tel.CLIs, nil, logger)),
		Logger: logger,
	}
}

// newTelemetry wires runner liveness, capabilities and storage metrics (KIN-20); alerts go through the outbox.
func newTelemetry(inst *bootstrap.Installation, msg *messagingModule, logger *slog.Logger) *runnersapp.Telemetry {
	repo := runnersdb.New(inst.DB)
	return &runnersapp.Telemetry{Repo: repo, Runners: repo, Tx: db.Transactor{DB: inst.DB}, Outbox: msg.Outbox, Now: time.Now,
		Logger: logger, Metrics: &runnersapp.NodeMetrics{Repo: repo, Runners: repo, Now: time.Now},
		CLIs: &runnersapp.CLIStatuses{Now: time.Now}}
}

// mergeMessages joins gateway message sets; each type belongs to one set.
func mergeMessages(sets ...map[string]runnersgw.MessageFunc) map[string]runnersgw.MessageFunc {
	out := map[string]runnersgw.MessageFunc{}
	for _, s := range sets {
		maps.Copy(out, s)
	}
	return out
}

// startTelemetry runs the unreachable sweep, the Control Plane's own storage metrics (its data directory) and the
// history purge until ctx ends; the returned stop waits for the loop.
func startTelemetry(ctx context.Context, tel *runnersapp.Telemetry, dataDir string) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tel.Run(ctx, func() ([]runners.Volume, error) {
			u, err := diskusage.Stat(dataDir)
			if err != nil {
				return nil, err
			}
			v, err := runners.NewVolume(u.MountPoint, runners.RoleData, dataDir, u.TotalBytes, u.AvailableBytes, u.FreeBytes, time.Now())
			if err != nil {
				return nil, err
			}
			return []runners.Volume{v}, nil
		})
	}()
	return func() { cancel(); <-done }
}

// parseAudiences turns --public-url into the runner audiences (normalized origins); empty means "from the request".
func parseAudiences(s string) ([]string, error) {
	var out []string
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		u, err := url.Parse(f)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("public-url %q: want an absolute http(s) origin", f)
		}
		out = append(out, protocol.Audience(u.Scheme == "https", u.Host))
	}
	return out, nil
}

// wireRunnerInstall gives the runners API what the install command in Add runner needs (KIN-266): the public address
// and this build's release.
func wireRunnerInstall(modules []server.Module, publicURL, version string) error {
	for _, m := range modules {
		if h, ok := m.(*runnershttp.Handler); ok {
			h.Install = runnersapp.NewInstallInfo(taskLinkBase(publicURL), version, kindevai.InstallScript)
			return nil
		}
	}
	return errors.New("runner install command: the runners module is not wired")
}
