package domain

import (
	"errors"
	"slices"
	"time"
)

// Docker isolation modes (KIN-217, KB KIN-A-30 §8/§15, RFC KIN-A-31 §3.4). The wire names are protocol.DockerMode*;
// the domain repeats them so it stays free of the protocol package.
const (
	ModeDind       = "dind"
	ModeIsolated   = "isolated"
	ModeHostSocket = "host-socket"
)

var (
	// ErrCriticalApps: host-socket on a node that hosts third-party applications (the Owner's flag, non-Kindevai
	// containers on its Docker daemon, or a count the agent could not report) without the Owner's confirmation.
	ErrCriticalApps = errors.New("the node hosts third-party applications: host-socket needs explicit confirmation")
	// ErrPublicRepository: host-socket for a public repository, whose workflows (pull requests from forks) are not
	// trusted. Never allowed.
	ErrPublicRepository = errors.New("host-socket is never allowed for a public repository")
	// ErrPublicRepositoryDind: dind for a public repository without the Owner's explicit confirmation (KIN-223). The
	// sidecar is privileged: a workflow from a fork's pull request can take root on the node through it.
	ErrPublicRepositoryDind = errors.New("dind for a public repository needs explicit confirmation")
)

// ForeignFresh is how old the agent's count of foreign containers may be (it comes with every status, at least
// every minute); an older count is unknown.
const ForeignFresh = 5 * time.Minute

// HostProtected reports whether host-socket on the node needs the Owner's confirmation: the Owner flagged it as
// hosting critical third-party applications, or its Docker daemon has containers Kindevai does not own, or the
// agent's count is missing or older than ForeignFresh (an older agent, Docker unreachable, the node away) — fail
// closed.
func (n Node) HostProtected(now time.Time) bool {
	f := n.ForeignContainers
	return n.CriticalApps || f == nil || *f > 0 || n.ForeignAt == nil || now.Sub(*n.ForeignAt) > ForeignFresh
}

// ReportForeign records the agent's count of foreign containers (nil: unknown).
func (n *Node) ReportForeign(count *int, now time.Time) {
	n.ForeignContainers, n.ForeignAt = count, &now
}

// CheckHostSocket decides whether a host-socket runner of repo may go on a node (protected: HostProtected). The
// mode never comes by default: the trusted opt-in and the step-up are checked before (Deploy, the HTTP guard).
func CheckHostSocket(repo Repository, protected, confirmed bool) error {
	if !repo.Private {
		return ErrPublicRepository
	}
	if protected && !confirmed {
		return ErrCriticalApps
	}
	return nil
}

// CheckPublicDind decides whether a runner of mode ("" = dind) may run for repo: dind for a public repository needs
// the Owner's confirmation (KIN-223); everything else is decided elsewhere (CheckHostSocket).
func CheckPublicDind(mode string, repo Repository, confirmed bool) error {
	if (mode == "" || mode == ModeDind) && !repo.Private && !repo.Gone && !confirmed { // a gone one: ErrRepoUnavailable
		return ErrPublicRepositoryDind
	}
	return nil
}

// PublicDind reports whether the runner is a dind runner of a public repository (KIN-223).
func (r Runner) PublicDind() bool {
	return (r.Spec.DockerMode == "" || r.Spec.DockerMode == ModeDind) && !r.Repo.Private && !r.Repo.Gone
}

// ModeProfile is what the Owner must know about a Docker mode on one node (the UI shows it before a deploy).
type ModeProfile struct {
	Mode      string
	Available bool // the node's agent can run it now
	// Recommended: the default for Docker workloads (dind).
	Recommended bool
	// ResourceGuarantee: the runner's slice limits everything the job starts (false for host-socket: containers the
	// job starts through the host socket run outside the slice, unlimited).
	ResourceGuarantee bool
	// SecurityBoundary: malicious workflow code stays confined (only isolated: dind is privileged, host-socket is
	// root on the node).
	SecurityBoundary bool
	// Trusted: an explicit trusted opt-in with step-up (host-socket only).
	Trusted bool
	// NeedsConfirmation: the node is protected; host-socket also needs the critical-apps confirmation.
	NeedsConfirmation bool
	// Risk is a stable risk code for the UI's text: dind_privileged, isolated_no_docker, host_socket_root.
	Risk string
}

// Mode risk codes (the UI translates them, KB KIN-A-31 «KIN-217»).
const (
	RiskDindPrivileged   = "dind_privileged"
	RiskIsolatedNoDocker = "isolated_no_docker"
	RiskHostSocketRoot   = "host_socket_root"
)

// ModeProfiles describes every mode on a node that can run available, protected as HostProtected says.
func ModeProfiles(available []string, protected bool) []ModeProfile {
	return []ModeProfile{
		{Mode: ModeDind, Available: slices.Contains(available, ModeDind), Recommended: true, ResourceGuarantee: true,
			Risk: RiskDindPrivileged},
		{Mode: ModeIsolated, Available: slices.Contains(available, ModeIsolated), ResourceGuarantee: true,
			SecurityBoundary: true, Risk: RiskIsolatedNoDocker},
		{Mode: ModeHostSocket, Available: slices.Contains(available, ModeHostSocket), Trusted: true,
			NeedsConfirmation: protected, Risk: RiskHostSocketRoot},
	}
}

// SetCriticalApps records the Owner's flag on the node.
func (n *Node) SetCriticalApps(on bool, by string, now time.Time) {
	n.CriticalApps, n.CriticalAppsBy, n.CriticalAppsAt = on, by, &now
}
