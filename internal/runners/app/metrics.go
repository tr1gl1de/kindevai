package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Node metrics (KIN-209, KB KIN-A-31 §3.6): the latest runner.metrics of every runner is stored (one row each,
// overwritten) and the recent ones are kept in memory for charts; nothing is retained beyond that.
const (
	// MetricsHistory is how many recent samples are kept in memory per runner: an hour at the runner's cadence.
	MetricsHistory = 60
	// minMetricsGap: runner.metrics arriving faster than this are dropped (no write amplification).
	minMetricsGap = 30 * time.Second
	// MetricsStaleAfter: a node whose latest sample is older than this is shown as stale.
	MetricsStaleAfter = 2 * protocol.MetricsIntervalSeconds * time.Second
)

// NodeMetricsSnapshot is one runner.metrics as received: Metrics without Hardware, which is kept apart because the
// runner sends it only when it changed. SampledAt = ReceivedAt - AgeSeconds, both on the Control Plane's clock.
type NodeMetricsSnapshot struct {
	RunnerID   string
	Metrics    protocol.Metrics
	Hardware   *protocol.Hardware
	SampledAt  time.Time
	ReceivedAt time.Time
}

// MetricsRepo stores each runner's latest snapshot.
type MetricsRepo interface {
	// SaveNodeMetrics replaces the runner's latest snapshot; a nil Hardware keeps the stored one.
	SaveNodeMetrics(ctx context.Context, s NodeMetricsSnapshot) error
	// NodeMetrics returns the runner's latest snapshot, nil if it never sent one.
	NodeMetrics(ctx context.Context, runnerID string) (*NodeMetricsSnapshot, error)
}

// NodeMetrics records runner.metrics and serves them to the Owner.
type NodeMetrics struct {
	Repo    MetricsRepo
	Runners UsageRunners
	Now     func() time.Time

	mu      sync.Mutex
	history map[string][]NodeMetricsSnapshot // oldest first, at most MetricsHistory, Hardware nil
}

// Record stores a validated runner.metrics of runnerID received now.
func (n *NodeMetrics) Record(ctx context.Context, runnerID string, m protocol.Metrics) error {
	at := n.Now()
	n.mu.Lock()
	h := n.history[runnerID]
	if m.Hardware == nil && len(h) > 0 && at.Sub(h[len(h)-1].ReceivedAt) < minMetricsGap {
		n.mu.Unlock()
		return nil
	}
	n.mu.Unlock()
	age := min(m.AgeSeconds, protocol.MaxPolicySeconds) // the contract bounds it only below
	s := NodeMetricsSnapshot{RunnerID: runnerID, Metrics: m, Hardware: m.Hardware, ReceivedAt: at,
		SampledAt: at.Add(-time.Duration(age) * time.Second)}
	s.Metrics.Hardware = nil
	if err := n.Repo.SaveNodeMetrics(ctx, s); err != nil {
		return fmt.Errorf("storing node metrics: %w", err)
	}
	s.Hardware = nil
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.history == nil {
		n.history = map[string][]NodeMetricsSnapshot{}
	}
	h = append(n.history[runnerID], s)
	if len(h) > MetricsHistory {
		h = slices.Clone(h[len(h)-MetricsHistory:])
	}
	n.history[runnerID] = h
	return nil
}

// MetricsView is a runner's latest snapshot (nil: never reported) and the samples of the last hour since the Control
// Plane started, oldest first.
type MetricsView struct {
	Latest  *NodeMetricsSnapshot
	History []NodeMetricsSnapshot
}

// Stale reports that the node has no sample received within MetricsStaleAfter of now.
func (v MetricsView) Stale(now time.Time) bool {
	return v.Latest == nil || now.Sub(v.Latest.ReceivedAt) > MetricsStaleAfter
}

// View returns a runner's node metrics (Owner only).
func (n *NodeMetrics) View(ctx context.Context, actor auth.Principal, runnerID string) (MetricsView, error) {
	if err := ownerOnly(actor); err != nil {
		return MetricsView{}, err
	}
	if _, err := n.Runners.Runner(ctx, runnerID); err != nil {
		if errors.Is(err, domain.ErrNotFound) { // removed: its samples go too
			n.mu.Lock()
			delete(n.history, runnerID)
			n.mu.Unlock()
		}
		return MetricsView{}, err
	}
	latest, err := n.Repo.NodeMetrics(ctx, runnerID)
	if err != nil {
		return MetricsView{}, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return MetricsView{Latest: latest, History: append([]NodeMetricsSnapshot{}, n.history[runnerID]...)}, nil
}
