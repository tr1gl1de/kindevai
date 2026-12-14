package domain

import (
	"errors"
	"time"
)

// Installing an AI CLI on a runner from the panel (KIN-290, KB KIN-A-18).

// Errors of an install request.
var (
	ErrUnknownCLI        = errors.New("not a CLI that can be installed")
	ErrCLIInstalled      = errors.New("this CLI is installed on the runner already, not by the panel")
	ErrCLIInstallRunning = errors.New("a CLI install of this runner is still running")
)

// Outcomes of an install (CLIInstall.Status; "": none yet).
const (
	CLIInstallInstalled = "installed"
	CLIInstallFailed    = "failed"
)

// CLIInstallWindow is how long a request without an outcome blocks the next one for the runner: the runner's own limit
// (25 minutes) and some time to deliver the command and the outcome.
const CLIInstallWindow = 30 * time.Minute

// CLIInstallShown is how long the last outcome is shown on the runner.
const CLIInstallShown = 24 * time.Hour

// CLIInstall is an install the Control Plane asked a runner for.
type CLIInstall struct {
	RequestID, RunnerID, CLI string
	RequestedAt              time.Time
	Status                   string
	Version                  string // installed
	Code                     string // why it failed (protocol.InstallErr…)
	FinishedAt               *time.Time
}

// Pending: no outcome yet, and one can still come at now.
func (i CLIInstall) Pending(now time.Time) bool {
	return i.FinishedAt == nil && now.Sub(i.RequestedAt) < CLIInstallWindow
}

// CLIInstallCommand is the command that installs cli, or updates the runner's own copy, by hand on a runner installed as
// layout, built only from the constants here (as CLISignIn). installer: the runner has `ai-runner cli-install`; an older
// one gets the vendor's npm command, which needs Node.js. Exact false: run it as the runner's user, with its own
// --cli-home if it has one. nil for an unknown CLI.
func CLIInstallCommand(cli, layout string, installer bool) *ManualInstall {
	pkg := map[string]string{CLIClaude: "@anthropic-ai/claude-code", CLICodex: "@openai/codex"}[cli]
	switch {
	case pkg == "":
		return nil
	case !installer:
		return &ManualInstall{Command: "npm install -g " + pkg}
	case layout == LayoutUser:
		return &ManualInstall{Exact: true, Command: "~/.local/bin/ai-runner cli-install " + cli}
	case layout == LayoutSystem:
		return &ManualInstall{Exact: true, Command: "sudo -u kindevai-runner /usr/local/bin/ai-runner cli-install " + cli +
			" --cli-home /var/lib/kindevai-runner-home --data-dir /var/lib/kindevai-runner"}
	}
	return &ManualInstall{Command: "ai-runner cli-install " + cli}
}

// ManualInstall is how to install a CLI by hand.
type ManualInstall struct {
	Exact   bool
	Command string
}
