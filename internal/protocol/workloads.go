package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Schedule.Validate checks IANA names the same way on every host
	"unicode"
)

// CI workloads: GitHub Actions self-hosted runners managed by the agent (KIN-206 epic, contracts KIN-208, KB
// KIN-A-31 §4 and KIN-A-18). The protocol version does not change: everything here is additive.
//
//   - workloads.apply and workloads.action are command kinds on the durable command channel (runner.command):
//     ordered, re-sent until ACKed, idempotent by command id. A runner that predates them ACKs and ignores them
//     like any unknown kind; the Control Plane sends them only to a runner whose Capabilities.Workloads lists modes.
//   - The other messages are envelope types outside the channel, fire-and-forget. A Control Plane closes the
//     connection on an unknown type, so a runner sends runner.metrics only when runner.authorized granted
//     GrantMetrics, and runner.workloads.*, workloads.token.request and workloads.labels.request only when it
//     granted GrantWorkloads. The Control Plane sends workloads.token and workloads.labels.result only in answer to
//     a request, i.e. only to a runner that understands them.
//
// Owner decisions (KIN-A-31 §9): Docker access is opt-in (`ai-runner … --ci-workloads`) and a runner with it runs AI
// sessions only in the strict sandbox, else it refuses workloads (fail closed); the default Docker mode is dind;
// registration is persistent and drains by removing the runner's labels; the registration token is never stored.
const (
	CommandWorkloadsApply  = "workloads.apply"  // body: WorkloadsApply (the node's full desired state)
	CommandWorkloadsAction = "workloads.action" // body: WorkloadsAction (one operation on one runner)

	TypeWorkloadsStatus        = "runner.workloads.status"  // runner → server: WorkloadsStatus
	TypeWorkloadsLogs          = "runner.workloads.logs"    // runner → server: WorkloadsLogs (answer to op logs)
	TypeWorkloadsTokenRequest  = "workloads.token.request"  // runner → server: WorkloadsTokenRequest
	TypeWorkloadsToken         = "workloads.token"          // server → runner: WorkloadsToken (never stored)
	TypeWorkloadsLabelsRequest = "workloads.labels.request" // runner → server: WorkloadsLabelsRequest
	TypeWorkloadsLabelsResult  = "workloads.labels.result"  // server → runner: WorkloadsLabelsResult
)

// Grants the Control Plane puts in Authorized.Capabilities: what a runner may send it beyond the base protocol.
const (
	GrantMetrics   = "metrics"   // runner.metrics
	GrantWorkloads = "workloads" // runner.workloads.*, workloads.token.request, workloads.labels.request
)

// Granted reports whether the Control Plane granted g in runner.authorized.
func Granted(granted []string, g string) bool { return slices.Contains(granted, g) }

// WorkloadsCommand reports whether kind is a workloads command (the runner routes it to its workload manager).
func WorkloadsCommand(kind string) bool {
	return kind == CommandWorkloadsApply || kind == CommandWorkloadsAction
}

// ApplyCommandID and ActionCommandID are the deterministic command ids: a repeated use case appends nothing.
func ApplyCommandID(generation int64) string {
	return "workloads.apply/" + strconv.FormatInt(generation, 10)
}

// ActionCommandID: see ApplyCommandID.
func ActionCommandID(actionID string) string { return "workloads.action/" + actionID }

// Bounds of workloads messages. A maximal workloads.apply stays below MaxBodyBytes and a maximal fire-and-forget
// payload below MaxMessageBytes (pinned by TestWorkloadsMaximumsFitTheChannel); Validate also checks the encoded
// size, so a payload that escapes badly is refused rather than cut by the transport.
const (
	MaxWorkloadRunners = 16  // runners per node
	MaxWorkloadIDLen   = 32  // WorkloadRunner.ID: [a-z0-9] (it names the systemd slice kindevai-ghr-<id>.slice)
	MaxRunnerNameLen   = 64  // the GitHub runner name
	MaxRunnerLabels    = 10  // custom labels (registration uses --no-default-labels)
	MaxRunnerLabelLen  = 48  //
	MaxImageRefLen     = 255 // registry/repo[:tag]@sha256:<64 hex>
	MaxScheduleWindows = 7   //
	MaxTimezoneLen     = 64  // IANA name; the agent embeds time/tzdata
	MaxPolicySeconds   = 86400
	MaxDrainTimeoutSec = 86400
	// DefaultDrainTimeoutSec is what an agent waits for a running job when a runner's DrainTimeoutSec is 0.
	DefaultDrainTimeoutSec = 3600
	MaxCPUMillis           = 1024 * 1000 // 1024 CPUs
	MinRunnerMemoryBytes   = 512 << 20
	MaxResourceBytes       = 1 << 50
	MaxReasonDetailLen     = 128 // the status bounds hold even when every byte escapes to 6 in JSON
	MaxCodeLen             = 64
	MaxStatusDecisions     = 16
	MaxStatusActions       = 8
	MaxLogsTailLines       = 1000
	MaxLogsBytes           = 8 << 10 // escapes to at most 6× in JSON, like MaxOutputChunk
	MaxTokenLen            = 256
	// MaxWorkloadsPayload bounds an encoded fire-and-forget payload (the envelope adds the type).
	MaxWorkloadsPayload = MaxMessageBytes - 1<<10
)

// ErrWorkloadsField: a workloads message failed validation (a runner refuses the command and reports it; the
// Control Plane closes a connection that sends an invalid payload with CloseProtocolError).
var ErrWorkloadsField = errors.New("invalid workloads message")

func wErr(field string) error { return fmt.Errorf("%w: %s", ErrWorkloadsField, field) }

// Docker modes of a runner (owner decision 2). "" means DockerModeDind.
const (
	// DockerModeDind: a per-runner privileged docker:dind sidecar (pinned digest, --cgroupns=private) in the
	// runner's slice kindevai.slice/kindevai-ghr.slice/kindevai-ghr-<id>.slice: the CPU/RAM limit covers every
	// container and build step of the job. Not a security boundary against malicious workflows (privileged).
	DockerModeDind = "dind"
	// DockerModeIsolated: no Docker in the job (no container:/services:/docker build).
	DockerModeIsolated = "isolated"
	// DockerModeHostSocket: the host's Docker socket in the runner; trusted opt-in only (Owner, step-up,
	// WorkloadRunner.TrustedHostSocket). Job containers are not limited; the job is root on the node.
	DockerModeHostSocket = "host-socket"
)

// DockerModes lists every mode.
var DockerModes = []string{DockerModeDind, DockerModeIsolated, DockerModeHostSocket}

// Desired states of a runner (KIN-A-31 §3.8).
const (
	DesiredEnabled  = "enabled"
	DesiredDisabled = "disabled"
	DesiredRemoved  = "removed"
)

// OnBoot policies after the node starts (KIN-A-31 §3.9); "" means OnBootRespectPolicy.
const (
	OnBootResume        = "resume"
	OnBootStayOff       = "stay_off"
	OnBootRespectPolicy = "respect_policy"
)

// WorkloadsApply is the body of workloads.apply: the node's full desired state. Generation grows with every
// change (from 1); the runner applies only a generation newer than the one it stored and keeps the last valid one
// on disk, so it works on while the Control Plane is away.
type WorkloadsApply struct {
	Generation int64            `json:"generation"`
	Policy     ResourcePolicy   `json:"policy"`             // the node's resource policy
	Schedule   *Schedule        `json:"schedule,omitempty"` // the node's schedule; nil: always on
	OnBoot     string           `json:"onBoot,omitempty"`
	Budget     *WorkloadBudget  `json:"budget,omitempty"` // the CI budget on kindevai-ghr.slice; nil: none
	Runners    []WorkloadRunner `json:"runners"`
}

// Newer reports whether the apply supersedes the generation the runner has applied.
func (a WorkloadsApply) Newer(applied int64) bool { return a.Generation > applied }

// WorkloadBudget is the node's total CI limit (0: no limit on that resource).
type WorkloadBudget struct {
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
}

// WorkloadRepository is the runner's repository: ID is GitHub's repository.id (a rename keeps the binding).
type WorkloadRepository struct {
	ID       int64  `json:"id"`
	FullName string `json:"fullName"` // "owner/name", informational and refreshed by the Control Plane's sync
}

// WorkloadRunner is the desired spec of one GitHub Actions runner. A runner being removed (DesiredRemoved) keeps its
// full spec until the agent reports it gone, so the spec is always complete and valid.
type WorkloadRunner struct {
	ID             string             `json:"id"`   // the Control Plane's id, [a-z0-9]{1,32}
	Name           string             `json:"name"` // the GitHub runner name, unique (kdv-<node>-<shortid>)
	Repository     WorkloadRepository `json:"repository"`
	GitHubRunnerID int64              `json:"githubRunnerId,omitempty"` // known registration; 0: none yet
	Labels         []string           `json:"labels"`                   // custom labels, case-insensitively unique
	Image          string             `json:"image"`                    // pinned by digest; tag latest refused
	DockerMode     string             `json:"dockerMode,omitempty"`     // "" = dind
	SidecarImage   string             `json:"sidecarImage,omitempty"`   // dind only: docker:<ver>-dind@sha256:…
	// TrustedHostSocket is the Owner's explicit opt-in that DockerModeHostSocket requires.
	TrustedHostSocket bool              `json:"trustedHostSocket,omitempty"`
	Desired           string            `json:"desired"`
	ManualOff         bool              `json:"manualOff,omitempty"` // the Owner stopped it; survives a reboot
	Resources         WorkloadResources `json:"resources"`
	Priority          int               `json:"priority"`                  // 0..100; lower is suspended first
	DrainTimeoutSec   int64             `json:"drainTimeoutSec,omitempty"` // 0: the agent's default
	Policy            *ResourcePolicy   `json:"policy,omitempty"`          // override of the node's policy
	Schedule          *Schedule         `json:"schedule,omitempty"`        // override of the node's schedule
}

// EffectiveDockerMode is the runner's Docker mode with the default applied.
func (r WorkloadRunner) EffectiveDockerMode() string {
	if r.DockerMode == "" {
		return DockerModeDind
	}
	return r.DockerMode
}

// WorkloadResources are the limits the agent writes to the runner's slice (cpu.max, memory.max,
// memory.swap.max, cpu.weight). CPUWeight 0: the kernel's default.
type WorkloadResources struct {
	CPUMillis   int64 `json:"cpuMillis"`
	MemoryBytes int64 `json:"memoryBytes"`
	SwapBytes   int64 `json:"swapBytes"`
	CPUWeight   int   `json:"cpuWeight,omitempty"`
}

// ResourcePolicy is a Resource Governor policy (ТЗ KIN-A-30 §9.2/§9.3). A threshold of 0 is off. Percent values are
// 0..100, durations seconds; absolute memory minimums complement the percentages on small nodes.
type ResourcePolicy struct {
	Enabled          bool               `json:"enabled"`
	CheckIntervalSec int                `json:"checkIntervalSec"`
	Suspend          SuspendThresholds  `json:"suspend"`
	Critical         CriticalThresholds `json:"critical"`
	Recovery         RecoveryThresholds `json:"recovery"`
	Disk             DiskThresholds     `json:"disk"`
	CooldownSec      int                `json:"cooldownSec"`
	AutoSuspend      bool               `json:"autoSuspend"`
	AutoResume       bool               `json:"autoResume"`
}

// SuspendThresholds: sustained for SustainedSec, they suspend runners one by one.
type SuspendThresholds struct {
	CPUAbovePercent             float64 `json:"cpuAbovePercent"`
	MemoryAvailableBelowPercent float64 `json:"memoryAvailableBelowPercent"`
	MinAvailableMemoryBytes     int64   `json:"minAvailableMemoryBytes"`
	PSIMemorySomeAvg60          float64 `json:"psiMemorySomeAvg60"`
	PSIIOFullAvg60              float64 `json:"psiIoFullAvg60"`
	SustainedSec                int     `json:"sustainedSec"`
}

// CriticalThresholds: below them busy runners are stopped too (killed only with ForceStop).
type CriticalThresholds struct {
	MemoryAvailableBelowPercent float64 `json:"memoryAvailableBelowPercent"`
	MinAvailableMemoryBytes     int64   `json:"minAvailableMemoryBytes"`
	ForceStop                   bool    `json:"forceStop"`
}

// RecoveryThresholds: all hold for SustainedSec before one runner starts; StartupIntervalSec between starts.
type RecoveryThresholds struct {
	CPUBelowPercent             float64 `json:"cpuBelowPercent"`
	MemoryAvailableAbovePercent float64 `json:"memoryAvailableAbovePercent"`
	SustainedSec                int     `json:"sustainedSec"`
	StartupIntervalSec          int     `json:"startupIntervalSec"`
}

// DiskThresholds: below MinFreeBytes on the workloads' filesystem runners are suspended (reason disk_pressure).
type DiskThresholds struct {
	MinFreeBytes int64 `json:"minFreeBytes"`
}

// Schedule is when runners may run: in any window (Timezone is IANA). A window whose Stop is before its Start
// crosses midnight and belongs to the day it starts. No windows: never.
type Schedule struct {
	Timezone string           `json:"timezone"`
	Windows  []ScheduleWindow `json:"windows"`
}

// ScheduleWindow is one weekly window: Days are mon..sun, Start and Stop "HH:MM".
type ScheduleWindow struct {
	Days  []string `json:"days"`
	Start string   `json:"start"`
	Stop  string   `json:"stop"`
}

// Weekdays are the valid ScheduleWindow.Days.
var Weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// Operations of workloads.action (KIN-A-31 §4).
const (
	OpStart      = "start"
	OpStop       = "stop" // graceful: drain (labels removed, the job finishes), then stop
	OpDrain      = "drain"
	OpForceStop  = "force_stop"
	OpRestart    = "restart"
	OpUpdate     = "update" // pull the spec's image by digest and recreate the container (same registration)
	OpReregister = "reregister"
	OpRemove     = "remove" // container, volumes and the GitHub registration
	OpLogs       = "logs"   // answered with runner.workloads.logs
)

// WorkloadOps lists every operation.
var WorkloadOps = []string{OpStart, OpStop, OpDrain, OpForceStop, OpRestart, OpUpdate, OpReregister, OpRemove, OpLogs}

// WorkloadsAction is the body of workloads.action; the runner performs each ActionID once and reports the result
// in runner.workloads.status (Actions).
type WorkloadsAction struct {
	ActionID  string `json:"actionId"`
	RunnerID  string `json:"runnerId"`
	Op        string `json:"op"`
	TailLines int    `json:"tailLines,omitempty"` // logs only; 0: the agent's default
	// ExpiresAt (unix ms, Control Plane clock): an action arriving later is refused with ActionCodeExpired rather
	// than carried out late (a node offline for long; KIN-221). 0: no expiry (an older Control Plane).
	ExpiresAt int64 `json:"expiresAt,omitempty"`
}

// ActionCodeExpired: the action arrived after its ExpiresAt; nothing was done.
const ActionCodeExpired = "expired"

// ActionClockSkew is how far the node's clock may lag behind the Control Plane's: the agent refuses an action only
// after ExpiresAt+ActionClockSkew, so the Control Plane sets ExpiresAt that much before it stops waiting.
const ActionClockSkew = 5 * time.Minute

// Actual states of a runner (KIN-A-31 §3.8).
const (
	ActualProvisioning = "provisioning"
	ActualStarting     = "starting"
	ActualIdle         = "idle"
	ActualBusy         = "busy"
	ActualDraining     = "draining"
	ActualStopping     = "stopping"
	ActualSuspended    = "suspended"
	ActualDisabled     = "disabled"
	ActualUpdating     = "updating"
	ActualOffline      = "offline"
	ActualFailed       = "failed"
)

// ActualStates lists every actual state.
var ActualStates = []string{ActualProvisioning, ActualStarting, ActualIdle, ActualBusy, ActualDraining,
	ActualStopping, ActualSuspended, ActualDisabled, ActualUpdating, ActualOffline, ActualFailed}

// Reasons of a state change or a governor decision (KIN-A-31 §3.8).
const (
	ReasonCPUPressure      = "cpu_pressure"
	ReasonMemoryPressure   = "memory_pressure"
	ReasonDiskPressure     = "disk_pressure"
	ReasonIOPressure       = "io_pressure"
	ReasonNetworkPressure  = "network_pressure"
	ReasonSchedule         = "schedule"
	ReasonManual           = "manual"
	ReasonHostShutdown     = "host_shutdown"
	ReasonUnknownMetrics   = "unknown_metrics"
	ReasonRegistrationLost = "registration_lost"
	ReasonConnectivity     = "connectivity"
	ReasonImagePullFailed  = "image_pull_failed"
	ReasonRepoUnavailable  = "repo_unavailable"
	ReasonRecovered        = "recovered" // a governor decision: conditions back to normal
	// ReasonJobForceTerminated: the drain timeout ran out and the job was killed.
	ReasonJobForceTerminated = "job_force_terminated"
)

// Reasons lists every reason.
var Reasons = []string{ReasonCPUPressure, ReasonMemoryPressure, ReasonDiskPressure, ReasonIOPressure,
	ReasonNetworkPressure, ReasonSchedule, ReasonManual, ReasonHostShutdown, ReasonUnknownMetrics,
	ReasonRegistrationLost, ReasonConnectivity, ReasonImagePullFailed, ReasonRepoUnavailable, ReasonRecovered,
	ReasonJobForceTerminated}

// Refusals of a runner that does not run workloads although the Control Plane sent them (fail closed).
const (
	RefusedStrictSandbox     = "strict_sandbox_required" // AI sessions on this node could see Docker
	RefusedNotEnabled        = "not_enabled"             // the runner was not started with --ci-workloads
	RefusedDockerUnavailable = "docker_unavailable"
	RefusedCgroupUnsupported = "cgroup_unsupported"
)

// Refusals lists every refusal.
var Refusals = []string{RefusedStrictSandbox, RefusedNotEnabled, RefusedDockerUnavailable, RefusedCgroupUnsupported}

// Governor decision actions.
const (
	DecisionSuspend   = "suspend"
	DecisionDrain     = "drain"
	DecisionForceStop = "force_stop"
	DecisionStart     = "start"
	DecisionResume    = "resume"
	DecisionSkip      = "skip" // considered and not taken (e.g. unknown_metrics blocks a start)
)

// DecisionActions lists every decision action.
var DecisionActions = []string{DecisionSuspend, DecisionDrain, DecisionForceStop, DecisionStart, DecisionResume,
	DecisionSkip}

// Results of a workloads.action.
const (
	ActionDone     = "done"
	ActionFailed   = "failed"
	ActionRejected = "rejected" // refused by the runner's own checks (unknown runner, invalid in this state)
)

// WorkloadsStatus is the payload of runner.workloads.status: a snapshot the runner sends after a change and
// periodically. Generation is the last applied (0: none yet). Decisions are the governor's since the last status,
// idempotent on the Control Plane by (runner, decision id).
type WorkloadsStatus struct {
	Generation int64                  `json:"generation"`
	Refused    string                 `json:"refused,omitempty"`
	Runners    []WorkloadRunnerStatus `json:"runners"`
	Decisions  []GovernorDecision     `json:"decisions,omitempty"`
	Actions    []WorkloadActionResult `json:"actions,omitempty"`
	// ForeignContainers counts the containers (running or not) on the node's Docker daemon that Kindevai does not
	// own (KIN-217), sampled at most every minute: the Control Plane refuses host-socket there unless the Owner
	// confirms. Absent: unknown (Docker unreachable, an older agent).
	ForeignContainers *int `json:"foreignContainers,omitempty"`
}

// WorkloadRunnerStatus is one runner's actual state.
type WorkloadRunnerStatus struct {
	ID             string      `json:"id"`
	Actual         string      `json:"actual"`
	Reason         string      `json:"reason,omitempty"`
	ReasonDetail   string      `json:"reasonDetail,omitempty"`
	ChangedAt      int64       `json:"changedAt"` // unix milliseconds on the runner, informational
	GitHubRunnerID int64       `json:"githubRunnerId,omitempty"`
	Usage          *UsageSlice `json:"usage,omitempty"` // nil: unknown
}

// GovernorDecision is one entry of the governor's local decision log.
type GovernorDecision struct {
	ID       string `json:"id"`
	At       int64  `json:"at"`                 // unix milliseconds on the runner
	RunnerID string `json:"runnerId,omitempty"` // "": the node
	Action   string `json:"action"`
	Reason   string `json:"reason"`
	Detail   string `json:"detail,omitempty"`
}

// WorkloadActionResult is the outcome of a workloads.action.
type WorkloadActionResult struct {
	ActionID string `json:"actionId"`
	RunnerID string `json:"runnerId"`
	Result   string `json:"result"`
	Code     string `json:"code,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// WorkloadsLogs is the payload of runner.workloads.logs: the tail of a runner's container log, masked by the
// runner (untrusted text).
type WorkloadsLogs struct {
	ActionID  string `json:"actionId"`
	RunnerID  string `json:"runnerId"`
	Data      string `json:"data"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Token kinds of workloads.token.request.
const (
	TokenRegistration = "registration"
	TokenRemove       = "remove"
)

// Failure codes of workloads.token and workloads.labels.result.
const (
	TokenCodeNotPermitted      = "not_permitted" // the GitHub App lacks Administration: write (not approved yet)
	TokenCodeRepoUnavailable   = "repo_unavailable"
	TokenCodeGitHubUnavailable = "github_unavailable" //nolint:gosec // G101: a failure code, not a credential
	TokenCodeRateLimited       = "rate_limited"
	TokenCodeUnknownRunner     = "unknown_runner"

	LabelsCodeNotPermitted      = TokenCodeNotPermitted
	LabelsCodeGitHubUnavailable = TokenCodeGitHubUnavailable
	LabelsCodeRateLimited       = TokenCodeRateLimited
	LabelsCodeRunnerNotFound    = "runner_not_found" // no registration on GitHub (registration_lost)
)

var tokenCodes = []string{TokenCodeNotPermitted, TokenCodeRepoUnavailable, TokenCodeGitHubUnavailable,
	TokenCodeRateLimited, TokenCodeUnknownRunner}

var labelsCodes = []string{LabelsCodeNotPermitted, LabelsCodeGitHubUnavailable, LabelsCodeRateLimited,
	LabelsCodeRunnerNotFound, TokenCodeRepoUnavailable, TokenCodeUnknownRunner}

// WorkloadsTokenRequest is the payload of workloads.token.request: the runner asks right before config.sh. RequestID
// is fresh per request; the runner drops a workloads.token or workloads.labels.result whose RequestID it is not
// waiting for (a late answer after a reconnect or a timeout).
type WorkloadsTokenRequest struct {
	RequestID string `json:"requestId"`
	RunnerID  string `json:"runnerId"`
	Kind      string `json:"kind"`
}

// WorkloadsToken is the payload of workloads.token: either Token (with its expiry, unix seconds) or Code. The
// token is minted by the Control Plane's outbox worker with the runner-only GitHub App permission set, sent once and
// stored nowhere: not in the command log, the database or a log; the runner passes it to config.sh through the
// environment and forgets it. It prints redacted (String, GoString, LogValue).
type WorkloadsToken struct {
	RequestID string `json:"requestId"`
	Token     string `json:"token,omitempty"`
	ExpiresAt int64  `json:"expiresAt,omitempty"`
	Code      string `json:"code,omitempty"`
}

func (t WorkloadsToken) redacted() string {
	tok := ""
	if t.Token != "" {
		tok = "[redacted]"
	}
	return fmt.Sprintf("{RequestID:%s Token:%s ExpiresAt:%d Code:%s}", t.RequestID, tok, t.ExpiresAt, t.Code)
}

// String prints the token redacted.
func (t WorkloadsToken) String() string { return t.redacted() }

// GoString prints the token redacted.
func (t WorkloadsToken) GoString() string { return "protocol.WorkloadsToken" + t.redacted() }

// LogValue logs the token redacted.
func (t WorkloadsToken) LogValue() slog.Value {
	return slog.GroupValue(slog.String("requestId", t.RequestID), slog.Bool("token", t.Token != ""),
		slog.Int64("expiresAt", t.ExpiresAt), slog.String("code", t.Code))
}

// Label operations of workloads.labels.request (drain, owner decision 5): remove empties the registration's labels
// so GitHub assigns it no new job; restore puts the spec's labels back.
const (
	LabelsRemove  = "remove"
	LabelsRestore = "restore"
)

// WorkloadsLabelsRequest is the payload of workloads.labels.request.
type WorkloadsLabelsRequest struct {
	RequestID string `json:"requestId"`
	RunnerID  string `json:"runnerId"`
	Op        string `json:"op"`
}

// WorkloadsLabelsResult is the payload of workloads.labels.result: OK, or Code.
type WorkloadsLabelsResult struct {
	RequestID string `json:"requestId"`
	OK        bool   `json:"ok"`
	Code      string `json:"code,omitempty"`
}

// Docker cgroup drivers.
const (
	CgroupDriverSystemd  = "systemd"
	CgroupDriverCgroupfs = "cgroupfs"
)

// WorkloadsCapability is Capabilities.Workloads: present only on a runner started with --ci-workloads. Modes are
// the Docker modes the runner can run now; empty when it refuses workloads (StrictSandbox false: AI sessions on the
// node are not in the strict sandbox, owner decision 3).
type WorkloadsCapability struct {
	Docker        bool     `json:"docker"`
	DockerVersion string   `json:"dockerVersion,omitempty"`
	CgroupV2      bool     `json:"cgroupV2"`
	CgroupDriver  string   `json:"cgroupDriver,omitempty"`
	PSI           bool     `json:"psi"`
	StrictSandbox bool     `json:"strictSandbox"`
	Modes         []string `json:"modes,omitempty"`
}

// MaxForeignContainers bounds WorkloadsCapability.ForeignContainers.
const MaxForeignContainers = 1 << 20

// Supports reports whether the runner can run mode (nil: no workloads at all).
func (w *WorkloadsCapability) Supports(mode string) bool {
	return w != nil && slices.Contains(w.Modes, mode)
}

// Validate checks the capability.
func (w WorkloadsCapability) Validate() error {
	if !shortText(w.DockerVersion, MaxMetricNameLen) {
		return wErr("dockerVersion")
	}
	if w.CgroupDriver != "" && w.CgroupDriver != CgroupDriverSystemd && w.CgroupDriver != CgroupDriverCgroupfs {
		return wErr("cgroupDriver")
	}
	if len(w.Modes) > 0 && !w.StrictSandbox {
		return wErr("modes: workloads need the strict sandbox")
	}
	for i, m := range w.Modes {
		if !slices.Contains(DockerModes, m) || slices.Contains(w.Modes[:i], m) {
			return wErr("modes")
		}
		if m != DockerModeIsolated && !w.Docker {
			return wErr("modes: " + m + " needs Docker")
		}
	}
	return nil
}

var (
	workloadIDRE = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	runnerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	labelRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	repoNameRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_][A-Za-z0-9._-]{0,99}$`)
	imageRE      = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)*` +
		`(?::([A-Za-z0-9_][A-Za-z0-9_.-]{0,127}))?@sha256:[0-9a-f]{64}$`)
	timezoneRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(?:/[A-Za-z0-9_+-]+){0,2}$`)
	clockRE    = regexp.MustCompile(`^(?:[01][0-9]|2[0-3]):[0-5][0-9]$`)
	codeRE     = regexp.MustCompile(`^[a-z0-9_]*$`)
)

func workloadID(v string) bool { return workloadIDRE.MatchString(v) }

// shortText: at most n bytes, no control characters.
func shortText(v string, n int) bool {
	return len(v) <= n && strings.IndexFunc(v, unicode.IsControl) < 0
}

// pinnedImage: an image reference pinned by digest whose tag, if any, is not "latest".
func pinnedImage(v string) bool {
	m := imageRE.FindStringSubmatch(v)
	return len(v) <= MaxImageRefLen && m != nil && m[1] != "latest"
}

func percent(v float64) bool { return v >= 0 && v <= 100 }

func seconds(v int) bool { return v >= 0 && v <= MaxPolicySeconds }

func payloadSize(v any, limit int) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrWorkloadsField, err)
	}
	if len(b) > limit {
		return wErr("too large")
	}
	return nil
}

// Validate checks the apply: every field and the encoded size (at most MaxBodyBytes).
func (a WorkloadsApply) Validate() error {
	if a.Generation < 1 {
		return wErr("generation")
	}
	if err := a.Policy.Validate(); err != nil {
		return err
	}
	if a.Schedule != nil {
		if err := a.Schedule.Validate(); err != nil {
			return err
		}
	}
	switch a.OnBoot {
	case "", OnBootResume, OnBootStayOff, OnBootRespectPolicy:
	default:
		return wErr("onBoot")
	}
	if a.Budget != nil && (a.Budget.CPUMillis < 0 || a.Budget.CPUMillis > MaxCPUMillis ||
		a.Budget.MemoryBytes < 0 || a.Budget.MemoryBytes > MaxResourceBytes) {
		return wErr("budget")
	}
	if len(a.Runners) > MaxWorkloadRunners {
		return wErr("runners: too many")
	}
	ids, names, registrations := map[string]bool{}, map[string]bool{}, map[int64]bool{}
	for _, r := range a.Runners {
		if err := r.Validate(); err != nil {
			return err
		}
		name := strings.ToLower(r.Name)
		if ids[r.ID] || names[name] || r.GitHubRunnerID != 0 && registrations[r.GitHubRunnerID] {
			return wErr("runners: duplicate id, name or GitHub registration")
		}
		ids[r.ID], names[name], registrations[r.GitHubRunnerID] = true, true, true
	}
	return payloadSize(a, MaxBodyBytes)
}

// Validate checks one runner's spec.
func (r WorkloadRunner) Validate() error {
	if !workloadID(r.ID) {
		return wErr("runner id")
	}
	if !runnerNameRE.MatchString(r.Name) {
		return wErr("runner name")
	}
	if r.Repository.ID < 1 || !repoNameRE.MatchString(r.Repository.FullName) {
		return wErr("repository")
	}
	if r.GitHubRunnerID < 0 {
		return wErr("githubRunnerId")
	}
	if len(r.Labels) == 0 || len(r.Labels) > MaxRunnerLabels {
		return wErr("labels: count")
	}
	seen := map[string]bool{}
	for _, l := range r.Labels {
		if len(l) > MaxRunnerLabelLen || !labelRE.MatchString(l) || seen[strings.ToLower(l)] {
			return wErr("labels")
		}
		seen[strings.ToLower(l)] = true
	}
	if !pinnedImage(r.Image) {
		return wErr("image: pin by digest, never latest")
	}
	switch r.EffectiveDockerMode() {
	case DockerModeDind:
		if !pinnedImage(r.SidecarImage) {
			return wErr("sidecarImage")
		}
	case DockerModeIsolated, DockerModeHostSocket:
		if r.SidecarImage != "" {
			return wErr("sidecarImage: dind only")
		}
	default:
		return wErr("dockerMode")
	}
	if r.TrustedHostSocket != (r.EffectiveDockerMode() == DockerModeHostSocket) {
		return wErr("trustedHostSocket: host-socket needs the Owner's explicit opt-in, and only it")
	}
	switch r.Desired {
	case DesiredEnabled, DesiredDisabled, DesiredRemoved:
	default:
		return wErr("desired")
	}
	res := r.Resources
	if res.CPUMillis < 1 || res.CPUMillis > MaxCPUMillis || res.MemoryBytes < MinRunnerMemoryBytes ||
		res.MemoryBytes > MaxResourceBytes || res.SwapBytes < 0 || res.SwapBytes > MaxResourceBytes ||
		res.CPUWeight < 0 || res.CPUWeight > 10000 {
		return wErr("resources")
	}
	if r.Priority < 0 || r.Priority > 100 {
		return wErr("priority")
	}
	if r.DrainTimeoutSec < 0 || r.DrainTimeoutSec > MaxDrainTimeoutSec {
		return wErr("drainTimeoutSec")
	}
	if r.Policy != nil {
		if err := r.Policy.Validate(); err != nil {
			return err
		}
	}
	if r.Schedule != nil {
		return r.Schedule.Validate()
	}
	return nil
}

// Validate checks the policy's ranges (a disabled policy may leave the check interval 0) and that its thresholds are ordered (critical ≤ suspend ≤ recovery for
// available memory, recovery ≤ suspend for CPU) where both are set.
func (p ResourcePolicy) Validate() error {
	s, c, r := p.Suspend, p.Critical, p.Recovery
	if p.CheckIntervalSec < 0 || p.CheckIntervalSec > MaxPolicySeconds || p.Enabled && p.CheckIntervalSec < 1 {
		return wErr("policy: checkIntervalSec")
	}
	for _, v := range []float64{s.CPUAbovePercent, s.MemoryAvailableBelowPercent, s.PSIMemorySomeAvg60,
		s.PSIIOFullAvg60, c.MemoryAvailableBelowPercent, r.CPUBelowPercent, r.MemoryAvailableAbovePercent} {
		if !percent(v) {
			return wErr("policy: percent")
		}
	}
	for _, v := range []int{s.SustainedSec, r.SustainedSec, r.StartupIntervalSec, p.CooldownSec} {
		if !seconds(v) {
			return wErr("policy: seconds")
		}
	}
	for _, v := range []int64{s.MinAvailableMemoryBytes, c.MinAvailableMemoryBytes, p.Disk.MinFreeBytes} {
		if v < 0 || v > MaxResourceBytes {
			return wErr("policy: bytes")
		}
	}
	if s.MemoryAvailableBelowPercent > 0 && c.MemoryAvailableBelowPercent > s.MemoryAvailableBelowPercent ||
		s.MemoryAvailableBelowPercent > 0 && r.MemoryAvailableAbovePercent > 0 &&
			r.MemoryAvailableAbovePercent < s.MemoryAvailableBelowPercent ||
		s.CPUAbovePercent > 0 && r.CPUBelowPercent > s.CPUAbovePercent {
		return wErr("policy: thresholds out of order")
	}
	return nil
}

// Validate checks the schedule.
func (s Schedule) Validate() error {
	if len(s.Timezone) > MaxTimezoneLen || !timezoneRE.MatchString(s.Timezone) || s.Timezone == "Local" {
		return wErr("schedule: timezone")
	}
	if _, err := time.LoadLocation(s.Timezone); err != nil { // tzdata is embedded: the same answer on every node
		return wErr("schedule: unknown timezone")
	}
	if len(s.Windows) > MaxScheduleWindows {
		return wErr("schedule: too many windows")
	}
	for _, w := range s.Windows {
		if len(w.Days) == 0 || len(w.Days) > len(Weekdays) {
			return wErr("schedule: days")
		}
		for i, d := range w.Days {
			if !slices.Contains(Weekdays, d) || slices.Contains(w.Days[:i], d) {
				return wErr("schedule: days")
			}
		}
		if !clockRE.MatchString(w.Start) || !clockRE.MatchString(w.Stop) || w.Start == w.Stop {
			return wErr("schedule: window time")
		}
	}
	return nil
}

// Validate checks the action.
func (a WorkloadsAction) Validate() error {
	if checkID("actionId", a.ActionID) != nil {
		return wErr("actionId")
	}
	if !workloadID(a.RunnerID) {
		return wErr("runnerId")
	}
	if !slices.Contains(WorkloadOps, a.Op) {
		return wErr("op")
	}
	if a.TailLines < 0 || a.TailLines > MaxLogsTailLines || a.TailLines > 0 && a.Op != OpLogs {
		return wErr("tailLines")
	}
	if a.ExpiresAt < 0 {
		return wErr("expiresAt")
	}
	return nil
}

func (u *UsageSlice) valid() bool {
	return u == nil || percent(u.CPUPercent) && u.MemoryBytes >= 0 && u.MemoryBytes <= MaxResourceBytes
}

func reason(v string) bool { return v == "" || slices.Contains(Reasons, v) }

// Validate checks the status: counts, enumerations, text bounds and the encoded size.
func (s WorkloadsStatus) Validate() error {
	if s.Generation < 0 {
		return wErr("generation")
	}
	if s.Refused != "" && !slices.Contains(Refusals, s.Refused) {
		return wErr("refused")
	}
	if f := s.ForeignContainers; f != nil && (*f < 0 || *f > MaxForeignContainers) {
		return wErr("foreignContainers")
	}
	if len(s.Runners) > MaxWorkloadRunners || len(s.Decisions) > MaxStatusDecisions || len(s.Actions) > MaxStatusActions {
		return wErr("too many entries")
	}
	ids := map[string]bool{}
	for _, r := range s.Runners {
		if !workloadID(r.ID) || ids[r.ID] {
			return wErr("runner id")
		}
		ids[r.ID] = true
		if !slices.Contains(ActualStates, r.Actual) || !reason(r.Reason) ||
			!shortText(r.ReasonDetail, MaxReasonDetailLen) || r.ChangedAt < 0 || r.GitHubRunnerID < 0 ||
			!r.Usage.valid() {
			return wErr("runner " + r.ID)
		}
	}
	for _, d := range s.Decisions {
		if checkID("decision id", d.ID) != nil || d.At < 1 || d.RunnerID != "" && !workloadID(d.RunnerID) ||
			!slices.Contains(DecisionActions, d.Action) || d.Reason == "" || !reason(d.Reason) ||
			!shortText(d.Detail, MaxReasonDetailLen) {
			return wErr("decision")
		}
	}
	for _, a := range s.Actions {
		if checkID("action id", a.ActionID) != nil || !workloadID(a.RunnerID) ||
			(a.Result != ActionDone && a.Result != ActionFailed && a.Result != ActionRejected) ||
			len(a.Code) > MaxCodeLen || !codeRE.MatchString(a.Code) || !shortText(a.Detail, MaxReasonDetailLen) {
			return wErr("action")
		}
	}
	return payloadSize(s, MaxWorkloadsPayload)
}

// Validate checks the logs payload.
func (l WorkloadsLogs) Validate() error {
	if checkID("actionId", l.ActionID) != nil || !workloadID(l.RunnerID) || len(l.Data) > MaxLogsBytes {
		return wErr("logs")
	}
	return nil
}

// Validate checks the request.
func (r WorkloadsTokenRequest) Validate() error {
	if checkID("requestId", r.RequestID) != nil || !workloadID(r.RunnerID) ||
		(r.Kind != TokenRegistration && r.Kind != TokenRemove) {
		return wErr("token request")
	}
	return nil
}

// Validate checks the answer: a token with its expiry, or a known code. The error never contains the token.
func (t WorkloadsToken) Validate() error {
	if checkID("requestId", t.RequestID) != nil {
		return wErr("token: requestId")
	}
	if t.Token == "" {
		if !slices.Contains(tokenCodes, t.Code) || t.ExpiresAt != 0 {
			return wErr("token: code")
		}
		return nil
	}
	if t.Code != "" || t.ExpiresAt < 1 || len(t.Token) > MaxTokenLen ||
		strings.IndexFunc(t.Token, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return wErr("token")
	}
	return nil
}

// Validate checks the request.
func (r WorkloadsLabelsRequest) Validate() error {
	if checkID("requestId", r.RequestID) != nil || !workloadID(r.RunnerID) ||
		(r.Op != LabelsRemove && r.Op != LabelsRestore) {
		return wErr("labels request")
	}
	return nil
}

// Validate checks the result: OK without a code, or a known code.
func (r WorkloadsLabelsResult) Validate() error {
	if checkID("requestId", r.RequestID) != nil || r.OK != (r.Code == "") ||
		r.Code != "" && !slices.Contains(labelsCodes, r.Code) {
		return wErr("labels result")
	}
	return nil
}
