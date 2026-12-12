package app

import (
	"context"
	"log/slog"
	"slices"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Installing an AI CLI on a runner from the panel (KIN-290, KB KIN-A-18): the Owner names one of the listed CLIs, the
// runner knows where it comes from. Progress is only held in memory (CLIStatuses); requests and outcomes are stored and
// audited.

// Audit kinds of CLI installs.
const (
	KindCLIInstallRequested = "runners.cli_install_requested"
	KindCLIInstallResult    = "runners.cli_install_result"
)

// CLIInstallLog keeps the installs the Control Plane asked for; every method joins the caller's transaction.
type CLIInstallLog interface {
	RecordCLIInstall(ctx context.Context, i domain.CLIInstall) error
	// CLIInstall is the request requestID of runnerID; nil when it was never sent to that runner.
	CLIInstall(ctx context.Context, runnerID, requestID string) (*domain.CLIInstall, error)
	// LatestCLIInstalls is each runner's latest request since since; runnerID "" for all runners.
	LatestCLIInstalls(ctx context.Context, runnerID string, since time.Time) (map[string]domain.CLIInstall, error)
	// FinishCLIInstall records the first outcome of a request.
	FinishCLIInstall(ctx context.Context, i domain.CLIInstall) error
}

// CLIInstalls implements the use cases.
type CLIInstalls struct {
	Runners  UsageRunners
	Commands UsageCommands // the command channel; it refuses runners that did not advertise cli.install (KIN-231)
	Caps     RunnerCapabilities
	Online   func(runnerID string) bool
	Statuses *CLIStatuses
	Log      CLIInstallLog
	Tx       TxRunner
	Audit    AuditLog
	NewID    func() string
	Now      func() time.Time
	Logger   *slog.Logger
}

// Check refuses an install that cannot start: not the Owner, not a listed CLI, a runner that is not approved, not online
// or does not offer it, a CLI its owner installed, or another install still running. Run it before the step-up, so a
// refusal does not use up the grant.
func (c *CLIInstalls) Check(ctx context.Context, actor auth.Principal, runnerID, cli string) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	if !slices.Contains(protocol.InstallableCLIs(), cli) {
		return domain.ErrUnknownCLI
	}
	r, err := c.Runners.Runner(ctx, runnerID)
	if err != nil {
		return err
	}
	if r.Status != domain.StatusApproved {
		return domain.ErrInvalidTransition
	}
	caps, err := c.Caps.RunnerCapabilities(ctx, runnerID)
	if err != nil {
		return err
	}
	if caps == nil || !protocol.SupportsCommand(caps.Commands, protocol.CommandCLIInstall) {
		return &protocol.UnsupportedCommandError{RunnerID: runnerID, Kind: protocol.CommandCLIInstall}
	}
	if !c.Online(runnerID) {
		return domain.ErrRunnerOffline
	}
	if st, ok := c.Statuses.Latest(runnerID); ok && slices.ContainsFunc(st.Status.CLIs, func(s protocol.CLIState) bool {
		return s.Name == cli && s.Installed && !s.Managed
	}) {
		return domain.ErrCLIInstalled // the runner checks it again itself
	}
	now := c.Now()
	latest, err := c.Log.LatestCLIInstalls(ctx, runnerID, now.Add(-domain.CLIInstallWindow))
	if err != nil {
		return err
	}
	if l, ok := latest[runnerID]; ok && l.Pending(now) {
		return domain.ErrCLIInstallRunning
	}
	return nil
}

// Request asks a runner to install cli, or to update the copy it installed. Owner only (the HTTP layer adds the
// step-up); audited in the same transaction as the command.
func (c *CLIInstalls) Request(ctx context.Context, actor auth.Principal, runnerID, cli string) (domain.CLIInstall, error) {
	i := domain.CLIInstall{RequestID: c.NewID(), RunnerID: runnerID, CLI: cli, RequestedAt: c.Now()}
	err := c.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := c.Check(ctx, actor, runnerID, cli); err != nil { // again, in the transaction: never two at once
			return err
		}
		if err := c.Commands.Send(ctx, runnerID, "cli-install/"+i.RequestID, protocol.CommandCLIInstall,
			protocol.CLIInstall{RequestID: i.RequestID, CLI: cli}); err != nil {
			return err
		}
		if err := c.Log.RecordCLIInstall(ctx, i); err != nil {
			return err
		}
		return c.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindCLIInstallRequested,
			Subject: runnerSubject(runnerID), Details: map[string]string{"request": i.RequestID, "cli": cli}})
	})
	if err != nil {
		return domain.CLIInstall{}, err
	}
	return i, nil
}

// Observe records and audits the outcome in a runner's report, once: the runner repeats its last one. One that was never
// asked for, or names another CLI, is only logged.
func (c *CLIInstalls) Observe(ctx context.Context, runnerID string, s protocol.CLIInstallState) error {
	if !s.Ended() {
		return nil
	}
	// The runner repeats its last outcome with every status: no transaction (SQLite has one writer) for a known one.
	if i, err := c.Log.CLIInstall(ctx, runnerID, s.RequestID); err != nil || i != nil && i.FinishedAt != nil {
		return err
	}
	return c.Tx.InTx(ctx, func(ctx context.Context) error {
		i, err := c.Log.CLIInstall(ctx, runnerID, s.RequestID)
		if err != nil {
			return err
		}
		if i == nil || i.CLI != s.CLI {
			c.Logger.Warn("a runner reported a CLI install it was not asked for", "runner", runnerID, "request", s.RequestID)
			return nil
		}
		if i.FinishedAt != nil {
			return nil
		}
		now := c.Now()
		i.FinishedAt, i.Version, i.Status = &now, s.Version, domain.CLIInstallInstalled
		d := map[string]string{"request": i.RequestID, "cli": i.CLI, "version": s.Version}
		if s.Phase == protocol.InstallFailed {
			i.Status, i.Code = domain.CLIInstallFailed, s.Code
			d["code"] = s.Code
		}
		d["status"] = i.Status
		if err := c.Log.FinishCLIInstall(ctx, *i); err != nil {
			return err
		}
		r, err := c.Runners.Runner(ctx, runnerID)
		if err != nil {
			return err
		}
		return c.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, r.Metadata.Hostname), Kind: KindCLIInstallResult,
			Subject: runnerSubject(runnerID), Details: d})
	})
}

// CLIInstallView is a runner's latest install as it is now: Phase is queued (not reported yet) or protocol.Install….
type CLIInstallView struct {
	domain.CLIInstall
	Phase   string
	Percent int
}

// InstallQueued: the runner has not reported on the request yet.
const InstallQueued = "queued"

// Latest is the latest install of each runner that has a recent one; runnerID "" for all runners.
func (c *CLIInstalls) Latest(ctx context.Context, runnerID string) (map[string]CLIInstallView, error) {
	now := c.Now()
	is, err := c.Log.LatestCLIInstalls(ctx, runnerID, now.Add(-domain.CLIInstallShown))
	if err != nil {
		return nil, err
	}
	out := make(map[string]CLIInstallView, len(is))
	for id, i := range is {
		v := CLIInstallView{CLIInstall: i, Phase: InstallQueued}
		switch {
		case i.FinishedAt != nil:
			v.Phase = i.Status
		case !i.Pending(now):
			v.Phase, v.Code = protocol.InstallFailed, protocol.InstallErrNoAnswer
		default:
			if r, ok := c.Statuses.Latest(id); ok && r.Status.Install != nil && r.Status.Install.RequestID == i.RequestID && !r.Status.Install.Ended() {
				v.Phase, v.Percent, v.Version = r.Status.Install.Phase, r.Status.Install.Percent, r.Status.Install.Version
			}
		}
		out[id] = v
	}
	return out, nil
}
