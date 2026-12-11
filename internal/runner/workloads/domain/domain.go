// Package domain holds the agent's pure rules for CI workloads (GitHub Actions runners managed on this node, KIN-206
// epic, KIN-212): which Docker objects belong to Kindevai, how they are named, how a runner's resources translate to
// its systemd slice / cgroup and its containers, and which containers a runner consists of in each Docker mode
// (KB KIN-A-31 §3.2–3.4). No I/O.
//
// Ownership is never inferred from a name or an image: an object belongs to a runner only when its labels name this
// node and a runner id the agent's local registry knows (Owner.Owns). Names are deterministic only so that a second
// create of the same runner conflicts instead of duplicating.
package domain

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	// ErrInvalidSpec: a runner spec or host description the agent refuses.
	ErrInvalidSpec = errors.New("invalid workload spec")
	// ErrImageNotPinned: an image reference that is not pinned by digest (or uses the tag latest).
	ErrImageNotPinned = errors.New("image must be pinned by digest (never latest)")
	// ErrCgroupUnsupported: the host cannot confine the mode to the runner's slice (cgroup v1 without a private
	// cgroup namespace for dind, cgroup v1 with the cgroupfs driver): fail closed.
	ErrCgroupUnsupported = errors.New("cgroup setup cannot confine this runner")
	// ErrHostSocketNotAllowed: the node owner did not opt in to host-socket runners on this node (KIN-225).
	ErrHostSocketNotAllowed = errors.New("host-socket runners are not allowed on this node (ai-runner run --allow-host-socket)")
	// ErrSidecarImageNotAllowed: the privileged dind sidecar's image is not a docker:*-dind image of an allowed
	// repository (KIN-225).
	ErrSidecarImageNotAllowed = errors.New("dind sidecar image not allowed (docker:<version>-dind@sha256 only, see --dind-image-repos)")
)

// Labels on every Docker object the agent creates.
const (
	LabelOwner  = "io.kindevai.owner"    // the node (agent) id
	LabelRunner = "io.kindevai.ghrunner" // the runner id, [a-z0-9]{1,32}
	LabelRole   = "io.kindevai.role"     // RoleRunner, RoleDind, "network", "volume-<kind>"
)

// Container roles.
const (
	RoleRunner = "runner" // the actions/runner container
	RoleDind   = "dind"   // the per-runner docker:dind sidecar
	// RoleCleanup is the short-lived helper that empties a host-socket runner's host directory as root (KIN-225).
	RoleCleanup = "cleanup"
	roleNet     = "network"
	roleVolume  = "volume-"
)

// Volume kinds.
const (
	VolumeWork      = "work"       // the runner's _work, shared with the sidecar at the same path
	VolumeExternals = "externals"  // the runner's externals (node for JS actions), shared at the same path
	VolumeSocket    = "dockersock" // the dind unix socket
	VolumeDocker    = "docker"     // the sidecar's /var/lib/docker
)

// Docker modes (protocol.DockerMode*).
const (
	ModeDind       = "dind"
	ModeIsolated   = "isolated"
	ModeHostSocket = "host-socket"
)

// Paths inside the containers (facts of ghcr.io/actions/actions-runner verified 10.12.2026: user runner uid 1001,
// group docker gid 123, home /home/runner, no ENTRYPOINT).
const (
	RunnerHome   = "/home/runner"
	WorkDir      = RunnerHome + "/_work"
	ExternalsDir = RunnerHome + "/externals"
	SocketDir    = "/run/kindevai-docker"
	DindRunDir   = "/run" // the sidecar's tmpfs (SocketDir, a volume, is mounted inside it)
	DockerHost   = "unix://" + SocketDir + "/docker.sock"
	RunnerUser   = "runner"
	RunnerUID    = 1001
	DockerGID    = 123
	// StopTimeoutSec: docker stop -t for the runner (KIN-A-31 §3.7: the listener waits up to 30 s on SIGTERM).
	StopTimeoutSec = 40
)

// Bounds.
const (
	MaxCPUMillis   = 1024 * 1000
	MinMemoryBytes = 512 << 20
	MaxBytes       = 1 << 50
	MaxCPUWeight   = 10000
	maxEnv         = 64
	maxEnvLen      = 4096
	maxCmd         = 64
)

// repoPattern is an image repository: registry[:port]/path, lower case.
const repoPattern = `[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*`

var (
	runnerIDRE = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	nodeIDRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	imageRE    = regexp.MustCompile(`^(` + repoPattern + `)` +
		`(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127}))?@(sha256:[0-9a-f]{64})$`)
	envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	repoRE    = regexp.MustCompile(`^` + repoPattern + `$`)
)

// ValidRunnerID reports whether id is a runner id ([a-z0-9]{1,32}; it names the systemd slice, so no '-').
func ValidRunnerID(id string) bool { return runnerIDRE.MatchString(id) }

// ValidNodeID reports whether id can be the owner label of this node.
func ValidNodeID(id string) bool { return nodeIDRE.MatchString(id) }

// ContainerName is the deterministic name of a runner's container.
func ContainerName(id, role string) string { return "kindevai-ghr-" + id + "-" + role }

// VolumeName is the deterministic name of a runner's volume.
func VolumeName(id, kind string) string { return "kindevai-ghr-" + id + "-" + kind }

// NetworkName is the runner's bridge network.
func NetworkName(id string) string { return "kindevai-ghr-" + id }

// BudgetSlice is the parent slice of every runner: the node's CI budget.
const BudgetSlice = "kindevai-ghr.slice"

// SliceUnit is the runner's systemd slice; systemd nests it as kindevai.slice/kindevai-ghr.slice/<unit>.
func SliceUnit(id string) string { return "kindevai-ghr-" + id + ".slice" }

// SliceCgroupPath is the runner slice's cgroup (relative to the cgroup v2 mount).
func SliceCgroupPath(id string) string {
	return "/kindevai.slice/kindevai-ghr.slice/" + SliceUnit(id)
}

// CgroupfsParent is the runner's cgroup with Docker's cgroupfs driver (relative to the cgroup v2 mount).
func CgroupfsParent(id string) string { return "/kindevai/ghr-" + id }

// Labels returns the ownership labels of an object with role.
func Labels(node, runnerID, role string) map[string]string {
	return map[string]string{LabelOwner: node, LabelRunner: runnerID, LabelRole: role}
}

// Owner decides ownership: Node is this agent's id, Known the local registry of runner ids.
type Owner struct {
	Node  string
	Known func(id string) bool
}

// Owns returns the runner id and role of an object with labels when it belongs to this node and a known runner.
// Both checks must pass (labels and the registry); anything else is foreign and never touched.
func (o Owner) Owns(labels map[string]string) (id, role string, ok bool) {
	if !ValidNodeID(o.Node) || o.Known == nil || labels[LabelOwner] != o.Node {
		return "", "", false
	}
	id, role = labels[LabelRunner], labels[LabelRole]
	if !ValidRunnerID(id) || !o.Known(id) || !validRole(role) {
		return "", "", false
	}
	return id, role, true
}

func validRole(r string) bool {
	switch r {
	case RoleRunner, RoleDind, RoleCleanup, roleNet:
		return true
	}
	k, ok := strings.CutPrefix(r, roleVolume)
	return ok && (k == VolumeWork || k == VolumeExternals || k == VolumeSocket || k == VolumeDocker || k == VolumeConfig)
}

// VolumeRole is the role label of a volume of kind.
func VolumeRole(kind string) string { return roleVolume + kind }

// NetworkRole is the role label of a runner's network.
const NetworkRole = roleNet

// ImageRef is an image reference pinned by digest.
type ImageRef struct {
	Repository string // registry/path, lower case
	Tag        string // informational only ("" when absent); never "latest"
	Digest     string // sha256:<64 hex>
}

// ParseImageRef accepts only repo[:tag]@sha256:<digest> with a tag other than latest.
func ParseImageRef(ref string) (ImageRef, error) {
	m := imageRE.FindStringSubmatch(ref)
	if len(ref) > 255 || m == nil || m[2] == "latest" {
		return ImageRef{}, fmt.Errorf("%w: %q", ErrImageNotPinned, ref)
	}
	return ImageRef{Repository: m[1], Tag: m[2], Digest: m[3]}, nil
}

// Valid reports whether r came from ParseImageRef.
func (r ImageRef) Valid() bool {
	_, err := ParseImageRef(r.String())
	return r.Repository != "" && err == nil
}

// Pinned is repository@digest, what the agent pulls and runs.
func (r ImageRef) Pinned() string { return r.Repository + "@" + r.Digest }

// String is the full reference.
func (r ImageRef) String() string {
	if r.Tag == "" {
		return r.Pinned()
	}
	return r.Repository + ":" + r.Tag + "@" + r.Digest
}

// DefaultDindImageRepos is where the dind sidecar's image may come from unless the node owner lists others with
// ai-runner run --dind-image-repos (KIN-225): the official Docker image.
var DefaultDindImageRepos = []string{"docker.io/library/docker"}

// NormalizeRepository spells a Docker Hub repository the way the daemon does: docker → docker.io/library/docker,
// index.docker.io/x/y → docker.io/x/y. Other registries are unchanged.
func NormalizeRepository(repo string) string {
	first, rest, ok := strings.Cut(repo, "/")
	switch {
	case !ok:
		return "docker.io/library/" + repo
	case first == "index.docker.io":
		return NormalizeRepository("docker.io/" + rest)
	case first != "docker.io" && !strings.ContainsAny(first, ".:") && first != "localhost":
		return "docker.io/" + repo // a Docker Hub user's repository
	case first == "docker.io" && !strings.Contains(rest, "/"):
		return "docker.io/library/" + rest
	}
	return repo
}

// DindImageAllowed reports whether a dind sidecar may run r: pinned by digest, a *-dind tag, from one of repos
// (nil: DefaultDindImageRepos), compared normalized. The sidecar is privileged, so the agent checks this itself
// whatever the Control Plane sends (KIN-225).
func DindImageAllowed(r ImageRef, repos []string) bool {
	if !r.Valid() || len(r.Tag) <= len("-dind") || !strings.HasSuffix(r.Tag, "-dind") {
		return false
	}
	if repos == nil {
		repos = DefaultDindImageRepos
	}
	want := NormalizeRepository(r.Repository)
	return slices.ContainsFunc(repos, func(x string) bool { return NormalizeRepository(x) == want })
}

// ParseDindImageRepos parses --dind-image-repos: comma-separated repositories without tag or digest, returned
// normalized; empty means the default (nil).
func ParseDindImageRepos(s string) ([]string, error) {
	var out []string
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if len(f) > 255 || !repoRE.MatchString(f) {
			return nil, fmt.Errorf("dind image repository %q: want registry/path, lower case, without tag or digest", f)
		}
		out = append(out, NormalizeRepository(f))
	}
	return out, nil
}

// Resources are a runner's limits: CPU in millicores, memory and swap in bytes, CPU weight 1..10000 (0: default).
type Resources struct {
	CPUMillis   int64
	MemoryBytes int64
	SwapBytes   int64
	CPUWeight   int
}

// Validate checks the bounds.
func (r Resources) Validate() error {
	switch {
	case r.CPUMillis <= 0 || r.CPUMillis > MaxCPUMillis:
		return fmt.Errorf("%w: cpu", ErrInvalidSpec)
	case r.MemoryBytes < MinMemoryBytes || r.MemoryBytes > MaxBytes:
		return fmt.Errorf("%w: memory", ErrInvalidSpec)
	case r.SwapBytes < 0 || r.SwapBytes > MaxBytes:
		return fmt.Errorf("%w: swap", ErrInvalidSpec)
	case r.CPUWeight < 0 || r.CPUWeight > MaxCPUWeight:
		return fmt.Errorf("%w: cpu weight", ErrInvalidSpec)
	}
	return nil
}

// cpuPercent rounds millicores to whole percent (systemd CPUQuota), at least 1%.
func cpuPercent(millis int64) int64 { return max(1, (millis+5)/10) }

// SystemdProperties are the slice properties for `systemctl set-property --runtime`.
func (r Resources) SystemdProperties() []string {
	w := ""
	if r.CPUWeight > 0 {
		w = strconv.Itoa(r.CPUWeight)
	}
	return []string{"CPUAccounting=yes", "MemoryAccounting=yes",
		"CPUQuota=" + strconv.FormatInt(cpuPercent(r.CPUMillis), 10) + "%",
		"MemoryMax=" + strconv.FormatInt(r.MemoryBytes, 10),
		"MemorySwapMax=" + strconv.FormatInt(r.SwapBytes, 10),
		"CPUWeight=" + w}
}

// CgroupfsFiles are the cgroup v2 interface files of the runner's cgroup (period 100 ms).
func (r Resources) CgroupfsFiles() map[string]string {
	w := 100
	if r.CPUWeight > 0 {
		w = r.CPUWeight
	}
	return map[string]string{
		"cpu.max":         strconv.FormatInt(r.CPUMillis*100, 10) + " 100000",
		"memory.max":      strconv.FormatInt(r.MemoryBytes, 10),
		"memory.swap.max": strconv.FormatInt(r.SwapBytes, 10),
		"cpu.weight":      strconv.Itoa(w),
	}
}

// DockerLimits are the per-container limits (NanoCpus, Memory, MemorySwap = memory+swap). Every container of the
// runner gets the runner's full limit; the slice caps their sum.
func (r Resources) DockerLimits() (nanoCPUs, memory, memorySwap int64) {
	return r.CPUMillis * 1_000_000, r.MemoryBytes, r.MemoryBytes + r.SwapBytes
}

// BudgetProperties are the properties of BudgetSlice (0: unlimited).
func BudgetProperties(cpuMillis, memoryBytes int64) []string {
	p := []string{"CPUAccounting=yes", "MemoryAccounting=yes", "CPUQuota=", "MemoryMax=infinity"}
	if cpuMillis > 0 {
		p[2] = "CPUQuota=" + strconv.FormatInt(cpuPercent(cpuMillis), 10) + "%"
	}
	if memoryBytes > 0 {
		p[3] = "MemoryMax=" + strconv.FormatInt(memoryBytes, 10)
	}
	return p
}

// DindSupported reports whether a dind sidecar's nested containers stay in its cgroup: cgroup v2, or cgroup v1
// with private cgroup namespaces (Docker lists "name=cgroupns" in its security options). Otherwise fail closed.
func DindSupported(cgroupVersion string, securityOptions []string) bool {
	if cgroupVersion == "2" {
		return true
	}
	if cgroupVersion != "1" {
		return false
	}
	for _, o := range securityOptions {
		if o == "name=cgroupns" {
			return true
		}
	}
	return false
}

// Docker cgroup drivers.
const (
	CgroupDriverSystemd  = "systemd"
	CgroupDriverCgroupfs = "cgroupfs"
)

// HostCgroup is the Docker daemon's cgroup setup (docker info: CgroupDriver, CgroupVersion, SecurityOptions).
type HostCgroup struct {
	Driver          string // "systemd" | "cgroupfs"
	Version         string // "1" | "2"
	SecurityOptions []string
}

// Spec is what the agent runs for one runner (mapped from protocol.WorkloadRunner by the workload manager).
type Spec struct {
	ID                string
	Image             ImageRef
	SidecarImage      ImageRef // dind only
	Mode              string   // "" = dind
	TrustedHostSocket bool     // the Owner's opt-in that ModeHostSocket requires
	HostWorkDir       string   // host-socket only: absolute host directory bound at the same path
	Resources         Resources
	Cmd               []string // the runner container's command (the image has no ENTRYPOINT)
	Env               []string // non-secret NAME=value; secrets go only through Exec
}

// Host describes the node for a plan.
type Host struct {
	Node           string
	CgroupParent   string // from the slice manager: kindevai-ghr-<id>.slice or /kindevai/ghr-<id>
	DindSupported  bool
	HostSocketPath string // host-socket only
	HostSocketGID  int    // host-socket only: the socket's group, added to the runner
	// AllowHostSocket is the node owner's local opt-in to host-socket runners (ai-runner run --allow-host-socket,
	// KIN-225), needed on top of the Owner's trust in the spec.
	AllowHostSocket bool
	// DindImageRepos are the repositories the dind sidecar's image may come from (nil: DefaultDindImageRepos).
	DindImageRepos []string
}

// Mount types.
const (
	MountVolume = "volume"
	MountBind   = "bind"
	MountTmpfs  = "tmpfs" // the dind sidecar's /run only (KIN-217)
)

// Mount is one mount of a container.
type Mount struct {
	Type, Source, Target string
}

// VolumeSpec is a named volume of the runner.
type VolumeSpec struct {
	Kind, Name string
	Labels     map[string]string
}

// NetworkSpec is the runner's bridge network.
type NetworkSpec struct {
	Name   string
	Labels map[string]string
}

// ContainerSpec is one container to create.
type ContainerSpec struct {
	Role, Name, Image string
	Entrypoint, Cmd   []string // nil: the image's
	Env               []string
	User              string
	Labels            map[string]string
	Mounts            []Mount
	Privileged        bool
	CgroupnsPrivate   bool
	Init              bool
	CgroupParent      string
	NanoCPUs          int64
	Memory            int64
	MemorySwap        int64
	Network           string
	GroupAdd          []string
	StopTimeout       int
}

// Plan is everything a runner consists of. Containers are in creation order: the runner first, so that its image's
// externals fill the empty shared volume; the sidecar is started first.
type Plan struct {
	ID         string
	Mode       string
	Network    *NetworkSpec
	Volumes    []VolumeSpec
	Containers []ContainerSpec
	WorkDir    string // the runner's --work directory
	ConfigDir  string // the runner's registration (config volume), the runner user's with mode 0700
}

// NewPlan builds the runner's containers, volumes and network for its Docker mode.
func NewPlan(h Host, s Spec) (Plan, error) {
	mode := s.Mode
	if mode == "" {
		mode = ModeDind
	}
	switch {
	case !ValidRunnerID(s.ID):
		return Plan{}, fmt.Errorf("%w: runner id", ErrInvalidSpec)
	case !ValidNodeID(h.Node):
		return Plan{}, fmt.Errorf("%w: node id", ErrInvalidSpec)
	case h.CgroupParent == "":
		return Plan{}, fmt.Errorf("%w: no cgroup parent", ErrInvalidSpec)
	case !s.Image.Valid():
		return Plan{}, fmt.Errorf("%w: %w", ErrInvalidSpec, ErrImageNotPinned)
	case len(s.Cmd) > maxCmd:
		return Plan{}, fmt.Errorf("%w: cmd", ErrInvalidSpec)
	}
	if err := s.Resources.Validate(); err != nil {
		return Plan{}, err
	}
	if err := validEnv(s.Env); err != nil {
		return Plan{}, err
	}
	cpus, mem, memSwap := s.Resources.DockerLimits()
	net := &NetworkSpec{Name: NetworkName(s.ID), Labels: Labels(h.Node, s.ID, roleNet)}
	p := Plan{ID: s.ID, Mode: mode, Network: net, WorkDir: WorkDir, ConfigDir: ConfigDir}
	vol := func(kind string) Mount {
		p.Volumes = append(p.Volumes, VolumeSpec{Kind: kind, Name: VolumeName(s.ID, kind), Labels: Labels(h.Node, s.ID, VolumeRole(kind))})
		return Mount{Type: MountVolume, Source: VolumeName(s.ID, kind)}
	}
	at := func(m Mount, target string) Mount { m.Target = target; return m }
	runner := ContainerSpec{Role: RoleRunner, Name: ContainerName(s.ID, RoleRunner), Image: s.Image.Pinned(),
		Cmd: s.Cmd, Env: append([]string(nil), s.Env...), User: RunnerUser, Labels: Labels(h.Node, s.ID, RoleRunner),
		Init: true, CgroupParent: h.CgroupParent, NanoCPUs: cpus, Memory: mem, MemorySwap: memSwap,
		Network: net.Name, StopTimeout: StopTimeoutSec}
	switch mode {
	case ModeIsolated:
		runner.Mounts = []Mount{at(vol(VolumeWork), WorkDir), at(vol(VolumeExternals), ExternalsDir)}
		p.Containers = []ContainerSpec{runner}
	case ModeDind:
		if !s.SidecarImage.Valid() {
			return Plan{}, fmt.Errorf("%w: sidecar image", ErrInvalidSpec)
		}
		if !DindImageAllowed(s.SidecarImage, h.DindImageRepos) {
			return Plan{}, fmt.Errorf("%w: %s", ErrSidecarImageNotAllowed, s.SidecarImage)
		}
		if !h.DindSupported {
			return Plan{}, ErrCgroupUnsupported
		}
		work, ext, sock := at(vol(VolumeWork), WorkDir), at(vol(VolumeExternals), ExternalsDir), at(vol(VolumeSocket), SocketDir)
		data := at(vol(VolumeDocker), "/var/lib/docker")
		runner.Mounts = []Mount{work, ext, sock}
		runner.Env = append(runner.Env, "DOCKER_HOST="+DockerHost)
		dind := ContainerSpec{Role: RoleDind, Name: ContainerName(s.ID, RoleDind), Image: s.SidecarImage.Pinned(),
			Cmd: []string{"dockerd", "--host=" + DockerHost, "--group=" + strconv.Itoa(DockerGID)},
			Env: []string{"DOCKER_TLS_CERTDIR="}, Labels: Labels(h.Node, s.ID, RoleDind),
			// /run is a tmpfs: pid files of the inner dockerd/containerd never survive a stop (KIN-217).
			Mounts: []Mount{{Type: MountTmpfs, Target: DindRunDir}, work, ext, sock, data}, Privileged: true, CgroupnsPrivate: true,
			CgroupParent: h.CgroupParent, NanoCPUs: cpus, Memory: mem, MemorySwap: memSwap, Network: net.Name,
			StopTimeout: StopTimeoutSec}
		p.Containers = []ContainerSpec{runner, dind}
	case ModeHostSocket:
		switch {
		case !s.TrustedHostSocket:
			return Plan{}, fmt.Errorf("%w: host-socket needs the Owner's explicit trust", ErrInvalidSpec)
		case !h.AllowHostSocket:
			return Plan{}, ErrHostSocketNotAllowed
		case !path.IsAbs(s.HostWorkDir) || path.Clean(s.HostWorkDir) != s.HostWorkDir || s.HostWorkDir == "/":
			return Plan{}, fmt.Errorf("%w: host work dir", ErrInvalidSpec)
		case !path.IsAbs(h.HostSocketPath) || h.HostSocketGID <= 0:
			return Plan{}, fmt.Errorf("%w: host socket", ErrInvalidSpec)
		}
		// Job containers are siblings on the host daemon: the work dir must exist at the same path on the host.
		runner.Mounts = []Mount{{Type: MountBind, Source: s.HostWorkDir, Target: s.HostWorkDir},
			at(vol(VolumeExternals), ExternalsDir),
			{Type: MountBind, Source: h.HostSocketPath, Target: "/var/run/docker.sock"}}
		runner.GroupAdd = []string{strconv.Itoa(h.HostSocketGID)}
		p.WorkDir = s.HostWorkDir
		p.Containers = []ContainerSpec{runner}
	default:
		return Plan{}, fmt.Errorf("%w: docker mode", ErrInvalidSpec)
	}
	// The registration (KIN-213) is mounted only into the runner container, never into a sidecar.
	p.Containers[0].Mounts = append(p.Containers[0].Mounts, at(vol(VolumeConfig), ConfigDir))
	return p, nil
}

func validEnv(env []string) error {
	if len(env) > maxEnv {
		return fmt.Errorf("%w: env", ErrInvalidSpec)
	}
	for _, e := range env {
		name, _, ok := strings.Cut(e, "=")
		if !ok || !envNameRE.MatchString(name) || len(e) > maxEnvLen || strings.ContainsAny(e, "\x00\n\r") ||
			name == "DOCKER_HOST" {
			return fmt.Errorf("%w: env", ErrInvalidSpec)
		}
	}
	return nil
}
