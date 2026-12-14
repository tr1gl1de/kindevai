package app

import (
	"context"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// DiskCheckEvery is how often an idle dind runner's disk is looked at (KIN-217).
const DiskCheckEvery = 10 * time.Minute

// tidyDisk prunes an idle dind runner's inner daemon when the filesystem under its own data volume runs low
// (RFC KIN-A-31 §3.4: between jobs, by threshold). Only the runner's sidecar is touched; the host's daemon and
// any volume Kindevai does not own never are. Called with the runner's lock held, after its reconcile step.
func (m *Manager) tidyDisk(ctx context.Context, id string) {
	r, ok := m.get(id)
	if !ok || ctx.Err() != nil || r.Actual != domain.Idle || r.Spec.EffectiveDockerMode() != domain.ModeDind {
		return
	}
	now := m.now()
	m.mu.Lock()
	last, seen := m.disk[id]
	if seen && now.Sub(last) < DiskCheckEvery {
		m.mu.Unlock()
		return
	}
	if m.disk == nil {
		m.disk = map[string]time.Time{}
	}
	m.disk[id] = now
	m.mu.Unlock()
	total, avail, err := m.Engine.DindDisk(ctx, id)
	if err != nil {
		m.log().Warn("workloads: dind disk not measured", "runner", id, "err", err)
		return
	}
	if !domain.NeedsPrune(total, avail) {
		return
	}
	// A job may have started since the reconcile step looked: prune only between jobs.
	if procs, err := m.Engine.Processes(ctx, id); err != nil || domain.JobRunning(procs) {
		return
	}
	if err := m.Engine.PruneDind(ctx, id); err != nil {
		m.log().Warn("workloads: dind prune failed", "runner", id, "err", err)
		return
	}
	m.log().Info("workloads: pruned the runner's inner Docker daemon (low disk)", "runner", id,
		"availableBytes", avail, "totalBytes", total)
}
