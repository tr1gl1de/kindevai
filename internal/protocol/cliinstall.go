package protocol

import (
	"fmt"
	"slices"
	"time"
)

// Installing an AI CLI on a runner from the panel (KIN-290, KB KIN-A-18). The Control Plane sends only the CLI's id from
// a fixed list: never a command, a URL, a package name or a version. The runner knows the official source of each
// CLI, verifies what it downloads and installs it without root into a directory of its own. It advertises the command
// unless its operator turned that off (ai-runner run --cli-install=off). Progress and outcome ride on
// runner.cli.status (CLIStatus.Install).
const CommandCLIInstall = "cli.install" // body: CLIInstall

// The AI CLIs that can be installed (CLIInstall.CLI).
const (
	CLIClaude = "claude"
	CLICodex  = "codex"
)

// InstallableCLIs lists them.
func InstallableCLIs() []string { return []string{CLIClaude, CLICodex} }

// CLIInstall is the body of cli.install.
type CLIInstall struct {
	RequestID string `json:"requestId"`
	CLI       string `json:"cli"`
}

// Validate checks the request id and that the CLI is one of the list.
func (i CLIInstall) Validate() error {
	if err := checkUpdateID(i.RequestID); err != nil {
		return err
	}
	if !slices.Contains(InstallableCLIs(), i.CLI) {
		return fmt.Errorf("%w: cli", ErrChannelField)
	}
	return nil
}

// Phases of an install (CLIInstallState.Phase); the last two are outcomes.
const (
	InstallPreparing   = "preparing"   // asking the registry for the release and checking its signature
	InstallDownloading = "downloading" // Percent says how much
	InstallUnpacking   = "unpacking"
	InstallChecking    = "checking" // the new CLI is asked for its version
	InstallInstalled   = "installed"
	InstallFailed      = "failed" // Code says why; nothing was changed
)

// Why an install failed (CLIInstallState.Code): fixed values, never an error text (it could name a path or a proxy).
const (
	InstallErrAlreadyInstalled = "already_installed" // the machine's owner installed this CLI; it is never modified
	InstallErrPlatform         = "unsupported_platform"
	InstallErrNoSpace          = "no_space"
	InstallErrNetworkProfile   = "network_profile" // the runner's network profile cannot be applied
	InstallErrProxy            = "proxy"
	InstallErrDownload         = "download"     // the registry cannot be reached or refused
	InstallErrVerification     = "verification" // signature or checksum mismatch
	InstallErrPackage          = "package"      // not the expected contents or release
	InstallErrDoesNotRun       = "does_not_run" // the downloaded CLI does not start on this machine
	InstallErrDirectory        = "directory"    // the install directory cannot be written or is not private to the runner
	InstallErrInterrupted      = "interrupted"  // the runner stopped meanwhile
	InstallErrTimeout          = "timeout"      // took too long
	InstallErrInternal         = "internal"     // anything else: the runner's log has the details
	InstallErrNoAnswer         = "no_answer"    // set by the Control Plane: no outcome within its window
)

func installCodes() []string {
	return []string{InstallErrAlreadyInstalled, InstallErrPlatform, InstallErrNoSpace, InstallErrNetworkProfile, InstallErrProxy,
		InstallErrDownload, InstallErrVerification, InstallErrPackage, InstallErrDoesNotRun, InstallErrDirectory,
		InstallErrInterrupted, InstallErrTimeout, InstallErrInternal}
}

// CLIInstallState is the runner's running or last install (CLIStatus.Install).
type CLIInstallState struct {
	RequestID string `json:"requestId"`
	CLI       string `json:"cli"`
	Phase     string `json:"phase"`
	Percent   int    `json:"percent,omitempty"` // of the download
	Version   string `json:"version,omitempty"` // X.Y.Z, once known
	Code      string `json:"code,omitempty"`    // with InstallFailed
	At        string `json:"at"`                // RFC 3339, the runner's clock
}

// Ended reports an outcome.
func (s CLIInstallState) Ended() bool { return s.Phase == InstallInstalled || s.Phase == InstallFailed }

// normalized maps a code a newer runner may use to internal.
func (s CLIInstallState) normalized() CLIInstallState {
	if s.Phase == InstallFailed && !slices.Contains(installCodes(), s.Code) {
		s.Code = InstallErrInternal
	}
	return s
}

// Validate checks every field: the Control Plane stores and audits what passes.
func (s CLIInstallState) Validate() error {
	if err := (CLIInstall{RequestID: s.RequestID, CLI: s.CLI}).Validate(); err != nil {
		return err
	}
	switch s.Phase {
	case InstallPreparing, InstallDownloading, InstallUnpacking, InstallChecking, InstallInstalled, InstallFailed:
	default:
		return wErr("cli install: phase")
	}
	if s.Percent < 0 || s.Percent > 100 {
		return wErr("cli install: percent")
	}
	if _, ok := ParseVersion(s.Version); !ok && (s.Version != "" || s.Phase == InstallInstalled) {
		return wErr("cli install: version")
	}
	if (s.Phase == InstallFailed) != (s.Code != "") || s.Code != "" && !slices.Contains(installCodes(), s.Code) {
		return wErr("cli install: code")
	}
	if _, err := time.Parse(time.RFC3339, s.At); err != nil {
		return wErr("cli install: time")
	}
	return nil
}
