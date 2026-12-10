package app

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// host-socket runners (KIN-217): the job's containers are siblings on the host's daemon, so the runner's work
// directory is a host directory bound at the same path (<data dir>/ghr/<id>/work). The agent creates it before the
// containers (the daemon refuses a missing bind source) and removes it with the runner: only that directory, never
// anything else on the host.

// prepareHostWorkDir creates a host-socket plan's work directory (the engine's Start makes it the runner user's).
func prepareHostWorkDir(p domain.Plan) error {
	if p.Mode != domain.ModeHostSocket {
		return nil
	}
	if err := os.MkdirAll(p.WorkDir, 0o750); err != nil {
		return fmt.Errorf("preparing the host work directory: %w", err)
	}
	return nil
}

// hostWorkDir is the runner's own host directory (<root>/<id>), "" when it has none.
func (m *Manager) hostWorkDir(r Runner) string {
	if r.Spec.EffectiveDockerMode() != domain.ModeHostSocket || !domain.ValidRunnerID(r.Spec.ID) {
		return ""
	}
	host := m.Host
	if m.HostFn != nil {
		host = m.HostFn()
	}
	if host.HostWorkRoot == "" || !path.IsAbs(host.HostWorkRoot) {
		return ""
	}
	return filepath.Join(host.HostWorkRoot, r.Spec.ID)
}

// cleanHostWorkDir empties the work directory from inside the runner container as root: the job's files belong
// to the runner user (and to root, from job containers), which a non-root agent cannot delete. Best effort: the
// container may already be gone.
func (m *Manager) cleanHostWorkDir(ctx context.Context, id string, r Runner) {
	dir := m.hostWorkDir(r)
	if dir == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	defer cancel()
	work := filepath.Join(dir, "work")
	if code, _, err := m.Engine.Exec(ctx, id, []string{"find", work, "-mindepth", "1", "-delete"}, nil, "root"); err != nil || code != 0 {
		m.log().Info("workloads: the host work directory was not emptied from the container", "runner", id, "code", code, "err", err)
	}
}

// removeHostWorkDir removes the runner's host directory after its containers (best effort: what a non-root agent
// cannot delete is logged; it is never anything outside <root>/<id>).
func (m *Manager) removeHostWorkDir(r Runner) {
	if dir := m.hostWorkDir(r); dir != "" {
		if err := os.RemoveAll(dir); err != nil {
			m.log().Warn("workloads: the host work directory could not be removed", "runner", r.Spec.ID, "dir", dir, "err", err)
		}
	}
}
