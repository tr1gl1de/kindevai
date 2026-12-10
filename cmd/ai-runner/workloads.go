package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/cgroup"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/docker"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/link"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/statefile"
	workloads "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// ciWorkloads is the CI workload manager of a runner started with --ci-workloads (KIN-213, owner decision 3).
type ciWorkloads struct {
	manager *workloads.Manager
	link    *link.Link
	// capability is Capabilities.Workloads; the strict sandbox is checked each time (it can come and go).
	capability  func(ctx context.Context) *protocol.WorkloadsCapability
	closeDocker func()
}

// workloadsStatePath keeps the manager's last valid desired state (it works on while the Control Plane is away).
func workloadsStatePath(d *datadir.Dir) string {
	return filepath.Join(d.Path(), "workloads", "state.json")
}

// dockerSocket is the daemon's unix socket (DOCKER_HOST=unix://… or the default).
func dockerSocket() string {
	if p, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok && p != "" {
		return p
	}
	return "/var/run/docker.sock"
}

// systemctlPrefix: root asks systemd directly; another user needs the polkit rule install.sh writes for
// kindevai*.slice and must never wait for an interactive password.
func systemctlPrefix(euid int) []string {
	if euid == 0 {
		return []string{"systemctl"}
	}
	return []string{"systemctl", "--no-ask-password"}
}

// newCIWorkloads checks what the node can run and builds the manager. Any missing piece is a refusal reported to
// the Control Plane (fail closed), never a reason for the daemon to stop: Docker unreachable (docker_unavailable),
// slices that cannot be managed (cgroup_unsupported), or AI sessions that would not run in the strict sandbox
// (strict_sandbox_required).
func newCIWorkloads(ctx context.Context, d *datadir.Dir, node string, strict func(ctx context.Context) bool,
	logger *slog.Logger) (*ciWorkloads, error) {
	logger = logger.With("component", "workloads")
	m := &workloads.Manager{Node: node, Store: statefile.File{Path: workloadsStatePath(d)}, Logger: logger,
		ShuttingDown: hostStopping}
	l := &link.Link{Status: m}
	m.CP = l
	if err := m.Open(); err != nil {
		return nil, err
	}
	capab := protocol.WorkloadsCapability{}
	refused := ""
	w := &ciWorkloads{manager: m, link: l, closeDocker: func() {}}
	sock := dockerSocket()
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client, err := docker.Dial(dctx, sock)
	if err != nil {
		logger.Warn("CI workloads refused: Docker is not reachable", "socket", sock, "err", err)
		refused = protocol.RefusedDockerUnavailable
	}
	if client != nil {
		w.closeDocker = client.Close
		engine, err := docker.NewEngine(client, node, m.Known)
		if err != nil {
			return nil, err
		}
		host, err := engine.Host(dctx)
		if err != nil {
			refused = protocol.RefusedDockerUnavailable
		}
		info, _ := client.Info(dctx)
		capab.Docker = err == nil
		capab.DockerVersion = info.ServerVersion[:min(len(info.ServerVersion), protocol.MaxMetricNameLen)]
		capab.CgroupV2 = host.Version == "2"
		if host.Driver == protocol.CgroupDriverSystemd || host.Driver == protocol.CgroupDriverCgroupfs {
			capab.CgroupDriver = host.Driver
		}
		slices, err := cgroup.New(host, cgroup.ExecSystemctl(systemctlPrefix(os.Geteuid())...))
		if err == nil {
			err = slices.Budget(dctx, 0, 0) // can this agent manage kindevai-ghr.slice at all?
		}
		if err != nil && refused == "" {
			logger.Warn("CI workloads refused: runner slices cannot be managed (root, or the polkit rule of "+
				"install.sh --ci-workloads, is needed)", "err", err)
			refused = protocol.RefusedCgroupUnsupported
		}
		if err == nil {
			m.Slices = revertTolerant{Manager: slices, log: logger}
		}
		m.Engine = docker.Port{Engine: engine}
		m.Host = workloads.Host{DindSupported: domain.DindSupported(host.Version, host.SecurityOptions),
			HostSocketPath: sock, HostSocketGID: socketGID(sock), HostWorkRoot: filepath.Join(d.Path(), "ghr")}
		if refused == "" {
			capab.Modes = []string{protocol.DockerModeIsolated, protocol.DockerModeHostSocket}
			if m.Host.DindSupported {
				capab.Modes = append([]string{protocol.DockerModeDind}, capab.Modes...)
			}
		}
	}
	capab.PSI = fileExists("/proc/pressure/memory")
	strictOK := strict
	m.Refusal = func(ctx context.Context) string {
		if refused != "" {
			return refused
		}
		if !strictOK(ctx) {
			return protocol.RefusedStrictSandbox
		}
		return ""
	}
	if m.Engine == nil || m.Slices == nil {
		m.Engine, m.Slices = nil, nil // nothing to manage: the manager only reports the refusal
	}
	w.capability = func(ctx context.Context) *protocol.WorkloadsCapability {
		c := capab
		c.StrictSandbox = strictOK(ctx)
		if !c.StrictSandbox {
			c.Modes = nil
		}
		return &c
	}
	logger.Info("CI workloads enabled (--ci-workloads)", "docker", capab.Docker, "modes", capab.Modes,
		"refused", refused)
	return w, nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// socketGID is the group of the Docker socket (host-socket runners join it); 0: unknown.
func socketGID(p string) int {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Gid)
	}
	return 0
}

// hostStopping reports a host shutdown (systemd is stopping), when the agent stops its runners itself.
func hostStopping() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "systemctl", "is-system-running").Output()
	return strings.TrimSpace(string(out)) == "stopping"
}

// revertTolerant: a stopped slice whose runtime drop-ins could not be reverted (no manage-unit-files for a
// non-root agent) is removed as far as the agent can; the drop-ins go with the next reboot.
type revertTolerant struct {
	cgroup.Manager
	log *slog.Logger
}

func (r revertTolerant) Remove(ctx context.Context, id string) error {
	err := r.Manager.Remove(ctx, id)
	if errors.Is(err, cgroup.ErrRevert) {
		r.log.Info("runner slice stopped; its runtime properties stay until a reboot", "runner", id)
		return nil
	}
	return err
}

// Run reconciles until ctx ends (and stops the runners itself on a host shutdown).
func (w *ciWorkloads) Run(ctx context.Context) {
	if w.manager.Engine == nil {
		<-ctx.Done()
		return
	}
	if err := w.manager.Run(ctx); err != nil {
		slog.Default().Error("workload manager stopped", "err", err)
	}
}

// withWorkloads routes workloads.apply and workloads.action to the manager (nil: the runner was started without
// --ci-workloads, and they go on to next, which ignores unknown kinds).
func withWorkloads(w *ciWorkloads, next app.CommandFunc) app.CommandFunc {
	if w == nil {
		return next
	}
	return func(ctx context.Context, c protocol.Command) error {
		if protocol.WorkloadsCommand(c.Kind) {
			return w.manager.Command(ctx, c)
		}
		return next(ctx, c)
	}
}
