package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// TelemetrySink receives a runner's telemetry (app.Telemetry).
type TelemetrySink interface {
	Heartbeat(ctx context.Context, runnerID, session string) error
	Capabilities(ctx context.Context, runnerID, session string, c domain.Capabilities) error
	Storage(ctx context.Context, machineID, session string, vs []domain.Volume) error
	// SpaceConsumers stores a measurement with its per-mirror breakdown (KIN-168), already validated here.
	SpaceConsumers(ctx context.Context, machineID, session string, items []domain.SpaceConsumer, mirrors ...domain.Mirror) error
	// CLIUsage stores the CLI usage snapshots of a heartbeat (KIN-142).
	CLIUsage(ctx context.Context, runnerID, session string, snaps []domain.UsageSnapshot) error
}

// TelemetryMessages handles runner.heartbeat, runner.capabilities and runner.storage (KIN-20). Payloads are
// decoded leniently (unknown fields are ignored, so newer runners stay compatible) but validated strictly: an
// invalid one closes the connection with CloseProtocolError. Times are the Control Plane's clock, never the
// runner's. A failure to store valid telemetry is logged and does not close the connection.
func TelemetryMessages(sink TelemetrySink, now func() time.Time, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	stored := func(s app.Session, typ string, err error) error {
		var ve *domain.ValidationError
		if errors.As(err, &ve) {
			return err
		}
		if err != nil {
			logger.Error("storing runner telemetry", "runner", s.RunnerID, "type", typ, "err", err)
		}
		return nil
	}
	return map[string]MessageFunc{
		protocol.TypeHeartbeat: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var hb protocol.Heartbeat
			if err := decode(env.Payload, &hb); err != nil {
				return err
			}
			if err := stored(s, env.Type, sink.Heartbeat(ctx, s.RunnerID, s.ID)); err != nil || len(hb.Usage) == 0 {
				return err
			}
			// The usage snapshots (KIN-141) are optional telemetry: ones this Control Plane does not accept (e.g. a
			// newer runner's CLI) are logged and dropped, never costing the heartbeat or the connection.
			snaps, err := usageSnapshots(hb.Usage, now())
			if err != nil {
				logger.Warn("dropping runner CLI usage", "runner", s.RunnerID, "err", err)
				return nil
			}
			if err := sink.CLIUsage(ctx, s.RunnerID, s.ID, snaps); err != nil {
				logger.Error("storing runner CLI usage", "runner", s.RunnerID, "err", err)
			}
			return nil
		},
		protocol.TypeCapabilities: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var p protocol.Capabilities
			if err := decode(env.Payload, &p); err != nil {
				return err
			}
			if len(p.Tools) > domain.MaxTools {
				return fmt.Errorf("%s: too many tools", env.Type)
			}
			tools := make([]domain.Tool, 0, len(p.Tools))
			for _, t := range p.Tools {
				tools = append(tools, domain.Tool{Name: t.Name, Version: t.Version})
			}
			c, err := domain.NewCapabilities(p.OS, p.Arch, p.WSL, p.StrictEgress, tools, now())
			if err == nil {
				c, err = c.WithMaxParallelSteps(p.MaxParallelSteps)
			}
			if err == nil {
				c, err = c.WithSeededRepos(p.SeededRepos)
			}
			if err == nil { // KIN-231
				c, err = c.WithAgent(p.AgentVersion, p.Commands)
			}
			if err == nil {
				// Read as a newer runner may send them: an origin or an installable tool this release does not know
				// never costs the report (protocol.Capabilities.ToolOrigin, InstallableTools).
				origins := map[string]string{}
				for _, t := range p.Tools {
					if o := p.ToolOrigin(t.Name); o != "" {
						origins[t.Name] = o
					}
				}
				c, err = c.WithSDK(origins, p.InstallableTools())
			}
			c.Terminal = p.Terminal
			if err != nil {
				return err
			}
			if c.Update, err = updateResult(p.Update); err != nil { // KIN-232: optional; never costs the report
				logger.Warn("dropping runner agent update result", "runner", s.RunnerID, "err", err)
			}
			if w := p.Workloads; w != nil {
				if err := w.Validate(); err != nil {
					return fmt.Errorf("%s: %w", env.Type, err)
				}
				c.Workloads = &domain.WorkloadsSupport{Docker: w.Docker, DockerVersion: w.DockerVersion, CgroupV2: w.CgroupV2,
					CgroupDriver: w.CgroupDriver, PSI: w.PSI, StrictSandbox: w.StrictSandbox, Modes: w.Modes}
			}
			return stored(s, env.Type, sink.Capabilities(ctx, s.RunnerID, s.ID, c))
		},
		protocol.TypeStorage: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var p protocol.Storage
			if err := decode(env.Payload, &p); err != nil {
				return err
			}
			if len(p.Volumes) > domain.MaxVolumes {
				return fmt.Errorf("%s: too many volumes", env.Type)
			}
			at := now()
			vs := make([]domain.Volume, 0, len(p.Volumes))
			for _, v := range p.Volumes {
				if v.Role != protocol.VolumeWorkspaces && v.Role != protocol.VolumeWindowsHost { // "data" is the CP's own
					return fmt.Errorf("%s: unknown volume role", env.Type)
				}
				dv, err := domain.NewVolume(v.ID, v.Role, v.Path, v.TotalBytes, v.AvailableBytes, v.FreeBytes, at)
				if err != nil {
					return err
				}
				vs = append(vs, dv)
			}
			if err := stored(s, env.Type, sink.Storage(ctx, s.RunnerID, s.ID, vs)); err != nil || p.Consumers == nil {
				return err
			}
			// The optional measurement (KIN-55) never costs the volume report or the connection: one this Control
			// Plane does not understand (e.g. a newer runner's category) is logged and dropped.
			cs, err := consumers(p.Consumers.Items, at)
			if err != nil {
				logger.Warn("dropping runner space consumers", "runner", s.RunnerID, "err", err)
				return nil
			}
			ms, err := mirrors(p.Consumers.Mirrors, cs, at)
			if err != nil { // the categories stay; only the breakdown is dropped
				logger.Warn("dropping runner mirror sizes", "runner", s.RunnerID, "err", err)
			}
			return stored(s, env.Type, sink.SpaceConsumers(ctx, s.RunnerID, s.ID, cs, ms...))
		},
	}
}

// updateResult validates a reported self-update outcome (KIN-232); nil: none.
func updateResult(u *protocol.AgentUpdateResult) (*domain.AgentUpdateResult, error) {
	if u == nil {
		return nil, nil
	}
	if err := u.Validate(); err != nil {
		return nil, err
	}
	at, _ := time.Parse(time.RFC3339, u.At) // validated
	return &domain.AgentUpdateResult{RequestID: u.RequestID, Version: u.Version, From: u.From, Status: u.Status,
		Error: u.Error, At: at.UTC()}, nil
}

func usageSnapshots(in []protocol.UsageSnapshot, at time.Time) ([]domain.UsageSnapshot, error) {
	if len(in) > domain.MaxUsageSnapshots {
		return nil, &domain.ValidationError{Field: "usage", Code: "too_many"}
	}
	out := make([]domain.UsageSnapshot, 0, len(in))
	for _, u := range in {
		if len(u.Windows) > domain.MaxUsageWindows {
			return nil, &domain.ValidationError{Field: "usage.windows", Code: "too_many"}
		}
		ws := make([]domain.UsageWindow, 0, len(u.Windows))
		for _, w := range u.Windows {
			dw := domain.UsageWindow{Kind: w.Kind, UsedPercent: w.UsedPercent, WindowMinutes: w.WindowMinutes}
			if w.ResetsAt != "" {
				t, err := time.Parse(time.RFC3339, w.ResetsAt)
				if err != nil {
					return nil, &domain.ValidationError{Field: "usage.windows.resetsAt", Code: "format"}
				}
				dw.ResetsAt = &t
			}
			ws = append(ws, dw)
		}
		s, err := domain.NewUsageSnapshot("", u.CLI, u.Account, ws, u.Status, u.Source, u.AgeSeconds, at)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(x domain.UsageSnapshot) bool { return x.CLI == s.CLI }) {
			return nil, &domain.ValidationError{Field: "usage.cli", Code: "duplicate"}
		}
		out = append(out, s)
	}
	return out, nil
}

func consumers(items []protocol.SpaceConsumer, at time.Time) ([]domain.SpaceConsumer, error) {
	if len(items) > domain.MaxConsumers {
		return nil, &domain.ValidationError{Field: "consumers", Code: "too_many"}
	}
	cs := make([]domain.SpaceConsumer, 0, len(items))
	for _, c := range items {
		cs = append(cs, domain.SpaceConsumer(c))
	}
	if _, err := domain.NewSpaceConsumers(cs, at); err != nil {
		return nil, err
	}
	return cs, nil
}

// mirrors validates the per-mirror breakdown of a measurement (KIN-168).
func mirrors(in []protocol.MirrorUsage, cs []domain.SpaceConsumer, at time.Time) ([]domain.Mirror, error) {
	if len(in) > domain.MaxMirrors {
		return nil, &domain.ValidationError{Field: "mirrors", Code: "too_many"}
	}
	ms := make([]domain.Mirror, 0, len(in))
	for _, m := range in {
		ms = append(ms, domain.Mirror(m))
	}
	c, err := domain.NewSpaceConsumers(cs, at)
	if err == nil {
		_, err = c.WithMirrors(ms)
	}
	if err != nil {
		return nil, err
	}
	return ms, nil
}

// decode accepts a JSON object (or no payload) and ignores unknown fields.
func decode(raw json.RawMessage, v any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] != '{' {
		return fmt.Errorf("payload is not an object")
	}
	return json.Unmarshal(raw, v)
}
