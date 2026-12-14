package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Updating runner agents from the panel (KIN-232, KB KIN-A-18): the Owner asks an outdated runner to update its
// agent to the Control Plane's own release. The command carries only that version; the runner downloads and
// verifies the release itself and reports the outcome in its next capability report, which is audited.

// Audit kinds of agent updates.
const (
	KindAgentUpdateRequested = "runners.agent_update_requested"
	KindAgentUpdateResult    = "runners.agent_update_result"
)

// RunnerCapabilities reads a runner's last capability report (nil: never reported); it joins the caller's
// transaction.
type RunnerCapabilities interface {
	RunnerCapabilities(ctx context.Context, runnerID string) (*domain.Capabilities, error)
}

// AgentUpdateLog keeps the agent updates the Control Plane asked for (KIN-259); every method joins the caller's
// transaction.
type AgentUpdateLog interface {
	RecordAgentUpdate(ctx context.Context, r domain.AgentUpdateRequest) error
	// AgentUpdateRequest is the request requestID of runnerID; nil when it was never issued to that runner.
	AgentUpdateRequest(ctx context.Context, runnerID, requestID string) (*domain.AgentUpdateRequest, error)
	// PendingAgentUpdate is the runner's latest request without an outcome requested since since (nil: none).
	PendingAgentUpdate(ctx context.Context, runnerID string, since time.Time) (*domain.AgentUpdateRequest, error)
	// PendingAgentUpdates is PendingAgentUpdate of every runner that has one.
	PendingAgentUpdates(ctx context.Context, since time.Time) (map[string]domain.AgentUpdateRequest, error)
	// FinishAgentUpdate records an outcome of a request (the latest status; the time of the first).
	FinishAgentUpdate(ctx context.Context, runnerID, requestID, status string, at time.Time) error
}

// AgentUpdates implements the agent update use cases.
type AgentUpdates struct {
	Runners  UsageRunners
	Caps     RunnerCapabilities
	Commands UsageCommands // the command channel; it refuses runners that did not advertise agent.update (KIN-231)
	Tx       TxRunner
	Audit    AuditLog
	Log      AgentUpdateLog // the requests issued, to check what runners report (KIN-259)
	Version  string         // the Control Plane's release
	NewID    func() string
	Now      func() time.Time
	Logger   *slog.Logger
}

func (a *AgentUpdates) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

// AgentUpdateRequest is one queued agent.update.
type AgentUpdateRequest struct {
	RunnerID, RequestID, From, To string
}

// AgentUpdateOutcome is one runner of a bulk update: a request, or why it was not sent.
type AgentUpdateOutcome struct {
	AgentUpdateRequest
	Err error
}

// target is the Control Plane's own release in the strict form runners accept.
func (a *AgentUpdates) target() (protocol.Version, error) {
	v, ok := protocol.ParseVersion(strings.TrimPrefix(a.Version, "v"))
	if !ok {
		return protocol.Version{}, domain.ErrNoReleaseVersion
	}
	return v, nil
}

// Check refuses an update that cannot start at all (not the Owner, a development build of the Control Plane, no
// or too many runners) and, for one runner, one that runner cannot take. Run it before the step-up, so a refusal
// does not use up the grant.
func (a *AgentUpdates) Check(ctx context.Context, actor auth.Principal, runnerIDs []string) error {
	if err := a.CheckBulk(actor, runnerIDs); err != nil {
		return err
	}
	if len(runnerIDs) == 1 {
		_, err := a.eligible(ctx, runnerIDs[0])
		return err
	}
	return nil
}

// CheckBulk refuses a bulk update that cannot start (not the Owner, a development build, no or too many runners);
// each runner's own refusal is part of the result.
func (a *AgentUpdates) CheckBulk(actor auth.Principal, runnerIDs []string) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	if _, err := a.target(); err != nil {
		return err
	}
	if len(runnerIDs) == 0 || len(runnerIDs) > domain.MaxAgentUpdates {
		return &domain.ValidationError{Field: "runnerIds", Code: "count"}
	}
	return nil
}

// eligible returns the runner's agent version if it is approved, outdated, advertises agent.update and has no update
// running (KIN-257).
func (a *AgentUpdates) eligible(ctx context.Context, runnerID string) (string, error) {
	r, err := a.Runners.Runner(ctx, runnerID)
	if err != nil {
		return "", err
	}
	if r.Status != domain.StatusApproved {
		return "", domain.ErrInvalidTransition
	}
	c, err := a.Caps.RunnerCapabilities(ctx, runnerID)
	if err != nil {
		return "", err
	}
	if domain.AgentStatusOf(c, a.Version) != domain.AgentOutdated {
		return "", domain.ErrAgentCurrent
	}
	if !protocol.SupportsCommand(c.Commands, protocol.CommandAgentUpdate) {
		return "", &protocol.UnsupportedCommandError{RunnerID: runnerID, Kind: protocol.CommandAgentUpdate}
	}
	running, err := a.Log.PendingAgentUpdate(ctx, runnerID, a.now().Add(-domain.AgentUpdateWindow))
	if err != nil {
		return "", err
	}
	if running != nil {
		return "", domain.ErrAgentUpdateRunning
	}
	return c.AgentVersion, nil
}

// Request asks one runner to update its agent to the Control Plane's release. Owner only (the HTTP layer adds the
// step-up); audited in the same transaction as the command.
func (a *AgentUpdates) Request(ctx context.Context, actor auth.Principal, runnerID string) (AgentUpdateRequest, error) {
	if err := ownerOnly(actor); err != nil {
		return AgentUpdateRequest{}, err
	}
	to, err := a.target()
	if err != nil {
		return AgentUpdateRequest{}, err
	}
	req := AgentUpdateRequest{RunnerID: runnerID, RequestID: a.NewID(), To: to.String()}
	err = a.Tx.InTx(ctx, func(ctx context.Context) error {
		from, err := a.eligible(ctx, runnerID) // re-checked in the transaction
		if err != nil {
			return err
		}
		req.From = from
		if err := a.Commands.Send(ctx, runnerID, "agent-update/"+req.RequestID, protocol.CommandAgentUpdate,
			protocol.AgentUpdate{RequestID: req.RequestID, Version: req.To}); err != nil {
			return err
		}
		if err := a.Log.RecordAgentUpdate(ctx, domain.AgentUpdateRequest{RequestID: req.RequestID, RunnerID: runnerID,
			From: from, To: req.To, RequestedAt: a.now()}); err != nil {
			return err
		}
		return a.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindAgentUpdateRequested,
			Subject: runnerSubject(runnerID), Details: map[string]string{"request": req.RequestID, "from": from, "to": req.To}})
	})
	if err != nil {
		return AgentUpdateRequest{}, err
	}
	return req, nil
}

// RequestMany asks each runner (duplicates once, in order) to update; a runner that cannot is reported, not fatal.
func (a *AgentUpdates) RequestMany(ctx context.Context, actor auth.Principal, runnerIDs []string) ([]AgentUpdateOutcome, error) {
	if err := a.CheckBulk(actor, runnerIDs); err != nil {
		return nil, err
	}
	var out []AgentUpdateOutcome
	seen := map[string]bool{}
	for _, id := range runnerIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		req, err := a.Request(ctx, actor, id)
		if err != nil && !refusal(err) {
			return out, fmt.Errorf("updating the agent of runner %s: %w", id, err)
		}
		req.RunnerID = id
		out = append(out, AgentUpdateOutcome{AgentUpdateRequest: req, Err: err})
	}
	return out, nil
}

// Pending is every runner's agent update that has no outcome yet, within the update window (KIN-257).
func (a *AgentUpdates) Pending(ctx context.Context) (map[string]domain.AgentUpdateRequest, error) {
	return a.Log.PendingAgentUpdates(ctx, a.now().Add(-domain.AgentUpdateWindow))
}

// refusal: an expected per-runner reason not to update (reported in a bulk result, not an internal error).
func refusal(err error) bool {
	return slices.ContainsFunc([]error{domain.ErrNotFound, domain.ErrInvalidTransition, domain.ErrAgentCurrent,
		protocol.ErrAgentUpdateRequired, domain.ErrAgentUpdateRunning}, func(t error) bool { return errors.Is(err, t) })
}

// Observe audits a self-update outcome a runner reported, once per request and status (the runner reports its last
// outcome on every connect), with agentVersion, the agent version reported with it. The outcome comes from files the
// runner's own user can write (KIN-259): one the Control Plane never asked for, or that contradicts the request or
// agentVersion, is audited with an integrity flag and does not finish the request. Call it before the capabilities
// are stored, in the same transaction.
func (a *AgentUpdates) Observe(ctx context.Context, runnerID, agentVersion string, res *domain.AgentUpdateResult) error {
	if res == nil {
		return nil
	}
	prev, err := a.Caps.RunnerCapabilities(ctx, runnerID)
	if err != nil {
		return err
	}
	if prev != nil && prev.Update.Same(res) {
		return nil
	}
	r, err := a.Runners.Runner(ctx, runnerID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	req, err := a.Log.AgentUpdateRequest(ctx, runnerID, res.RequestID)
	if err != nil {
		return err
	}
	d := map[string]string{"request": res.RequestID, "status": res.Status, "from": res.From, "to": res.Version}
	if res.Error != "" {
		d["error"] = res.Error
	}
	if flag := res.Integrity(req, agentVersion); flag != "" {
		d["integrity"] = flag
		a.logger().Warn("a runner reported an agent update outcome that does not match its request", "runner", runnerID,
			"request", res.RequestID, "integrity", flag)
	} else if err := a.Log.FinishAgentUpdate(ctx, runnerID, res.RequestID, res.Status, a.now()); err != nil {
		return err
	}
	return a.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, r.Metadata.Hostname), Kind: KindAgentUpdateResult,
		Subject: runnerSubject(runnerID), Details: d})
}

func (a *AgentUpdates) logger() *slog.Logger {
	if a.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return a.Logger
}
