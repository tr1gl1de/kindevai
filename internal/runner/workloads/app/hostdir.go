package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// host-socket runners (KIN-217): the job's containers are siblings on the host's daemon, so the runner's work
// directory is a host directory bound at the same path (<data dir>/ghr/<id>/work). The agent creates it before the
// containers (the daemon refuses a missing bind source) and removes it with the runner: only that directory, never
// anything else on the host. A symlink in its place is never followed (KIN-225). The Lstat checks are not race-free
// against a host-socket job container that still runs (it could swap the directory between check and use), but
// such a container is root on the host already: the checks stop mistakes and stale links, not that job.

// errNotOwnDir: a path of a runner's host directory is a symlink or not a directory.
var errNotOwnDir = errors.New("not a plain directory (a symlink is never followed)")

// host is what the manager knows about the node now.
func (m *Manager) host() Host {
	if m.HostFn != nil {
		return m.HostFn()
	}
	return m.Host
}

// prepareHostWorkDir creates a host-socket plan's work directory (the engine's Start makes it the runner user's):
// <root>/<id> and <root>/<id>/work are created, or used when they are plain directories already.
func prepareHostWorkDir(p domain.Plan) error {
	if p.Mode != domain.ModeHostSocket {
		return nil
	}
	dir := filepath.Dir(p.WorkDir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o750); err != nil { // the work root (<data dir>/ghr)
		return fmt.Errorf("preparing the host work directory: %w", err)
	}
	for _, d := range []string{dir, p.WorkDir} {
		if err := plainDir(d, true); err != nil {
			return fmt.Errorf("preparing the host work directory: %w", err)
		}
	}
	return nil
}

// plainDir checks that d is a directory and not a symlink; with create, a missing d is made (0750).
func plainDir(d string, create bool) error {
	fi, err := os.Lstat(d)
	if create && errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(d, 0o750); err != nil {
			return err
		}
		fi, err = os.Lstat(d)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("%s: %w", d, errNotOwnDir)
	}
	return nil
}

// hostWorkDir is the runner's own host directory (<root>/<id>), "" when it has none.
func (m *Manager) hostWorkDir(r Runner) string {
	if r.Spec.EffectiveDockerMode() != domain.ModeHostSocket || !domain.ValidRunnerID(r.Spec.ID) {
		return ""
	}
	host := m.host()
	if host.HostWorkRoot == "" || !path.IsAbs(host.HostWorkRoot) {
		return ""
	}
	return filepath.Join(host.HostWorkRoot, r.Spec.ID)
}

// cleanHostWorkDir empties the work directory from inside the runner container as root: the job's files belong
// to the runner user (and to root, from job containers), which a non-root agent cannot delete. Best effort: the
// container may already be gone (removeHostWorkDir then uses a helper container).
func (m *Manager) cleanHostWorkDir(ctx context.Context, id string, r Runner) {
	dir := m.hostWorkDir(r)
	if dir == "" || plainDir(dir, false) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
	defer cancel()
	work := filepath.Join(dir, "work")
	if code, _, err := m.Engine.Exec(ctx, id, []string{"find", work, "-mindepth", "1", "-delete"}, nil, "root"); err != nil || code != 0 {
		m.log().Info("workloads: the host work directory was not emptied from the container", "runner", id, "code", code, "err", err)
	}
}

// removeHostWorkDir removes the runner's host directory after its containers, never anything outside
// <root>/<id>: a symlink there is removed as a link. What a non-root agent cannot delete (files root left from job
// containers) is emptied by a short-lived helper container from the runner's own pinned image (KIN-225); what is
// left even then is logged.
func (m *Manager) removeHostWorkDir(ctx context.Context, r Runner) {
	dir := m.hostWorkDir(r)
	if dir == "" {
		return
	}
	switch err := plainDir(dir, false); {
	case errors.Is(err, fs.ErrNotExist):
		return
	case errors.Is(err, errNotOwnDir):
		m.log().Warn("workloads: the host work directory is not a plain directory; removing only the link", "runner", r.Spec.ID, "dir", dir)
		if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
			m.log().Warn("workloads: the host work directory could not be removed", "runner", r.Spec.ID, "dir", dir, "err", err)
		}
		return
	case err != nil:
		m.log().Warn("workloads: the host work directory could not be removed", "runner", r.Spec.ID, "dir", dir, "err", err)
		return
	}
	if os.RemoveAll(dir) == nil {
		return
	}
	img, err := domain.ParseImageRef(r.Spec.Image)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, ExecTimeout)
		err = m.Engine.CleanHostDir(ctx, r.Spec.ID, img.Pinned(), dir)
		cancel()
	}
	if err == nil {
		err = os.RemoveAll(dir)
	}
	if err != nil {
		m.log().Warn("workloads: the host work directory could not be removed", "runner", r.Spec.ID, "dir", dir, "err", err)
	}
}
