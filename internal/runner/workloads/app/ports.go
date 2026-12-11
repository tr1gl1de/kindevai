// Package app is the agent's workload manager (KIN-213, KB KIN-A-31 §3.3, §3.7–3.9): it keeps the node's desired
// state from workloads.apply on disk (the last valid one, so it works on while the Control Plane is away), performs
// workloads.action once per action id, and reconciles every managed GitHub Actions runner at start and every 30 s:
// containers (restart policy no: the agent, not Docker, decides what runs), the systemd slice, the GitHub
// registration (persistent, token just in time, never stored) and the drain before every stop.
//
// One operation per runner at a time (a per-runner lock); an operation that waits for a job (drain) holds only its
// own runner's lock.
package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// Container is the observed state of one container of a runner.
type Container struct {
	Role      string // domain.RoleRunner | domain.RoleDind
	Running   bool
	ExitCode  int
	OOMKilled bool
}

// Engine is the Docker side (adapters/docker). Every call is scoped to the runner id; the adapter touches only
// objects labelled for this node and a runner the manager knows (Manager.Known).
type Engine interface {
	Pull(ctx context.Context, ref string) error
	Create(ctx context.Context, p domain.Plan) error
	Start(ctx context.Context, p domain.Plan) error
	Stop(ctx context.Context, id string, timeoutSec int) error
	Kill(ctx context.Context, id string) error
	Remove(ctx context.Context, id string, volumes bool) error
	RemoveVolume(ctx context.Context, id, kind string) error
	Containers(ctx context.Context, id string) ([]Container, error)
	// Processes are the command lines in the runner container.
	Processes(ctx context.Context, id string) ([]string, error)
	// Exec runs cmd in the runner container; env may carry a token and goes only into the request body.
	Exec(ctx context.Context, id string, cmd, env []string, user string) (int, []byte, error)
	// Logs is the tail of the runner container's log.
	Logs(ctx context.Context, id string, tail, maxBytes int) ([]byte, error)
	// DindDisk measures the filesystem under the dind sidecar's own data volume (total, available bytes).
	DindDisk(ctx context.Context, id string) (total, avail int64, err error)
	// PruneDind prunes the sidecar's inner daemon only (never the host's).
	PruneDind(ctx context.Context, id string) error
	// CleanHostDir empties dir, a host-socket runner's own host directory, as root from a short-lived helper
	// container of image (the runner's pinned image) that binds only dir, at the same path (KIN-225).
	CleanHostDir(ctx context.Context, id, image, dir string) error
}

// Slices is the cgroup side (adapters/cgroup.Manager).
type Slices interface {
	Parent(id string) string
	Apply(ctx context.Context, id string, r domain.Resources) error
	Budget(ctx context.Context, cpuMillis, memoryBytes int64) error
	// Remove stops the slice and drops its limits (call it after the runner's containers are gone); a slice that
	// stopped but kept its runtime drop-ins is not an error.
	Remove(ctx context.Context, id string) error
}

// Store keeps State on disk (adapters/statefile): Save is durable when it returns.
type Store interface {
	Load() (State, bool, error)
	Save(State) error
}

// ControlPlane is what the manager asks the Control Plane for over the link (adapters/link): request/answer pairs
// that fail with ErrUnavailable while there is no link with the workloads grant.
type ControlPlane interface {
	// Token mints a registration or remove token just in time; it is used once and never stored.
	Token(ctx context.Context, runnerID, kind string) (protocol.WorkloadsToken, error)
	// Labels removes the runner's labels on GitHub (drain) or puts the spec's back.
	Labels(ctx context.Context, runnerID, op string) error
	// Logs sends a logs answer.
	Logs(ctx context.Context, l protocol.WorkloadsLogs) error
}

// ErrUnavailable: the Control Plane cannot be asked now (no link, no grant, no answer in time).
var ErrUnavailable = errors.New("control plane unavailable")

// CodeError is the Control Plane's failure code in workloads.token / workloads.labels.result.
type CodeError struct{ Code string }

func (e *CodeError) Error() string { return fmt.Sprintf("control plane refused: %s", e.Code) }

func code(err error) string {
	if c, ok := errors.AsType[*CodeError](err); ok {
		return c.Code
	}
	return ""
}

// reasonOf maps a Control Plane failure to a state reason.
func reasonOf(err error) string {
	switch code(err) {
	case protocol.TokenCodeRepoUnavailable, protocol.TokenCodeNotPermitted:
		return protocol.ReasonRepoUnavailable
	case protocol.LabelsCodeRunnerNotFound:
		return protocol.ReasonRegistrationLost
	}
	return protocol.ReasonConnectivity
}
