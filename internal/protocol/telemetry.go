package protocol

// Runner telemetry (KIN-20, KB KIN-A-18/KIN-A-26): after runner.authorized the runner reports its liveness,
// capabilities and disk metrics. All three are runner → server, fire-and-forget (no ACK). The Control Plane
// stamps them with its own clock; the runner's clock is never trusted. Unknown payload fields are ignored, so a
// newer runner can add fields without being disconnected by an older Control Plane.
const (
	TypeHeartbeat    = "runner.heartbeat"    // every HeartbeatIntervalSeconds
	TypeCapabilities = "runner.capabilities" // after runner.authorized, and again when the tools changed (an SDK install)
	TypeStorage      = "runner.storage"      // after runner.authorized and every StorageIntervalSeconds
)

// Telemetry cadence. The Control Plane marks a runner UNREACHABLE after MissedHeartbeats missed heartbeats.
const (
	HeartbeatIntervalSeconds = 15
	MissedHeartbeats         = 3
	StorageIntervalSeconds   = 300
)

// Bounds of telemetry payloads; a payload beyond them closes the connection with CloseProtocolError.
const (
	MaxTools         = 16
	MaxVolumes       = 8
	MaxParallelSteps = 64 // Capabilities.MaxParallelSteps (KIN-76)
	MaxSeededRepos   = 64 // Capabilities.SeededRepos (KIN-167)
)

// Heartbeat is the payload of runner.heartbeat. Running assignments and capacity arrive with the scheduler
// (KIN-23); until then the heartbeat carries only the runner's send time, informational.
type Heartbeat struct {
	SentAt string `json:"sentAt,omitempty"` // RFC 3339, the runner's clock
	// Usage is the AI CLIs' limit windows (KIN-141), present when they changed since the link's last heartbeat.
	Usage []UsageSnapshot `json:"usage,omitempty"`
}

// Tool is a command-line tool the runner has: on its PATH, beside it, or installed by the runner itself (sdk.go).
type Tool struct {
	Name    string `json:"name"`    // claude, codex, git, docker
	Version string `json:"version"` // first line of `<name> --version`, sanitized; may be empty
}

// Capabilities is the payload of runner.capabilities.
type Capabilities struct {
	OS           string `json:"os"`           // GOOS
	Arch         string `json:"arch"`         // GOARCH
	WSL          bool   `json:"wsl"`          // Linux under WSL2
	Tools        []Tool `json:"tools"`        // found tools only
	StrictEgress bool   `json:"strictEgress"` // the runner can enforce strict egress (KIN-30); false until then
	// MaxParallelSteps is the runner's parallel-step limit set by its operator (KIN-76): the Control Plane assigns
	// it no more steps at once. 0 (or absent): no limit.
	MaxParallelSteps int `json:"maxParallelSteps,omitempty"`
	// SeededRepos are the repositories ("owner/name") the runner's operator gave a local seed checkout (KIN-167,
	// ai-runner run --repo-seed). Names only: the seed's path never leaves the runner. At most MaxSeededRepos.
	SeededRepos []string `json:"seededRepos,omitempty"`
	// Terminal reports that the runner's operator started it with --allow-terminal (KIN-138). Informational: the
	// Control Plane shows it read-only and cannot change it.
	Terminal bool `json:"terminal,omitempty"`
	// Workloads is present only on a runner started with --ci-workloads (KIN-208, owner decision 3): what it can
	// run as GitHub Actions runners. A Control Plane that predates it ignores the field.
	Workloads *WorkloadsCapability `json:"workloads,omitempty"`
	// AgentVersion is the runner's own release (ai-runner version, e.g. "1.4.0" or "dev-abc1234") and Commands the
	// command kinds it implements (KIN-231, see SupportsCommand). Both absent: a runner that predates them.
	AgentVersion string   `json:"agentVersion,omitempty"`
	Commands     []string `json:"commands,omitempty"`
	// ToolOrigins says where the runner got each of Tools, by name (sdk.go: ToolOriginPath, ToolOriginFound,
	// ToolOriginInstalled); Installable are the probed tools it does not have but can install by itself (go, node, npm
	// only). Both absent: a runner that predates them, or one that installs nothing. Read them with ToolOrigin and
	// InstallableTools.
	ToolOrigins map[string]string `json:"toolOrigins,omitempty"`
	Installable []string          `json:"installable,omitempty"`
	// Update is the last self-update the runner found (KIN-232; ai-runner run --self-update): the Control Plane
	// audits a new outcome. Absent: none, or a runner that predates it.
	Update *AgentUpdateResult `json:"update,omitempty"`
}

// Volume roles of runner.storage.
const (
	VolumeWorkspaces  = "workspaces"   // the filesystem holding runner-data (repos, worktrees, sessions)
	VolumeWindowsHost = "windows_host" // WSL2: the Windows volume holding the distro's ext4.vhdx, when visible
	VolumeData        = "data"         // Control Plane: the filesystem holding its data directory (not on the wire)
)

// Volume is one filesystem's metrics (KIN-A-26 disk_total_bytes, disk_available_bytes, disk_free_bytes,
// mount_or_volume_id). Available is what an unprivileged process can still write; used% derives from it.
type Volume struct {
	ID             string `json:"id"`   // mount point of the filesystem, e.g. "/" or "/mnt/c"
	Role           string `json:"role"` // VolumeWorkspaces or VolumeWindowsHost
	Path           string `json:"path"` // the directory measured
	TotalBytes     int64  `json:"totalBytes"`
	AvailableBytes int64  `json:"availableBytes"`
	FreeBytes      int64  `json:"freeBytes"`
}

// Space-consumer categories (KIN-55, KB KIN-A-26): what takes space on a runner, measured only when the runner's
// operator allowed it (ai-runner run --measure-space) and with I/O limits.
const (
	ConsumerRepos          = "repos"           // runner-data/repos: git mirrors
	ConsumerWorkspaces     = "workspaces"      // runner-data/workspaces: workspaces and git worktrees
	ConsumerSessions       = "sessions"        // runner-data/sessions: CLI session storage
	ConsumerSpool          = "spool"           // runner-data/events: the event spool
	ConsumerContainerCache = "container_cache" // images, build cache and volumes reported by `docker system df`
)

// MaxConsumers bounds a measurement.
const MaxConsumers = 8

// SpaceConsumer is the size of one category; Partial means the walk stopped at its entry or time limit (Bytes is a
// lower bound).
type SpaceConsumer struct {
	Category string `json:"category"`
	Bytes    int64  `json:"bytes"`
	Entries  int64  `json:"entries"`
	Partial  bool   `json:"partial,omitempty"`
}

// MaxMirrors bounds the per-mirror breakdown of a measurement (KIN-168); mirrors beyond it are counted in the repos
// category only.
const MaxMirrors = 256

// MirrorUsage is the disk usage of one repository mirror (runner-data/repos/<owner>/<name>.git, KIN-168). Names
// only: the runner never reports a path. Partial means the walk stopped before it finished this mirror.
type MirrorUsage struct {
	Repository string `json:"repository"` // "owner/name"
	Bytes      int64  `json:"bytes"`
	Partial    bool   `json:"partial,omitempty"`
}

// SpaceConsumers is one measurement; the runner attaches it to the first runner.storage after it finished.
// Mirrors breaks the repos category down per repository mirror (KIN-168); a Control Plane that predates it ignores it.
type SpaceConsumers struct {
	Items   []SpaceConsumer `json:"items"`
	Mirrors []MirrorUsage   `json:"mirrors,omitempty"`
}

// Storage is the payload of runner.storage. Consumers is optional (KIN-55); a Control Plane that predates it
// ignores the field.
type Storage struct {
	Volumes   []Volume        `json:"volumes"`
	Consumers *SpaceConsumers `json:"consumers,omitempty"`
}
