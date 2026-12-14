package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// CLI usage limits on the Control Plane (KIN-142, KB KIN-A-29 §4): the latest snapshot per runner and CLI from
// runner.heartbeat, the Owner's refresh request (cli.usage_refresh), routing's view (near limit; a used-up CLI is
// held through routing's existing cli_limit hold, KIN-83) and the cli_usage_limit_hit alert.

// KindUsageRefreshed is the audit kind of the Owner's refresh request (snapshots themselves are telemetry: not audited).
const KindUsageRefreshed = "runner.usage_refreshed"

// Alert Center topics of usage limits: a window is used up (cli_usage_limit_hit), optionally a window is at 90% or
// more (cli_usage_high), and an alert's window reset or no longer shows (resolve).
const (
	TopicCLIUsageLimitHit = "alerts.cli_usage_limit_hit"
	TopicCLIUsageHigh     = "alerts.cli_usage_high"
	TopicCLIUsageReset    = "alerts.cli_usage_reset"
)

// CLIUsageEvent is the payload of the usage alert topics. Level is domain.UsageMarkFull or UsageMarkHigh; At is
// when the Control Plane decided (RFC 3339), so a late raise never reopens a resolved alert.
type CLIUsageEvent struct {
	RunnerID    string  `json:"runnerId"`
	CLI         string  `json:"cli"`
	Window      string  `json:"window"`
	Level       string  `json:"level"`
	ResetsAt    string  `json:"resetsAt"`
	UsedPercent float64 `json:"usedPercent,omitempty"`
	At          string  `json:"at"`
}

// UsageRecord is a stored snapshot with its unresolved alert marks.
type UsageRecord struct {
	Snapshot domain.UsageSnapshot
	Marks    []domain.UsageMark
}

// UsageRepo stores the snapshots; every method runs on the caller's transaction (db.Conn).
type UsageRepo interface {
	// SaveUsage upserts a snapshot unless a later-observed one is stored; it reports whether it was stored
	// (domain.ErrNotFound: the runner is gone).
	SaveUsage(ctx context.Context, s domain.UsageSnapshot) (bool, error)
	SaveUsageMarks(ctx context.Context, runnerID, cli string, marks []domain.UsageMark) error
	// Usage lists the snapshots of runnerID ("": all runners) by runner and CLI.
	Usage(ctx context.Context, runnerID string) ([]UsageRecord, error)
}

// UsageRunners looks a runner up (domain.ErrNotFound).
type UsageRunners interface {
	Runner(ctx context.Context, id string) (domain.Runner, error)
}

// UsageHolds is routing's cli_limit hold (KIN-83) as usage limits need it: hold the runner's CLI until until.
// It joins the caller's transaction.
type UsageHolds interface {
	HoldCLI(ctx context.Context, runnerID, cli string, until time.Time, reason string) error
}

// UsageCommands queues a runner command in the caller's transaction (Channel.Send).
type UsageCommands interface {
	Send(ctx context.Context, runnerID, id, kind string, body any) error
}

// RefreshTooSoonError: every CLI asked for was refreshed less than domain.UsageRefreshEvery ago.
type RefreshTooSoonError struct{ RetryAfter time.Duration }

func (e *RefreshTooSoonError) Error() string {
	return fmt.Sprintf("usage refreshed recently: retry after %s", e.RetryAfter.Round(time.Second))
}

// Usage implements the CLI usage use cases.
type Usage struct {
	Repo     UsageRepo
	Runners  UsageRunners
	Tx       TxRunner
	Outbox   Enqueuer
	Audit    AuditLog
	Commands UsageCommands
	Holds    UsageHolds // nil: no routing hold (tests, tools)
	Now      func() time.Time
	NewID    func() string
	// NotifyHigh raises the optional info notice for a window at domain.UsageHighPercent or more (off by default).
	NotifyHigh bool
	Logger     *slog.Logger

	mu        sync.Mutex
	refreshed map[string]time.Time // "<runner>/<cli>" → last refresh request
}

func (u *Usage) logger() *slog.Logger {
	if u.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return u.Logger
}

// Record stores a runner's snapshots (from runner.heartbeat), raises and resolves its usage alerts and holds a
// used-up CLI in routing until its window resets. A snapshot observed before the stored one changes nothing; a
// stale one is stored (shown with its age) but never holds or alerts.
func (u *Usage) Record(ctx context.Context, runnerID string, snaps []domain.UsageSnapshot) error {
	if len(snaps) > domain.MaxUsageSnapshots {
		return &domain.ValidationError{Field: "usage", Code: "too_many"}
	}
	for i, s := range snaps {
		if slices.ContainsFunc(snaps[:i], func(x domain.UsageSnapshot) bool { return x.CLI == s.CLI }) {
			return &domain.ValidationError{Field: "usage.cli", Code: "duplicate"}
		}
	}
	return u.Tx.InTx(ctx, func(ctx context.Context) error {
		recs, err := u.Repo.Usage(ctx, runnerID)
		if err != nil {
			return err
		}
		now := u.Now()
		for _, s := range snaps {
			s.RunnerID = runnerID
			stored, err := u.Repo.SaveUsage(ctx, s)
			switch {
			case errors.Is(err, domain.ErrNotFound):
				return nil // the runner was removed meanwhile
			case err != nil:
				return err
			case !stored:
				continue // a later-observed snapshot of this CLI is stored: this one changes nothing
			}
			var prev []domain.UsageMark
			if i := slices.IndexFunc(recs, func(r UsageRecord) bool { return r.Snapshot.CLI == s.CLI }); i >= 0 {
				prev = recs[i].Marks
			}
			if err := u.applyMarks(ctx, runnerID, s.CLI, domain.NextUsageMarks(prev, &s, now, u.NotifyHigh), &s, now); err != nil {
				return err
			}
			if until, ok := s.HoldUntil(now); ok && u.Holds != nil {
				if err := u.Holds.HoldCLI(ctx, runnerID, s.CLI, until, holdReason(s, now)); err != nil {
					return fmt.Errorf("holding the used-up CLI: %w", err)
				}
			}
		}
		return nil
	})
}

func holdReason(s domain.UsageSnapshot, now time.Time) string {
	var ws []string
	for _, w := range s.Full(now) {
		ws = append(ws, w.Kind)
	}
	return fmt.Sprintf("usage limit reached (%s), reported by the runner's usage snapshot", strings.Join(ws, ", "))
}

// applyMarks enqueues the alert changes and stores the marks when they changed.
func (u *Usage) applyMarks(ctx context.Context, runnerID, cli string, m domain.UsageMarks,
	s *domain.UsageSnapshot, now time.Time) error {
	if len(m.Raise) == 0 && len(m.Resolve) == 0 {
		return nil
	}
	for _, mk := range m.Resolve {
		if err := u.event(ctx, TopicCLIUsageReset, runnerID, cli, mk, 0, now); err != nil {
			return err
		}
	}
	for _, mk := range m.Raise {
		topic := TopicCLIUsageLimitHit
		if mk.Level == domain.UsageMarkHigh {
			topic = TopicCLIUsageHigh
		}
		pct := 0.0
		if s != nil {
			if i := slices.IndexFunc(s.Windows, func(w domain.UsageWindow) bool { return w.Kind == mk.Window }); i >= 0 {
				pct = s.Windows[i].UsedPercent
			}
		}
		if err := u.event(ctx, topic, runnerID, cli, mk, pct, now); err != nil {
			return err
		}
	}
	return u.Repo.SaveUsageMarks(ctx, runnerID, cli, m.Keep)
}

func (u *Usage) event(ctx context.Context, topic, runnerID, cli string, m domain.UsageMark, pct float64, now time.Time) error {
	b, err := json.Marshal(CLIUsageEvent{RunnerID: runnerID, CLI: cli, Window: m.Window, Level: m.Level,
		ResetsAt: m.ResetsAt.UTC().Format(time.RFC3339), UsedPercent: pct, At: now.UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return err
	}
	key := m.DedupKey(runnerID, cli) + "/" + strings.TrimPrefix(topic, "alerts.")
	if err := u.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: topic, Key: key, Payload: b}); err != nil {
		return fmt.Errorf("enqueueing %s: %w", topic, err)
	}
	return nil
}

// Sweep resolves the usage alerts whose window has reset, also when the runner sent nothing since.
func (u *Usage) Sweep(ctx context.Context) error {
	return u.Tx.InTx(ctx, func(ctx context.Context) error {
		recs, err := u.Repo.Usage(ctx, "")
		if err != nil {
			return err
		}
		now := u.Now()
		for _, r := range recs {
			if len(r.Marks) == 0 {
				continue
			}
			if err := u.applyMarks(ctx, r.Snapshot.RunnerID, r.Snapshot.CLI, domain.NextUsageMarks(r.Marks, nil, now, u.NotifyHigh), nil, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// Run sweeps every minute until ctx ends.
func (u *Usage) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := u.Sweep(ctx); err != nil && ctx.Err() == nil {
				u.logger().Warn("CLI usage alert sweep", "err", err)
			}
		}
	}
}

// UsageView is a snapshot as shown at At: Stale (older than domain.UsageStaleAfter), High (routing ranks the
// runner lower for the CLI) and HeldUntil (used up: routing holds the CLI until then).
type UsageView struct {
	domain.UsageSnapshot
	At        time.Time
	Stale     bool
	High      bool
	HeldUntil *time.Time
}

func usageView(s domain.UsageSnapshot, now time.Time) UsageView {
	v := UsageView{UsageSnapshot: s, At: now, Stale: s.Stale(now), High: s.High(now)}
	if until, ok := s.HoldUntil(now); ok {
		v.HeldUntil = &until
	}
	return v
}

// Snapshots returns a runner's CLI usage (Owner only).
func (u *Usage) Snapshots(ctx context.Context, actor auth.Principal, runnerID string) ([]UsageView, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	if _, err := u.Runners.Runner(ctx, runnerID); err != nil {
		return nil, err
	}
	all, err := u.views(ctx, runnerID)
	return all[runnerID], err
}

// All returns every runner's CLI usage by runner id (for the Owner's runner list; the caller checked access).
func (u *Usage) All(ctx context.Context) (map[string][]UsageView, error) { return u.views(ctx, "") }

func (u *Usage) views(ctx context.Context, runnerID string) (map[string][]UsageView, error) {
	recs, err := u.Repo.Usage(ctx, runnerID)
	if err != nil {
		return nil, err
	}
	now := u.Now()
	out := make(map[string][]UsageView)
	for _, r := range recs {
		out[r.Snapshot.RunnerID] = append(out[r.Snapshot.RunnerID], usageView(r.Snapshot, now))
	}
	return out, nil
}

// NearLimit is routing's preference (KIN-142): whether a runner's CLI has a fresh window at
// domain.UsageHighPercent or more — such a runner ranks below the others for that CLI. Unknown or stale data is
// never near the limit.
func (u *Usage) NearLimit(ctx context.Context) (func(runnerID, cli string) bool, error) {
	recs, err := u.Repo.Usage(ctx, "")
	if err != nil {
		return nil, err
	}
	now := u.Now()
	high := map[[2]string]bool{}
	for _, r := range recs {
		if r.Snapshot.High(now) {
			high[[2]string{r.Snapshot.RunnerID, r.Snapshot.CLI}] = true
		}
	}
	return func(runnerID, cli string) bool { return high[[2]string{runnerID, cli}] }, nil
}

// RefreshResult names the CLIs asked to refresh.
type RefreshResult struct{ CLIs []string }

// Refresh asks an approved runner to refresh its CLI usage without spending tokens (cli.usage_refresh; cli "":
// every CLI), at most once per domain.UsageRefreshEvery per runner and CLI (RefreshTooSoonError otherwise). The
// runner answers on a later heartbeat. Owner only; audited.
func (u *Usage) Refresh(ctx context.Context, actor auth.Principal, runnerID, cli string) (RefreshResult, error) {
	if err := ownerOnly(actor); err != nil {
		return RefreshResult{}, err
	}
	targets := []string{cli}
	switch {
	case cli == "":
		targets = []string{"claude", "codex"}
	case !domain.KnownUsageCLI(cli):
		return RefreshResult{}, &domain.ValidationError{Field: "cli", Code: "unknown"}
	}
	r, err := u.Runners.Runner(ctx, runnerID)
	if err != nil {
		return RefreshResult{}, err
	}
	if r.Status != domain.StatusApproved {
		return RefreshResult{}, domain.ErrInvalidTransition
	}
	now := u.Now()
	allowed, release, err := u.reserve(runnerID, targets, now)
	if err != nil {
		return RefreshResult{}, err
	}
	err = u.Tx.InTx(ctx, func(ctx context.Context) error {
		bodies := []protocol.UsageRefresh{{}} // every CLI in one command
		if cli != "" || len(allowed) < len(targets) {
			bodies = bodies[:0]
			for _, c := range allowed {
				bodies = append(bodies, protocol.UsageRefresh{CLI: c})
			}
		}
		for _, b := range bodies {
			if err := u.Commands.Send(ctx, runnerID, "usage-refresh/"+u.NewID(), protocol.CommandUsageRefresh, b); err != nil {
				return err
			}
		}
		return u.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUsageRefreshed,
			Subject: runnerSubject(runnerID), Details: map[string]string{"cli": strings.Join(allowed, ",")}})
	})
	if err != nil {
		release()
		return RefreshResult{}, err
	}
	return RefreshResult{CLIs: allowed}, nil
}

// reserve takes the refresh slots of the targets not refreshed within domain.UsageRefreshEvery; release gives them
// back when the request fails.
func (u *Usage) reserve(runnerID string, targets []string, now time.Time) (allowed []string, release func(), err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.refreshed == nil {
		u.refreshed = map[string]time.Time{}
	}
	if len(u.refreshed) > 4096 {
		for k, t := range u.refreshed {
			if now.Sub(t) >= domain.UsageRefreshEvery {
				delete(u.refreshed, k)
			}
		}
	}
	wait := domain.UsageRefreshEvery
	prev := map[string]time.Time{}
	for _, c := range targets {
		k := runnerID + "/" + c
		last, ok := u.refreshed[k]
		if ok && now.Sub(last) < domain.UsageRefreshEvery {
			wait = min(wait, domain.UsageRefreshEvery-now.Sub(last))
			continue
		}
		if ok {
			prev[k] = last
		}
		allowed = append(allowed, c)
	}
	if len(allowed) == 0 {
		return nil, nil, &RefreshTooSoonError{RetryAfter: wait}
	}
	for _, c := range allowed {
		u.refreshed[runnerID+"/"+c] = now
	}
	return allowed, func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		for _, c := range allowed {
			k := runnerID + "/" + c
			if last, ok := prev[k]; ok {
				u.refreshed[k] = last
			} else {
				delete(u.refreshed, k)
			}
		}
	}, nil
}
