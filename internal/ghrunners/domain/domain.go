// Package domain is the ghrunners bounded context (KIN-214, epic KIN-206, KB KIN-A-30 §5/§6.1/§11/§16, RFC
// KIN-A-31): GitHub Actions self-hosted runners the platform deploys on its nodes (enrolled kindevai runners started
// with --ci-workloads). The Control Plane keeps each runner's desired state; the node's agent reports the actual
// state. Every desired change bumps the node's generation, so a stale report or command never wins over a newer one.
package domain

import (
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Domain errors; the HTTP layer maps them onto status codes.
var (
	ErrNotFound             = errors.New("not found")
	ErrForbidden            = errors.New("forbidden")
	ErrOperationInProgress  = errors.New("another operation on this runner is in progress")
	ErrOversubscribed       = errors.New("the node's CI budget would be oversubscribed")
	ErrWorkloadsUnsupported = errors.New("the node does not run CI workloads")
	ErrNodeFull             = errors.New("the node already runs the maximum number of runners")
	ErrNodeUnavailable      = errors.New("the node is not approved")
	ErrRepoUnavailable      = errors.New("the repository is not available to the GitHub App")
	ErrInvalidState         = errors.New("not possible in the runner's state")
	ErrNodeOffline          = errors.New("the node is not connected")
)

// ValidationError is an invalid input field with a stable code.
type ValidationError struct{ Field, Code string }

func (e *ValidationError) Error() string { return fmt.Sprintf("%s: %s", e.Field, e.Code) }

func invalid(field, code string) error { return &ValidationError{Field: field, Code: code} }

// Limits (KIN-A-18 KIN-208 section).
const (
	MaxRunnersPerNode = 16 // protocol.MaxWorkloadRunners
	MaxDeployCount    = MaxRunnersPerNode
	MaxBulk           = 100
	// OpLockTTL frees an operation lock whose result never arrived (a node gone for good), so a runner never stays
	// locked forever; the agent's own per-runner mutex still serialises what it runs.
	OpLockTTL = 15 * time.Minute
)

// Desired states (protocol.Desired*).
const (
	DesiredEnabled  = "enabled"
	DesiredDisabled = "disabled"
	DesiredRemoved  = "removed"
)

// Registration states of a runner on GitHub.
const (
	RegistrationPending    = "pending"    // not registered yet (the agent registers it with a just-in-time token)
	RegistrationRegistered = "registered" // the agent reported its GitHub runner id
	RegistrationLost       = "lost"       // GitHub no longer knows it (deleted, or auto-removed after 14 days offline)
)

// Actual states the CP sets itself (the agent reports the rest, protocol.Actual*).
const (
	ActualPending  = "pending" // nothing reported yet
	ActualOffline  = "offline"
	ActualDisabled = "disabled"
)

// Reasons the Control Plane sets itself (protocol.Reason*).
const (
	ReasonRegistrationLost = "registration_lost"
	ReasonRepoUnavailable  = "repo_unavailable"
	ReasonManual           = "manual"
	// ReasonPublicRepository: a host-socket runner whose repository became public (KIN-217).
	ReasonPublicRepository = "public_repository"
)

// Operations on one runner (protocol.Op*, with the HTTP spelling force-stop mapped to force_stop).
const (
	OpStart      = "start"
	OpStop       = "stop"
	OpDrain      = "drain"
	OpForceStop  = "force_stop"
	OpRestart    = "restart"
	OpUpdate     = "update"
	OpReregister = "reregister"
	OpRemove     = "remove"
	OpLogs       = "logs"
)

// LockingOps are the operations that hold the runner's operation lock until the agent reports their result.
var LockingOps = []string{OpStart, OpStop, OpDrain, OpForceStop, OpRestart, OpUpdate, OpReregister, OpRemove}

// Resources are one runner's container limits.
type Resources struct {
	CPUMillis   int64
	MemoryBytes int64
	SwapBytes   int64
	CPUWeight   int
}

// Repository is a GitHub repository the App can reach, keyed by its stable GitHub id (a rename keeps it).
type Repository struct {
	ID             int64
	InstallationID int64
	FullName       string
	Private        bool
	Archived       bool
	Gone           bool // missing from the last listing: deleted, transferred away or access removed
	SyncedAt       time.Time
}

// MinDrainTimeoutSec is the shortest wait on stop the Owner may set (KIN-624): the agent reads 0 as its default, and
// stopping at once is the force-stop operation.
const MinDrainTimeoutSec = 60

// Spec is the Owner-editable part of a runner.
type Spec struct {
	Labels            []string
	Image             string
	DockerMode        string // "" = dind
	SidecarImage      string
	TrustedHostSocket bool
	Resources         Resources
	Priority          int
	DrainTimeoutSec   int64
}

// Status is the runner's actual state as last reported (or set by the Control Plane's sync).
type Status struct {
	Actual       string
	Reason       string
	ReasonDetail string
	ChangedAt    *time.Time // on the agent's clock, informational
	ReportedAt   *time.Time
	UsageJSON    string // the agent's usage slice, as reported ("" = unknown)
}

// Operation is the in-flight operation that locks a runner.
type Operation struct {
	ID   string
	Kind string
	At   time.Time
}

// Runner is one GitHub Actions runner on a node (the aggregate).
type Runner struct {
	ID        string
	NodeID    string
	Repo      Repository
	Name      string
	Spec      Spec
	Desired   string
	ManualOff bool
	// RemovedAt is the node generation that carried desired=removed: the runner row goes once the agent reports a
	// generation at least this new without the runner.
	RemovedGeneration int64
	GitHubRunnerID    int64
	Registration      string
	// ScheduleJSON overrides the node's schedule for this runner (protocol.Schedule JSON; "" = the node's).
	ScheduleJSON string
	Op           *Operation
	Status       Status
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// NewID returns a runner id: 16 characters of [a-z2-7] (protocol: [a-z0-9]{1,32}).
func NewID() string { return strings.ToLower(rand.Text()[:16]) }

// RunnerName is the GitHub runner name kdv-<node>-<short id>: unique (the id is) and recognisable on GitHub.
func RunnerName(nodeID, id string) string {
	node := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		}
		return -1
	}, nodeID)
	if len(node) > 12 {
		node = node[:12]
	}
	if node == "" {
		node = "node"
	}
	return "kdv-" + node + "-" + id
}

// NewRunner creates a runner on nodeID for repo with spec (validated against the wire contract by the caller).
func NewRunner(id, nodeID string, repo Repository, spec Spec, by string, now time.Time) (Runner, error) {
	if repo.ID < 1 || repo.FullName == "" {
		return Runner{}, invalid("repositoryId", "required")
	}
	if repo.Gone || repo.Archived {
		return Runner{}, ErrRepoUnavailable
	}
	if err := spec.check(); err != nil {
		return Runner{}, err
	}
	return Runner{ID: id, NodeID: nodeID, Repo: repo, Name: RunnerName(nodeID, id), Spec: spec.normalized(),
		Desired: DesiredEnabled, Registration: RegistrationPending, Status: Status{Actual: ActualPending},
		CreatedBy: by, CreatedAt: now, UpdatedAt: now}, nil
}

// CheckDrainTimeout refuses a wait on stop the Owner may not set. It is not part of check: a runner stored with 0
// before the minimum stays editable.
func CheckDrainTimeout(sec int64) error {
	if sec < MinDrainTimeoutSec {
		return invalid("drainTimeoutSec", "out_of_range")
	}
	return nil
}

// check validates what the domain owns; the full wire contract (label and image formats, limits) is checked by the
// app against protocol.WorkloadRunner.Validate.
func (s Spec) check() error {
	if s.Priority < 0 || s.Priority > 100 {
		return invalid("priority", "out_of_range")
	}
	if s.Resources.CPUMillis < 1 || s.Resources.MemoryBytes < 1 {
		return invalid("resources", "required")
	}
	return nil
}

func (s Spec) normalized() Spec {
	s.Labels = slices.Clone(s.Labels)
	return s
}

// Removed reports that the runner is being (or was) removed.
func (r Runner) Removed() bool { return r.Desired == DesiredRemoved }

// Locked reports whether an operation holds the runner at now.
func (r Runner) Locked(now time.Time) bool { return r.Op != nil && now.Sub(r.Op.At) < OpLockTTL }

// Begin starts op (id = its action id) at now and applies its effect on the desired state; it reports whether the
// desired state changed (the node then needs a new generation). A locking op while another one is in flight is
// ErrOperationInProgress. A removed runner takes only remove again (a retry after a failed removal); starting a
// runner whose repository is gone is ErrRepoUnavailable.
func (r *Runner) Begin(op, id string, now time.Time) (desiredChanged bool, err error) {
	return r.BeginConfirmed(op, id, now, false)
}

// BeginConfirmed is Begin with the Owner's confirmation to start a dind runner of a public repository (KIN-223):
// without it that start is ErrPublicRepositoryDind.
func (r *Runner) BeginConfirmed(op, id string, now time.Time, confirmPublicDind bool) (desiredChanged bool, err error) {
	locking := slices.Contains(LockingOps, op)
	if !locking && op != OpLogs {
		return false, invalid("op", "unknown")
	}
	if r.Removed() && op != OpRemove {
		return false, ErrInvalidState
	}
	if locking && r.Locked(now) {
		return false, ErrOperationInProgress
	}
	if op == OpStart && r.Repo.Gone {
		return false, ErrRepoUnavailable
	}
	if op == OpStart && r.Spec.DockerMode == ModeHostSocket && !r.Repo.Private {
		return false, ErrPublicRepository
	}
	if op == OpStart {
		if err := CheckPublicDind(r.Spec.DockerMode, r.Repo, confirmPublicDind); err != nil {
			return false, err
		}
	}
	switch op {
	case OpStart:
		desiredChanged = r.Desired != DesiredEnabled || r.ManualOff
		r.Desired, r.ManualOff = DesiredEnabled, false
	case OpStop, OpForceStop:
		desiredChanged = !r.ManualOff
		r.ManualOff = true
	case OpRemove:
		desiredChanged = !r.Removed()
		r.Desired = DesiredRemoved
	}
	if locking {
		r.Op = &Operation{ID: id, Kind: op, At: now}
	}
	r.UpdatedAt = now
	return desiredChanged, nil
}

// Finish releases the lock of the operation actionID (a result for another or an expired one changes nothing).
func (r *Runner) Finish(actionID string) bool {
	if r.Op == nil || r.Op.ID != actionID {
		return false
	}
	r.Op = nil
	return true
}

// Token kinds (protocol.TokenRegistration, protocol.TokenRemove).
const (
	TokenRegistration = "registration"
	TokenRemove       = "remove"
)

// TokenAllowed reports whether the runner's state justifies the agent's request for a token of kind at now: a
// registration token only for a runner not registered yet (or lost, or being re-registered), a remove token only
// for one being removed or re-registered. Anything else is refused, so a confused or compromised node cannot
// deregister healthy runners or mint registrations at will.
func (r Runner) TokenAllowed(kind string, now time.Time) bool {
	op := ""
	if r.Locked(now) {
		op = r.Op.Kind
	}
	switch kind {
	case TokenRegistration:
		return !r.Removed() && (r.Registration != RegistrationRegistered || op == OpReregister)
	case TokenRemove:
		return r.Removed() || op == OpRemove || op == OpReregister
	}
	return false
}

// SetSchedule replaces the runner's schedule override ("" = the node's); refused after removal. It does not wait
// for a running operation: the agent applies a schedule on its own, through its governor.
func (r *Runner) SetSchedule(scheduleJSON string, now time.Time) error {
	if r.Removed() {
		return ErrInvalidState
	}
	r.ScheduleJSON, r.UpdatedAt = scheduleJSON, now
	return nil
}

// Update changes the Owner-editable spec; refused while an operation runs or after removal.
func (r *Runner) Update(spec Spec, now time.Time) error {
	if r.Removed() {
		return ErrInvalidState
	}
	if r.Locked(now) {
		return ErrOperationInProgress
	}
	if err := spec.check(); err != nil {
		return err
	}
	r.Spec, r.UpdatedAt = spec.normalized(), now
	return nil
}

// Report applies an agent status line. registration > 0 records the GitHub runner id.
func (r *Runner) Report(actual, reason, detail string, changedAt *time.Time, usage string, registration int64, now time.Time) {
	r.Status = Status{Actual: actual, Reason: reason, ReasonDetail: detail, ChangedAt: changedAt, ReportedAt: &now,
		UsageJSON: usage}
	if registration > 0 {
		r.GitHubRunnerID, r.Registration = registration, RegistrationRegistered
	}
}

// LoseRegistration marks the runner as no longer registered on GitHub (the sync did not find it); it reports
// whether that is news. The agent re-registers it the next time it is enabled (GitHubRunnerID 0 in the next apply).
func (r *Runner) LoseRegistration(now time.Time) bool {
	if r.Registration != RegistrationRegistered || r.Removed() {
		return false
	}
	r.Registration, r.GitHubRunnerID = RegistrationLost, 0
	r.Status.Reason, r.Status.ReasonDetail = ReasonRegistrationLost, ""
	r.UpdatedAt = now
	return true
}

// RepoChanged applies the repository's latest listing: a rename updates the name (kept by id); a repository gone
// from the App disables the runner with reason repo_unavailable (local data is kept), and its return enables the
// runners it disabled again. It reports a rename and whether the desired state changed.
func (r *Runner) RepoChanged(repo Repository, now time.Time) (renamed, desiredChanged bool) {
	if repo.ID != r.Repo.ID {
		return false, false
	}
	renamed = repo.FullName != "" && repo.FullName != r.Repo.FullName
	wasGone, wasPrivate := r.Repo.Gone, r.Repo.Private
	r.Repo = repo
	// A host-socket runner's repository turned public: its workflows (pull requests from forks) are untrusted now,
	// and the job is root on the node. Disabled until the Owner decides (KIN-217); never re-enabled by itself.
	if wasPrivate && !repo.Private && !repo.Gone && r.Spec.DockerMode == ModeHostSocket && !r.Removed() &&
		r.Desired == DesiredEnabled {
		r.Desired, desiredChanged = DesiredDisabled, true
		r.Status.Reason, r.Status.ReasonDetail = ReasonPublicRepository, ""
	}
	if repo.Gone && !wasGone && !r.Removed() && r.Desired == DesiredEnabled {
		r.Desired, desiredChanged = DesiredDisabled, true
		r.Status.Reason, r.Status.ReasonDetail = ReasonRepoUnavailable, ""
	}
	if !repo.Gone && wasGone && !r.Removed() && r.Desired == DesiredDisabled && r.Status.Reason == ReasonRepoUnavailable {
		r.Desired, desiredChanged = DesiredEnabled, true
		r.Status.Reason, r.Status.ReasonDetail = "", ""
	}
	if renamed || desiredChanged {
		r.UpdatedAt = now
	}
	return renamed, desiredChanged
}

// Node is a node's CI workload state on the Control Plane.
type Node struct {
	ID                 string
	Generation         int64 // the last workloads.apply generation sent (0: none yet)
	ReportedGeneration int64 // the newest generation the agent reported applying
	Refused            string
	// Budget is the node's CI budget (0: no explicit limit on that resource; the hardware is the capacity then).
	BudgetCPUMillis   int64
	BudgetMemoryBytes int64
	PolicyJSON        string // the node's resource policy (protocol.ResourcePolicy JSON); "" = the defaults
	PolicyUpdatedBy   string
	PolicyUpdatedAt   *time.Time
	// ScheduleJSON is the node's schedule (protocol.Schedule JSON; "" = always on, KIN-216); OnBoot its policy
	// after a host boot ("" = respect_policy).
	ScheduleJSON string
	OnBoot       string
	StatusAt     *time.Time
	// CriticalApps: the Owner flagged the node as hosting critical third-party applications (KIN-217): host-socket
	// runners need an explicit confirmation there.
	CriticalApps   bool
	CriticalAppsBy string
	CriticalAppsAt *time.Time
	// ForeignContainers is the agent's last count of containers on the node's Docker daemon that Kindevai does not
	// own (nil: unknown), reported at ForeignAt.
	ForeignContainers *int
	ForeignAt         *time.Time
}

// Next bumps the node's generation for a new desired state.
func (n *Node) Next() int64 {
	n.Generation++
	return n.Generation
}

// Capacity is what a node may give its runners.
type Capacity struct {
	CPUMillis   int64 // 0: unknown
	MemoryBytes int64 // 0: unknown
	Source      string
}

// Capacity sources.
const (
	CapacityBudget   = "budget"   // the Owner's CI budget for the node
	CapacityHardware = "hardware" // the node's reported hardware
	CapacityUnknown  = "unknown"  // neither yet (a node that never sent runner.metrics)
)

// NodeCapacity is the node's CI capacity: its explicit budget where set, else its hardware (threads, memory).
func NodeCapacity(n Node, threads int, memoryBytes int64) Capacity {
	c := Capacity{CPUMillis: n.BudgetCPUMillis, MemoryBytes: n.BudgetMemoryBytes, Source: CapacityBudget}
	if c.CPUMillis == 0 && c.MemoryBytes == 0 {
		c = Capacity{CPUMillis: int64(threads) * 1000, MemoryBytes: memoryBytes, Source: CapacityHardware}
		if c.CPUMillis <= 0 && c.MemoryBytes <= 0 {
			return Capacity{Source: CapacityUnknown}
		}
	}
	return c
}

// Allocated sums the limits of the node's runners that are not being removed.
func Allocated(rs []Runner) Resources {
	var a Resources
	for _, r := range rs {
		if r.Removed() {
			continue
		}
		a.CPUMillis += r.Spec.Resources.CPUMillis
		a.MemoryBytes += r.Spec.Resources.MemoryBytes
	}
	return a
}

// CheckBudget refuses limits beyond the node's capacity (each container gets its full limit, the slice caps the
// sum: KIN-A-31 §3.4). An unknown capacity is not checked. Oversubscription is allowed only when the Owner
// confirmed it.
func CheckBudget(c Capacity, allocated Resources, add []Resources, confirmed bool) error {
	if confirmed {
		return nil
	}
	cpu, mem := allocated.CPUMillis, allocated.MemoryBytes
	for _, r := range add {
		cpu += r.CPUMillis
		mem += r.MemoryBytes
	}
	if c.CPUMillis > 0 && cpu > c.CPUMillis || c.MemoryBytes > 0 && mem > c.MemoryBytes {
		return ErrOversubscribed
	}
	return nil
}
