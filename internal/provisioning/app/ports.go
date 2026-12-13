// Package app holds the provisioning use cases (KIN-210): host-key confirmation, the provisioning job (connect,
// preflight, plan, confirmation, install) and its progress.
//
// Credentials are the one deliberate exception to "external calls go through the outbox" (KB KIN-A-31 §3.11, §9):
// they exist only in the memory of the running job, so the SSH work runs in a bounded in-process goroutine and a
// Control Plane restart fails the job instead of resuming it.
package app

import (
	"context"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

// KnownHosts stores the confirmed host keys.
type KnownHosts interface {
	KnownHost(ctx context.Context, host string, port int) (domain.KnownHost, error) // ErrNotFound
	SaveKnownHost(ctx context.Context, k domain.KnownHost) error
	DeleteKnownHost(ctx context.Context, host string, port int) error
}

// Jobs stores provisioning jobs (never credentials).
type Jobs interface {
	CreateJob(ctx context.Context, j domain.Job) error
	SaveJob(ctx context.Context, j domain.Job) error
	Job(ctx context.Context, id string) (domain.Job, error) // ErrNotFound
	Jobs(ctx context.Context, limit int) ([]domain.Job, error)
	Unfinished(ctx context.Context) ([]domain.Job, error)
}

// Connector reaches servers over SSH.
type Connector interface {
	// ScanHostKey connects without logging in and returns the key the server presents.
	ScanHostKey(ctx context.Context, host string, port int) (domain.HostKey, error)
	// Connect logs in, accepting only the known host key. Errors wrap ErrHostKeyMismatch or ErrAuth.
	Connect(ctx context.Context, t domain.Target, c domain.Credentials, known domain.KnownHost) (Host, error)
}

// Host is a logged-in server.
type Host interface {
	// Privilege finds how commands get root: as root, with passwordless sudo or with the sudo password.
	Privilege(ctx context.Context) (domain.Privilege, error)
	// Preflight runs the read-only check as root and returns its raw output.
	Preflight(ctx context.Context) (string, error)
	// Install runs the confirmed plan as root, passing each output line to line.
	Install(ctx context.Context, in InstallInput, line func(string)) error
	Close() error
}

// InstallInput is what the install needs besides the plan.
type InstallInput struct {
	Server    string // the Control Plane URL the runner enrolls with
	Version   string // the runner release, "" for the latest
	Packages  string // system packages to install, validated names
	Token     []byte // one-time enrollment token; nil when the runner is already enrolled
	Installer []byte // the runner installer script (install.sh)
	// DockerAccess: the Owner allowed the runner access to Docker. Without it the install refuses to grant any (KIN-317).
	DockerAccess bool
}

// TokenIssuer issues one-time runner enrollment tokens (the runners context).
type TokenIssuer interface {
	IssueEnrollmentToken(ctx context.Context, actor auth.Principal) (id string, token []byte, err error)
	// RevokeEnrollmentToken revokes an unused token (after a failed install); a used one stays as it is.
	RevokeEnrollmentToken(ctx context.Context, actor auth.Principal, id string) error
}

// AuditLog records audit events.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// Audit event kinds.
const (
	KindHostKeyConfirmed = "provisioning.host_key_confirmed"
	KindHostKeyForgotten = "provisioning.host_key_forgotten"
	KindStarted          = "provisioning.started"
	KindConfirmed        = "provisioning.confirmed"
	KindSucceeded        = "provisioning.succeeded"
	KindFailed           = "provisioning.failed"
	KindCancelled        = "provisioning.cancelled"
)
