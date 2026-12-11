package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// ErrNotUpdateCommand: the command is not agent.update (the next handler takes it).
var ErrNotUpdateCommand = errors.New("not an agent.update command")

// AgentFiles are the files the daemon writes (request, status) and reads (the updater's result).
type AgentFiles interface {
	SaveRequest(protocol.AgentUpdate) error
	WriteStatus(domain.AgentStatus) error
	Result() (*protocol.AgentUpdateResult, error)
	Pending() (*protocol.AgentUpdateResult, error)
}

// UpdateUnit starts the update unit without waiting for it (adapters/systemctl).
type UpdateUnit interface {
	StartNoBlock(ctx context.Context, unit string) error
}

// Agent is the daemon's side of the self-update, enabled with ai-runner run --self-update.
type Agent struct {
	Version string // this binary's release
	Files   AgentFiles
	Units   UpdateUnit
	Now     func() time.Time
	Logger  *slog.Logger

	mu      sync.Mutex
	local   *protocol.AgentUpdateResult // a request this process could not hand to the update unit
	running *pendingUpdate              // the request handed to the update unit, until its result appears
}

// pendingUpdate is a request the update unit is working on. Every outcome restarts the daemon, so it lives at most
// until then; staleRunning bounds it if the updater died without a result.
type pendingUpdate struct {
	requestID string
	at        time.Time
}

const staleRunning = 30 * time.Minute

func (a *Agent) logger() *slog.Logger {
	if a.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return a.Logger
}

func (a *Agent) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

// Command takes agent.update: it validates the body, ignores a version that is not newer than its own (or any
// update of a development build) and a request it already handled, writes the request for the updater and starts
// the update unit. It never fails the command: a malformed or refused one would only be re-sent.
func (a *Agent) Command(ctx context.Context, c protocol.Command) error {
	if c.Kind != protocol.CommandAgentUpdate {
		return ErrNotUpdateCommand
	}
	log := a.logger().With("command", c.ID)
	var req protocol.AgentUpdate
	d := json.NewDecoder(bytes.NewReader(c.Body))
	d.DisallowUnknownFields()
	if err := d.Decode(&req); err != nil || req.Validate() != nil {
		log.Warn("ignoring a malformed agent.update")
		return nil
	}
	target, _ := protocol.ParseVersion(req.Version)
	if err := domain.CheckTarget(a.Version, target); err != nil {
		log.Info("ignoring agent.update", "version", req.Version, "reason", err)
		return nil
	}
	res, _ := a.Files.Result()
	if res != nil && res.RequestID == req.RequestID {
		log.Info("agent.update already handled", "request", req.RequestID, "status", res.Status)
		return nil
	}
	a.mu.Lock()
	run := a.running
	busy := run != nil && run.requestID != req.RequestID && (res == nil || res.RequestID != run.requestID) &&
		a.now().Sub(run.at) < staleRunning
	same := run != nil && run.requestID == req.RequestID
	a.local = nil // a new request: an earlier local failure is no longer the latest outcome
	a.mu.Unlock()
	if same {
		return nil
	}
	if busy { // the unit is still updating: starting it again would do nothing, and the new request would hang
		a.fail(target, req.RequestID, "another agent update is still running; try again when it has finished")
		return nil
	}
	err := a.Files.SaveRequest(req)
	if err == nil {
		err = a.Units.StartNoBlock(ctx, domain.UpdateUnit)
	}
	if err != nil {
		log.Error("cannot start the agent update", "err", err)
		a.fail(target, req.RequestID, "could not start "+domain.UpdateUnit+": "+err.Error())
		return nil
	}
	a.mu.Lock()
	a.running = &pendingUpdate{requestID: req.RequestID, at: a.now()}
	a.mu.Unlock()
	log.Info("agent update started", "from", a.Version, "to", target.String(), "unit", domain.UpdateUnit)
	return nil
}

// Resume starts the update unit when an update is still pending (KIN-259): its updater was killed while it waited
// for this agent (a reboot, the OOM killer), and the new run confirms this agent or rolls it back. Call it once when
// the daemon starts; a unit that is already running is not started twice.
func (a *Agent) Resume(ctx context.Context) {
	p, err := a.Files.Pending()
	if err != nil {
		a.logger().Warn("reading the pending update marker", "err", err)
		return
	}
	if p == nil {
		return
	}
	a.logger().Warn("an agent update was interrupted; finishing it", "request", p.RequestID, "to", p.Version)
	if err := a.Units.StartNoBlock(ctx, domain.UpdateUnit); err != nil {
		a.logger().Error("cannot start the agent update", "err", err)
	}
}

// fail keeps a failure of this process as the outcome to report.
func (a *Agent) fail(target protocol.Version, requestID, msg string) {
	a.logger().Warn("agent update refused", "request", requestID, "reason", msg)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.local = &protocol.AgentUpdateResult{RequestID: requestID, Version: target.String(),
		From: protocol.SanitizeUpdateError(a.Version), Status: protocol.UpdateFailed,
		Error: protocol.SanitizeUpdateError(msg), At: a.now().UTC().Format(time.RFC3339)}
}

// Authorized records that the Control Plane authorized this agent (the updater waits for it after a restart).
func (a *Agent) Authorized() {
	if err := a.Files.WriteStatus(domain.AgentStatus{Version: a.Version, AuthorizedAt: a.now()}); err != nil {
		a.logger().Warn("writing the agent status", "err", err)
	}
}

// LastResult is the last self-update outcome to report in Capabilities.Update (nil: none).
func (a *Agent) LastResult() *protocol.AgentUpdateResult {
	a.mu.Lock()
	local := a.local
	a.mu.Unlock()
	if local != nil {
		r := *local
		return &r
	}
	res, err := a.Files.Result()
	if err != nil {
		a.logger().Warn("reading the update result", "err", err)
		return nil
	}
	return res
}
