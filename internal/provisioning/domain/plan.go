package domain

import (
	"slices"
	"strings"
)

// StepID names an install step.
type StepID string

// Install steps, in the order they run.
const (
	StepPackages StepID = "packages" // apt-get install of missing tools (curl, git, tar, ca-certificates)
	StepDocker   StepID = "docker"   // apt-get install docker.io (the distribution's package), only when missing
	StepRunner   StepID = "runner"   // the Kindevai runner: binary, systemd unit with --ci-workloads, service start
	StepEnroll   StepID = "enroll"   // registration with this Control Plane (one-time enrollment token)
)

// Step is one entry of the plan shown before anything is installed.
type Step struct {
	ID StepID `json:"id"`
	// Run is false for a step that is already done on the server (Reason says why), so a repeated provisioning
	// neither installs nor registers anything twice.
	Run    bool   `json:"run"`
	Reason string `json:"reason,omitempty"`
	// Dangerous marks a step that changes the system outside Kindevai's own files (system packages, a new daemon);
	// it needs a separate confirmation.
	Dangerous bool     `json:"dangerous"`
	Packages  []string `json:"packages,omitempty"`
	// DockerAccess: this step gives the runner access to Docker (or CI workloads the use of it), which is equivalent to
	// root on the server; it needs a confirmation of its own (KIN-317). Empty when nothing is granted.
	DockerAccess DockerAccess `json:"dockerAccess,omitempty"`
}

// DockerAccess says to whom the runner step gives access to Docker.
type DockerAccess string

// Docker access grants.
const (
	DockerAccessNew   DockerAccess = "new"   // a runner that is installed now
	DockerAccessAdded DockerAccess = "added" // an existing runner that did not have it
	DockerAccessCI    DockerAccess = "ci"    // an existing runner that has it; CI workloads now use it
)

// Plan is what the install will do. Blocked plans cannot be confirmed.
type Plan struct {
	Steps    []Step   `json:"steps"`
	Blockers []string `json:"blockers"`
}

// NewPlan derives the plan from a preflight. It never plans what KIN-A-30 §4.4 forbids: no change to an existing
// Docker daemon or its configuration, to other containers, the firewall, SSH, no OS upgrade and no reboot.
func NewPlan(p Preflight) Plan {
	pl := Plan{Blockers: p.Blockers()}
	if pl.Blockers == nil {
		pl.Blockers = []string{}
	}
	pkgs := slices.Clone(p.Missing)
	slices.Sort(pkgs)
	if len(pkgs) > 0 {
		pl.Steps = append(pl.Steps, Step{ID: StepPackages, Run: true, Dangerous: true, Packages: pkgs})
	} else {
		pl.Steps = append(pl.Steps, Step{ID: StepPackages, Reason: "present"})
	}
	if p.Docker == "" {
		pl.Steps = append(pl.Steps, Step{ID: StepDocker, Run: true, Dangerous: true, Packages: []string{"docker.io"}})
	} else {
		pl.Steps = append(pl.Steps, Step{ID: StepDocker, Reason: "present"}) // its configuration is left as it is
	}
	runner := Step{ID: StepRunner, Run: true}
	switch { // the binary is replaced; the registration and the operator's settings in the unit are kept
	case p.AgentInstalled && p.AgentCIWorkloads:
		runner.Reason = "upgrade"
	case p.AgentInstalled: // the installer merges --ci-workloads and the docker group into the unit (KIN-255)
		runner.Reason = "upgrade_merge"
	}
	switch { // the installer turns CI workloads on and puts the service into the docker group
	case !p.AgentInstalled:
		runner.DockerAccess = DockerAccessNew
	case !p.AgentDockerAccess:
		runner.DockerAccess = DockerAccessAdded
	case !p.AgentCIWorkloads:
		runner.DockerAccess = DockerAccessCI
	}
	pl.Steps = append(pl.Steps, runner)
	if p.AgentEnrolled {
		pl.Steps = append(pl.Steps, Step{ID: StepEnroll, Reason: "enrolled"})
	} else {
		pl.Steps = append(pl.Steps, Step{ID: StepEnroll, Run: true})
	}
	return pl
}

// Dangerous reports whether a step that will run needs the separate confirmation.
func (p Plan) Dangerous() bool {
	return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Run && s.Dangerous })
}

// GrantsDocker reports whether the plan gives the runner access to Docker, which needs its own confirmation.
func (p Plan) GrantsDocker() bool {
	return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.Run && s.DockerAccess != "" })
}

// Runs reports whether step id will run.
func (p Plan) Runs(id StepID) bool {
	return slices.ContainsFunc(p.Steps, func(s Step) bool { return s.ID == id && s.Run })
}

// Packages is the space-separated list of system packages the plan installs (validated names only).
func (p Plan) Packages() string {
	var out []string
	for _, s := range p.Steps {
		if s.Run {
			for _, x := range s.Packages {
				if x == "docker.io" || slices.Contains(RequiredTools, x) {
					out = append(out, x)
				}
			}
		}
	}
	return strings.Join(out, " ")
}
