package protocol

import (
	"regexp"
	"slices"
)

// AI CLI sign-in status (KIN-281, KB KIN-A-18): for each AI CLI whether it is installed, its version and whether it is
// signed in. The runner sends runner.cli.status (fire-and-forget) when a link opens, when something changed and at
// least every CLIStatusIntervalSeconds, only when runner.authorized granted GrantCLIStatus. It is informational: it
// grants nothing and routing ignores it. It carries no credential, path, email or account name, only the fixed
// values below.
const TypeCLIStatus = "runner.cli.status" // runner → server: CLIStatus

// GrantCLIStatus lets a runner send runner.cli.status (Authorized.Capabilities).
const GrantCLIStatus = "cli_status"

// CLIStatusIntervalSeconds is how often a runner checks and reports again when nothing changed.
const CLIStatusIntervalSeconds = 300

// Sign-in states (CLIState.Login).
const (
	LoginSignedIn  = "signed_in"
	LoginSignedOut = "signed_out"
	LoginUnknown   = "unknown" // not installed, or the CLI gave no clear answer
)

// Runner layouts (CLIStatus.Layout): how the runner is installed, so that the Control Plane can word the sign-in
// command for this machine from its own constants. A path or a user name is never sent.
const (
	LayoutUser   = "user"   // install.sh as a user: ~/.local/bin/ai-runner, the CLIs' logins in that user's HOME
	LayoutSystem = "system" // install.sh as root: SystemRunnerBin, the CLIs' logins in SystemCLIHome
	LayoutCustom = "custom" // anything else
)

// The installer's fixed names (install.sh, deploy/runner): UserRunnerBin is relative to the user's HOME.
const (
	UserRunnerBin   = ".local/bin/ai-runner"
	SystemRunnerBin = "/usr/local/bin/ai-runner"
	SystemCLIHome   = "/var/lib/kindevai-runner-home"
)

// Bounds of runner.cli.status.
const (
	MaxCLIStates     = 8
	MaxCLIVersionLen = 128
)

// CLIStatus is the payload of runner.cli.status.
type CLIStatus struct {
	Layout string     `json:"layout"`
	CLIs   []CLIState `json:"clis"`
	// Installer: this runner has `ai-runner cli-install` (KIN-290), so that command can be shown for this machine.
	Installer bool `json:"installer,omitempty"`
	// Install is the running or last install asked for from the panel (KIN-290); absent: none.
	Install *CLIInstallState `json:"install,omitempty"`
}

// CLIState is one AI CLI on the runner's machine.
type CLIState struct {
	Name      string `json:"name"` // claude, codex
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"` // first line of `<name> --version`, sanitized; may be empty
	Login     string `json:"login"`
	// OutsidePath: not installed as far as tasks go, but the runner saw it in a usual per-user place (~/.local/bin,
	// nvm, …) that is not on its service's PATH (KIN-285). It is never run from there; the place is not sent.
	OutsidePath bool `json:"outsidePath,omitempty"`
	// Managed: the runner installed this CLI itself, in its own directory, and may update it (KIN-290).
	Managed bool `json:"managed,omitempty"`
}

var cliNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// Normalized maps the values a newer runner may use to the ones known here: another login state is unknown, another
// layout custom.
func (s CLIStatus) Normalized() CLIStatus {
	if s.Layout != LayoutUser && s.Layout != LayoutSystem {
		s.Layout = LayoutCustom
	}
	s.CLIs = slices.Clone(s.CLIs)
	for i, c := range s.CLIs {
		if c.Login != LoginSignedIn && c.Login != LoginSignedOut {
			s.CLIs[i].Login = LoginUnknown
		}
	}
	if s.Install != nil {
		in := s.Install.normalized()
		s.Install = &in
	}
	return s
}

// Validate checks the status: known values, unique names, printable bounded versions.
func (s CLIStatus) Validate() error {
	if s.Layout != LayoutUser && s.Layout != LayoutSystem && s.Layout != LayoutCustom {
		return wErr("cli status: layout")
	}
	if len(s.CLIs) > MaxCLIStates {
		return wErr("cli status: too many entries")
	}
	seen := map[string]bool{}
	for _, c := range s.CLIs {
		if !cliNameRe.MatchString(c.Name) || seen[c.Name] {
			return wErr("cli status: name")
		}
		seen[c.Name] = true
		if c.Login != LoginSignedIn && c.Login != LoginSignedOut && c.Login != LoginUnknown {
			return wErr("cli status: login")
		}
		if !shortText(c.Version, MaxCLIVersionLen) || !c.Installed && (c.Version != "" || c.Login != LoginUnknown) ||
			c.Installed && c.OutsidePath || c.Managed && !c.Installed {
			return wErr("cli status: version or state")
		}
	}
	if s.Install != nil {
		return s.Install.Validate()
	}
	return nil
}
