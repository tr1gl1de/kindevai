package app

import (
	"context"
	"log/slog"
	"time"
)

// Retention of the orchestrator's history (KIN-553). Per project the newest KeepMessages chat messages stay (an unanswered
// user message and the newest reply never go), an action stays while it is younger than KeepActionDays or its message is
// still in the chat, and a held action waiting for confirmation is dismissed once it is HeldTTL old (never before).
const (
	DefaultKeepMessages   = 500
	DefaultKeepActionDays = 90
	HeldTTL               = 24 * time.Hour
	// RetentionBatch is the most rows one statement deletes, so a pass never holds SQLite's writer for long.
	RetentionBatch    = 200
	RetentionInterval = time.Hour
	// Bounds of the owner's settings; a value outside is replaced by the default.
	MinKeepMessages   = 50
	MaxKeepMessages   = 100000
	MinKeepActionDays = 1
	MaxKeepActionDays = 3650
)

// RetentionPolicy is the owner's setting.
type RetentionPolicy struct {
	KeepMessages   int
	KeepActionDays int
}

// Normalized returns the policy with out-of-range values replaced by the defaults.
func (p RetentionPolicy) Normalized() RetentionPolicy {
	if p.KeepMessages < MinKeepMessages || p.KeepMessages > MaxKeepMessages {
		p.KeepMessages = DefaultKeepMessages
	}
	if p.KeepActionDays < MinKeepActionDays || p.KeepActionDays > MaxKeepActionDays {
		p.KeepActionDays = DefaultKeepActionDays
	}
	return p
}

// HistoryStore prunes the history; each call is one short statement of its own.
type HistoryStore interface {
	// Policy reads the owner's setting (zero values: unset).
	Policy(ctx context.Context) (RetentionPolicy, error)
	// ProjectIDs lists the projects with a chat.
	ProjectIDs(ctx context.Context) ([]string, error)
	// PruneMessages deletes up to limit messages beyond the newest keep of the project, never an unanswered user message
	// nor the newest reply; it returns how many it deleted.
	PruneMessages(ctx context.Context, projectID string, keep, limit int) (int64, error)
	// PruneActions deletes up to limit decided actions created before `before` whose message is gone (or none), never a held one.
	PruneActions(ctx context.Context, projectID string, before time.Time, limit int) (int64, error)
	// DismissHeld dismisses up to limit held actions created before `before`, cutting their payload; returns how many.
	DismissHeld(ctx context.Context, before time.Time, limit int) (int64, error)
}

// Retention prunes the orchestrator's history.
type Retention struct {
	Repo   HistoryStore
	Now    func() time.Time
	Logger *slog.Logger
	Pause  time.Duration // between batches, lets other writers in (zero: none)
}

func (r *Retention) logger() *slog.Logger {
	if r.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return r.Logger
}

// batches runs fn until a batch comes back short.
func (r *Retention) batches(ctx context.Context, fn func() (int64, error)) (int64, error) {
	var total int64
	for {
		n, err := fn()
		total += n
		if err != nil || n < RetentionBatch {
			return total, err
		}
		if err := pause(ctx, r.Pause); err != nil {
			return total, err
		}
	}
}

// Purge runs one pass over every project and returns the rows removed (dismissed ones not counted).
func (r *Retention) Purge(ctx context.Context) (int64, error) {
	pol, err := r.Repo.Policy(ctx)
	if err != nil {
		return 0, err
	}
	pol = pol.Normalized()
	now := r.Now()
	if _, err := r.batches(ctx, func() (int64, error) { return r.Repo.DismissHeld(ctx, now.Add(-HeldTTL), RetentionBatch) }); err != nil {
		return 0, err
	}
	ids, err := r.Repo.ProjectIDs(ctx)
	if err != nil {
		return 0, err
	}
	actionCutoff := now.Add(-time.Duration(pol.KeepActionDays) * 24 * time.Hour)
	var total int64
	for _, id := range ids {
		n, err := r.batches(ctx, func() (int64, error) { return r.Repo.PruneMessages(ctx, id, pol.KeepMessages, RetentionBatch) })
		total += n
		if err != nil {
			return total, err
		}
		n, err = r.batches(ctx, func() (int64, error) { return r.Repo.PruneActions(ctx, id, actionCutoff, RetentionBatch) })
		total += n
		if err != nil {
			return total, err
		}
	}
	if total > 0 {
		r.logger().Info("orchestrator history pruned", "rows", total)
	}
	return total, nil
}

// Run purges at start and then every RetentionInterval until ctx ends; a failed pass is retried at the next tick.
func (r *Retention) Run(ctx context.Context) {
	tick := time.NewTicker(RetentionInterval)
	defer tick.Stop()
	for {
		if _, err := r.Purge(ctx); err != nil && ctx.Err() == nil {
			r.logger().Warn("orchestrator retention", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
