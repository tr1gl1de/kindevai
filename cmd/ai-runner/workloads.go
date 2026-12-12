package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// ciOptions are the node owner's local workload settings (ai-runner run flags, KIN-225).
type ciOptions struct {
	allowHostSocket bool     // --allow-host-socket: host-socket runners may run here
	dindRepos       []string // --dind-image-repos (nil: domain.DefaultDindImageRepos)
}

func ciOptionsFrom(allowHostSocket bool, dindRepos string) (ciOptions, error) {
	repos, err := domain.ParseDindImageRepos(dindRepos)
	if err != nil {
		return ciOptions{}, fmt.Errorf("--dind-image-repos: %w", err)
	}
	return ciOptions{allowHostSocket: allowHostSocket, dindRepos: repos}, nil
}

// workloadModes are the Docker modes the node offers: dind where the host confines it, isolated always,
// host-socket only with the node owner's opt-in (KIN-225).
func workloadModes(dindSupported, allowHostSocket bool) []string {
	var modes []string
	if dindSupported {
		modes = append(modes, protocol.DockerModeDind)
	}
	modes = append(modes, protocol.DockerModeIsolated)
	if allowHostSocket {
		modes = append(modes, protocol.DockerModeHostSocket)
	}
	return modes
}

// newCIWorkloads builds the manager. What the node can run is checked now and, while it refuses, again every
// minute (Docker may come up after the agent): a missing piece is a refusal reported to the Control Plane (fail
// closed), never a reason for the daemon to stop: Docker unreachable (docker_unavailable), slices that cannot be
// managed (cgroup_unsupported), or AI sessions that would not run in the strict sandbox (strict_sandbox_required).
func newCIWorkloads(ctx context.Context, d *datadir.Dir, node string, opts ciOptions, strict func(ctx context.Context) bool,
	logger *slog.Logger) (*ciWorkloads, error) {
	logger = logger.With("component", "workloads")
	m := &workloads.Manager{Node: node, Store: statefile.File{Path: workloadsStatePath(d)}, Logger: logger,
		ShuttingDown: hostStopping, BootID: func() string { return readBootID(bootIDPath) },
		ShutdownGrace: shutdownGrace(os.Getenv(shutdownGraceEnv))}
	l := &link.Link{Status: m}
	m.CP = l
	if err := m.Open(); err != nil {
		return nil, err
	}
	n := &dockerNode{sock: dockerSocket(), node: node, known: m.Known, workRoot: filepath.Join(d.Path(), "ghr"),
		systemctl: cgroup.ExecSystemctl(systemctlPrefix(os.Geteuid())...), logger: logger, opts: opts}
	m.Engine, m.Slices, m.HostFn, m.Foreign = lazyEngine{n}, lazySlices{n}, n.hostInfo, n.foreign
	m.Refusal = func(ctx context.Context) string {
		if r := n.check(ctx); r != "" {
			return r
		}
		if !strict(ctx) {
			return protocol.RefusedStrictSandbox
		}
		return ""
	}
	w := &ciWorkloads{manager: m, link: l, closeDocker: n.close}
	w.capability = func(ctx context.Context) *protocol.WorkloadsCapability {
		n.check(ctx)
		c := n.capability()
		c.StrictSandbox = strict(ctx)
		if !c.StrictSandbox {
			c.Modes = nil
		}
		return &c
	}
	refused := n.check(ctx)
	logger.Info("CI workloads enabled (--ci-workloads)", "modes", n.capability().Modes, "refused", refused)
	if opts.allowHostSocket {
		logger.Warn("host-socket runners allowed (--allow-host-socket): a job of such a runner is root on this host " +
			"and its containers are not limited")
	}
	return w, nil
}

// recheckEvery: how often a refusing node looks at Docker and its slices again.
const recheckEvery = time.Minute

// errNotReady: Docker or the slices are not usable (yet).
var errNotReady = errors.New("docker or runner slices not available on this node")

// dockerNode is the node's Docker daemon and slice manager, connected lazily.
type dockerNode struct {
	sock, node, workRoot string
	known                func(string) bool
	systemctl            cgroup.Systemctl
	logger               *slog.Logger
	opts                 ciOptions

	mu      sync.Mutex
	checked time.Time
	refused string
	client  *docker.Client
	engine  docker.Port
	slices  cgroup.Manager
	host    workloads.Host
	capab   protocol.WorkloadsCapability
	// the last count of other applications' containers (foreign)
	foreignN  *int
	foreignAt time.Time
}

// check returns the node's refusal ("" ready), connecting again while it refuses (at most every recheckEvery).
func (n *dockerNode) check(ctx context.Context) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.slices != nil || (!n.checked.IsZero() && time.Since(n.checked) < recheckEvery) {
		return n.refused
	}
	n.checked = time.Now()
	n.refused = n.connect(ctx)
	return n.refused
}

// connect (n.mu held) dials Docker, reads its cgroup setup and tries the slice manager on kindevai-ghr.slice.
func (n *dockerNode) connect(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	n.capab = protocol.WorkloadsCapability{PSI: fileExists("/proc/pressure/memory")}
	if n.client == nil {
		c, err := docker.Dial(ctx, n.sock)
		if err != nil {
			n.logger.Warn("CI workloads refused: Docker is not reachable", "socket", n.sock, "err", err)
			return protocol.RefusedDockerUnavailable
		}
		n.client = c
	}
	engine, err := docker.NewEngine(n.client, n.node, n.known)
	if err != nil {
		return protocol.RefusedDockerUnavailable
	}
	info, err := n.client.Info(ctx)
	if err != nil {
		n.logger.Warn("CI workloads refused: Docker does not answer", "err", err)
		return protocol.RefusedDockerUnavailable
	}
	host := domain.HostCgroup{Driver: info.CgroupDriver, Version: info.CgroupVersion, SecurityOptions: info.SecurityOptions}
	n.capab.Docker = true
	n.capab.DockerVersion = info.ServerVersion[:min(len(info.ServerVersion), protocol.MaxMetricNameLen)]
	n.capab.CgroupV2 = host.Version == "2"
	if host.Driver == protocol.CgroupDriverSystemd || host.Driver == protocol.CgroupDriverCgroupfs {
		n.capab.CgroupDriver = host.Driver
	}
	slices, err := cgroup.New(host, n.systemctl)
	if err == nil {
		err = slices.Budget(ctx, 0, 0) // can this agent manage kindevai-ghr.slice at all?
	}
	if err != nil {
		n.logger.Warn("CI workloads refused: runner slices cannot be managed (root, or the polkit rule of "+
			"install.sh --ci-workloads, is needed)", "err", err)
		return protocol.RefusedCgroupUnsupported
	}
	n.engine, n.slices = docker.Port{Engine: engine}, revertTolerant{Manager: slices, log: n.logger}
	n.host = workloads.Host{DindSupported: domain.DindSupported(host.Version, host.SecurityOptions),
		HostSocketPath: n.sock, HostSocketGID: socketGID(n.sock), HostWorkRoot: n.workRoot,
		AllowHostSocket: n.opts.allowHostSocket, DindImageRepos: n.opts.dindRepos}
	n.capab.Modes = workloadModes(n.host.DindSupported, n.opts.allowHostSocket)
	n.logger.Info("CI workloads: Docker and runner slices ready", "docker", n.capab.DockerVersion, "modes", n.capab.Modes)
	return ""
}

func (n *dockerNode) capability() protocol.WorkloadsCapability {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := n.capab
	c.Modes = append([]string(nil), n.capab.Modes...)
	return c
}

// foreignEvery: how long a count of other applications' containers is reused (statuses go out every minute and on
// every change).
const foreignEvery = 30 * time.Second

// foreign counts the containers of other applications on the daemon (nil: unknown, which the Control Plane treats
// as present, KIN-217).
func (n *dockerNode) foreign(ctx context.Context) *int {
	e, _, err := n.ready()
	if err != nil {
		return nil
	}
	n.mu.Lock()
	if !n.foreignAt.IsZero() && time.Since(n.foreignAt) < foreignEvery {
		c := n.foreignN
		n.mu.Unlock()
		return c
	}
	n.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out *int
	if c, err := e.ForeignContainers(ctx); err != nil {
		n.logger.Warn("CI workloads: other containers on the node not counted", "err", err)
	} else {
		c = min(c, protocol.MaxForeignContainers)
		out = &c
	}
	n.mu.Lock()
	n.foreignN, n.foreignAt = out, time.Now()
	n.mu.Unlock()
	return out
}

func (n *dockerNode) hostInfo() workloads.Host {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.host
}

func (n *dockerNode) ready() (docker.Port, cgroup.Manager, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.slices == nil {
		return docker.Port{}, nil, errNotReady
	}
	return n.engine, n.slices, nil
}

func (n *dockerNode) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.client != nil {
		n.client.Close()
	}
}

// lazyEngine is the manager's Docker side before and after Docker became usable.
type lazyEngine struct{ n *dockerNode }

var _ workloads.Engine = lazyEngine{}

func (l lazyEngine) Pull(ctx context.Context, ref string) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Pull(ctx, ref)
}

func (l lazyEngine) Create(ctx context.Context, p domain.Plan) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Create(ctx, p)
}

func (l lazyEngine) Start(ctx context.Context, p domain.Plan) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Start(ctx, p)
}

func (l lazyEngine) Stop(ctx context.Context, id string, timeoutSec int) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Stop(ctx, id, timeoutSec)
}

func (l lazyEngine) Kill(ctx context.Context, id string) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Kill(ctx, id)
}

func (l lazyEngine) Remove(ctx context.Context, id string, volumes bool) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.Remove(ctx, id, volumes)
}

func (l lazyEngine) RemoveVolume(ctx context.Context, id, kind string) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.RemoveVolume(ctx, id, kind)
}

func (l lazyEngine) Containers(ctx context.Context, id string) ([]workloads.Container, error) {
	e, _, err := l.n.ready()
	if err != nil {
		return nil, err
	}
	return e.Containers(ctx, id)
}

func (l lazyEngine) Processes(ctx context.Context, id string) ([]string, error) {
	e, _, err := l.n.ready()
	if err != nil {
		return nil, err
	}
	return e.Processes(ctx, id)
}

func (l lazyEngine) Exec(ctx context.Context, id string, cmd, env []string, user string) (int, []byte, error) {
	e, _, err := l.n.ready()
	if err != nil {
		return -1, nil, err
	}
	return e.Exec(ctx, id, cmd, env, user)
}

func (l lazyEngine) Logs(ctx context.Context, id string, tail, maxBytes int) ([]byte, error) {
	e, _, err := l.n.ready()
	if err != nil {
		return nil, err
	}
	return e.Logs(ctx, id, tail, maxBytes)
}

func (l lazyEngine) DindDisk(ctx context.Context, id string) (int64, int64, error) {
	e, _, err := l.n.ready()
	if err != nil {
		return 0, 0, err
	}
	return e.DindDisk(ctx, id)
}

func (l lazyEngine) PruneDind(ctx context.Context, id string) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.PruneDind(ctx, id)
}

func (l lazyEngine) CleanHostDir(ctx context.Context, id, image, dir string) error {
	e, _, err := l.n.ready()
	if err != nil {
		return err
	}
	return e.CleanHostDir(ctx, id, image, dir)
}

// lazySlices is the manager's slice side before and after the slices became manageable.
type lazySlices struct{ n *dockerNode }

var _ workloads.Slices = lazySlices{}

func (l lazySlices) Parent(id string) string {
	if _, s, err := l.n.ready(); err == nil {
		return s.Parent(id)
	}
	return domain.SliceUnit(id)
}

func (l lazySlices) Apply(ctx context.Context, id string, r domain.Resources) error {
	_, s, err := l.n.ready()
	if err != nil {
		return err
	}
	return s.Apply(ctx, id, r)
}

func (l lazySlices) Budget(ctx context.Context, cpuMillis, memoryBytes int64) error {
	_, s, err := l.n.ready()
	if err != nil {
		return err
	}
	return s.Budget(ctx, cpuMillis, memoryBytes)
}

func (l lazySlices) Remove(ctx context.Context, id string) error {
	_, s, err := l.n.ready()
	if err != nil {
		return err
	}
	return s.Remove(ctx, id)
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

// shutdownGraceEnv is the runners' stop budget on a host shutdown, set by the unit install.sh writes (KIN-216) to
// stay below its TimeoutStopSec.
const shutdownGraceEnv = "KINDEV_RUNNER_SHUTDOWN_GRACE"

// shutdownGrace parses it (a Go duration, 5 s..10 min); anything else: the manager's default.
func shutdownGrace(v string) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d < 5*time.Second || d > 10*time.Minute {
		return 0
	}
	return d
}

// bootIDPath is the kernel's random id of the current boot (Linux): another id than the stored one means the host
// rebooted (KIN-216).
const bootIDPath = "/proc/sys/kernel/random/boot_id"

// readBootID returns the boot id at path ("" unknown: no boot detection, the runners are reconciled as after an
// agent restart).
func readBootID(path string) string {
	b, err := os.ReadFile(path) //nolint:gosec // G304: a fixed kernel file
	if err != nil {
		return ""
	}
	id := strings.TrimSpace(string(b))
	if len(id) > 64 {
		return ""
	}
	return id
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
