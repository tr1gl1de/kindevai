// Package app holds the runner's self-update use cases (KIN-232, KB KIN-A-18): the daemon's side (take
// agent.update, ask the update unit to run, record each authorization, report the outcome) and the updater's side
// (`ai-runner self-update`: download, verify, swap, restart, wait for the new agent, roll back).
package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// Releases downloads a file of a release (adapters/release: the fixed GitHub URL, https only, bounded).
type Releases interface {
	Download(ctx context.Context, v protocol.Version, name string, max int64, w io.Writer) error
}

// Installer stages and swaps the binary (adapters/binary).
type Installer interface {
	// Stage receives the archive through fill, checks it against want and extracts the new binary.
	Stage(ctx context.Context, want [32]byte, fill func(io.Writer) error) error
	Smoke(ctx context.Context, v protocol.Version) error
	// Swap keeps the previous binary, runs before and replaces the binary (before's error stops it).
	Swap(before func() error) error
	Rollback() error
	Discard()
}

// RunnerUnit restarts the daemon's service (adapters/systemctl).
type RunnerUnit interface {
	Restart(ctx context.Context, unit string) error
	TryRestart(ctx context.Context, unit string) error
}

// UpdaterFiles are the files the updater reads (the daemon's request and status) and writes (the result and the
// pending marker).
type UpdaterFiles interface {
	Request() (protocol.AgentUpdate, error)
	Status() (domain.AgentStatus, error)
	Result() (*protocol.AgentUpdateResult, error)
	SaveResult(protocol.AgentUpdateResult) error
	// Pending is the update whose new agent is not confirmed yet (KIN-259): written after the swap, cleared once
	// the outcome is final. A marker left over means an updater was killed while it waited.
	Pending() (*protocol.AgentUpdateResult, error)
	SavePending(protocol.AgentUpdateResult) error
	ClearPending() error
}

// Updater is `ai-runner self-update`, run by the update unit (as root for a system install).
type Updater struct {
	Version        string // the installed binary's own release (this process)
	GOOS, GOARCH   string
	Unit           string // the daemon's unit
	Releases       Releases
	Binary         Installer
	Units          RunnerUnit
	Files          UpdaterFiles
	Timeout, Every time.Duration // how long the new agent has to connect; how often its status is checked
	Now            func() time.Time
	Sleep          func(ctx context.Context, d time.Duration) error
	Logger         *slog.Logger
}

// Run first finishes an update an earlier, killed run left pending, then performs the requested update once. It
// returns the outcome of the request, or of the recovered update when the request needs nothing (nil: nothing was
// done). An error means the request could not be read; every other failure is a result.
func (u *Updater) Run(ctx context.Context) (*protocol.AgentUpdateResult, error) {
	u.defaults()
	recovered := u.recover(ctx)
	req, err := u.Files.Request()
	if err != nil {
		if recovered != nil {
			return recovered, nil
		}
		return nil, fmt.Errorf("reading the update request: %w", err)
	}
	prev, err := u.Files.Result()
	if err != nil { // an unreadable result: go on (it is replaced), but never restart a runner for a refused version
		u.Logger.Warn("reading the previous update result", "err", err)
	}
	if prev != nil && prev.RequestID == req.RequestID {
		u.Logger.Info("update request already handled", "request", req.RequestID, "status", prev.Status)
		return recovered, nil
	}
	target, _ := protocol.ParseVersion(req.Version) // validated by Request
	res := protocol.AgentUpdateResult{RequestID: req.RequestID, Version: target.String(), From: protocol.SanitizeUpdateError(u.Version)}
	if len(res.From) > 64 {
		res.From = res.From[:64]
	}
	if u.tooSoon(prev) { // keeps the previous outcome's time: repeated attempts never extend the cooldown
		res.At = prev.At
		return u.finish(ctx, res, protocol.UpdateFailed, domain.ErrTooSoon, false), nil
	}
	// The marker is written right before the binary is replaced and stays until the outcome is final, so an updater
	// killed at any later point is finished by the next run; no marker, no swap.
	updated := u.stamp(res, protocol.UpdateUpdated, nil)
	marked := false
	if err := u.install(ctx, target, func() error { marked = true; return u.Files.SavePending(updated) }); err != nil {
		u.Binary.Discard()
		if marked { // the swap itself failed: nothing was replaced
			u.clearPending()
		}
		return u.finish(ctx, res, protocol.UpdateFailed, err, false), nil
	}
	// Recorded before the restart: the new agent reports it on its first connect.
	u.save(updated)
	since := u.Now()
	return u.confirm(ctx, res, target, since, true), nil
}

// confirm waits until the daemon reports target authorized after since (restarting it first when restart is set)
// and rolls the binary back if it does not within the timeout or the unit is stopped meanwhile.
func (u *Updater) confirm(ctx context.Context, res protocol.AgentUpdateResult, target protocol.Version, since time.Time,
	restart bool) *protocol.AgentUpdateResult {
	// The restart and the rollback finish even if the unit is being stopped (TimeoutStopSec leaves them time): a
	// rollback that restores the binary but cannot restart the daemon would leave the new binary running. The wait
	// itself ends with the stop.
	tail, cancel := context.WithTimeout(context.WithoutCancel(ctx), u.Timeout+2*time.Minute)
	defer cancel()
	var err error
	if restart {
		err = u.Units.Restart(tail, u.Unit)
	}
	if err == nil {
		err = u.await(ctx, target, since, u.Now().Add(u.Timeout))
	}
	if err == nil {
		u.Logger.Info("agent updated", "from", res.From, "to", res.Version)
		r := u.stamp(res, protocol.UpdateUpdated, nil)
		u.save(r) // a recovery's result on disk may be older than the marker
		u.clearPending()
		return &r
	}
	u.Logger.Warn("the new agent did not come up; rolling back", "err", err)
	if rerr := u.Binary.Rollback(); rerr != nil {
		return u.finish(tail, res, protocol.UpdateFailed, fmt.Errorf("%w; restoring the previous binary failed: %w", err, rerr), true)
	}
	return u.finish(tail, res, protocol.UpdateRolledBack, err, true)
}

// recover finishes an update a killed updater left pending: the daemon (which may have started this run) gets the
// whole timeout to report the new version, else the previous binary is restored. nil: nothing was pending. A stop
// of the unit during a system shutdown also rolls back (it cannot be told from a deliberate stop): the previous
// binary runs after the reboot and the outcome is rolled_back.
func (u *Updater) recover(ctx context.Context) *protocol.AgentUpdateResult {
	p, err := u.Files.Pending()
	if err != nil || p == nil {
		if err != nil {
			u.Logger.Warn("reading the pending update marker; ignoring it", "err", err)
			u.clearPending()
		}
		return nil
	}
	target, ok := protocol.ParseVersion(p.Version)
	since, terr := time.Parse(time.RFC3339, p.At)
	if !ok || terr != nil || p.RequestID == "" {
		u.Logger.Warn("ignoring an invalid pending update marker")
		u.clearPending()
		return nil
	}
	u.Logger.Warn("an earlier agent update was interrupted; checking the new agent", "request", p.RequestID, "to", p.Version)
	res := protocol.AgentUpdateResult{RequestID: p.RequestID, Version: target.String(), From: p.From}
	// A daemon that does not run the target yet is restarted once: the updater may have been killed before its restart,
	// and then the old daemon still runs and never asks for this run.
	s, err := u.Files.Status()
	restart := err != nil || s.Version != target.String()
	return u.confirm(ctx, res, target, since, restart)
}

// tooSoon reports whether the previous outcome is less than domain.Cooldown old.
func (u *Updater) tooSoon(prev *protocol.AgentUpdateResult) bool {
	if prev == nil {
		return false
	}
	at, err := time.Parse(time.RFC3339, prev.At)
	return err == nil && u.Now().Sub(at) < domain.Cooldown
}

func (u *Updater) clearPending() {
	if err := u.Files.ClearPending(); err != nil {
		u.Logger.Error("removing the pending update marker", "err", err)
	}
}

func (u *Updater) defaults() {
	if u.Timeout <= 0 {
		u.Timeout = domain.DefaultTimeout
	}
	if u.Every <= 0 {
		u.Every = 2 * time.Second
	}
	if u.Now == nil {
		u.Now = time.Now
	}
	if u.Sleep == nil {
		u.Sleep = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
	if u.Unit == "" {
		u.Unit = domain.RunnerUnit
	}
	if u.Logger == nil {
		u.Logger = slog.New(slog.DiscardHandler)
	}
}

// install checks the target, downloads and verifies the archive, stages and smoke-tests the binary and swaps it in.
func (u *Updater) install(ctx context.Context, target protocol.Version, mark func() error) error {
	ctx, cancel := context.WithTimeout(ctx, domain.InstallTimeout)
	defer cancel()
	if err := domain.CheckTarget(u.Version, target); err != nil {
		return err
	}
	name, err := domain.AssetName(target, u.GOOS, u.GOARCH)
	if err != nil {
		return err
	}
	var sums bytes.Buffer
	if err := u.Releases.Download(ctx, target, "SHA256SUMS", domain.MaxSums, &sums); err != nil {
		return err
	}
	want, err := domain.ChecksumFor(sums.Bytes(), name)
	if err != nil {
		return err
	}
	if err := u.Binary.Stage(ctx, want, func(w io.Writer) error {
		return u.Releases.Download(ctx, target, name, domain.MaxArchive, w)
	}); err != nil {
		return err
	}
	if err := u.Binary.Smoke(ctx, target); err != nil {
		return err
	}
	return u.Binary.Swap(func() error {
		if err := mark(); err != nil {
			return fmt.Errorf("recording the pending update: %w", err)
		}
		return nil
	})
}

// await waits until the daemon reports target authorized after since, or the deadline, or a stop of the unit. The status file is the
// runner user's: a compromised runner could fake it and keep a bad update, which it could break anyway; the updater
// only reads it (no link, regular, bounded), so it never widens what that user can do.
func (u *Updater) await(ctx context.Context, target protocol.Version, since, deadline time.Time) error {
	for {
		if s, err := u.Files.Status(); err == nil && s.Confirms(target, since) {
			return nil
		}
		if !u.Now().Before(deadline) {
			return fmt.Errorf("the new agent did not connect to the Control Plane within %s", u.Timeout)
		}
		if err := u.Sleep(ctx, u.Every); err != nil {
			return err
		}
	}
}

func (u *Updater) stamp(res protocol.AgentUpdateResult, status string, err error) protocol.AgentUpdateResult {
	res.Status = status
	if res.At == "" {
		res.At = u.Now().UTC().Format(time.RFC3339)
	}
	if err != nil {
		res.Error = protocol.SanitizeUpdateError(err.Error())
	}
	return res
}

func (u *Updater) save(res protocol.AgentUpdateResult) {
	if err := u.Files.SaveResult(res); err != nil {
		u.Logger.Error("saving the update result", "err", err)
	}
}

// finish records the result and restarts the daemon so it reports it: a full restart after a rollback, a restart
// only if it runs otherwise (nothing was replaced).
func (u *Updater) finish(ctx context.Context, res protocol.AgentUpdateResult, status string, cause error, replaced bool) *protocol.AgentUpdateResult {
	r := u.stamp(res, status, cause)
	u.save(r)
	if replaced {
		u.clearPending()
	}
	u.Logger.Warn("agent update did not complete", "status", status, "err", cause)
	if errors.Is(cause, domain.ErrNotNewer) || errors.Is(cause, domain.ErrDevBuild) {
		return &r // the daemon never asks for these: nothing to report by restarting it
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	restart := u.Units.TryRestart
	if replaced {
		restart = u.Units.Restart
	}
	if err := restart(ctx, u.Unit); err != nil {
		u.Logger.Error("restarting the runner", "err", err)
	}
	return &r
}
