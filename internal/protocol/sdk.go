package protocol

import (
	"fmt"
	"regexp"
	"slices"
)

// SDKs a runner finds and installs by itself (KB KIN-A-15 routing, KIN-A-18). A step that needs go, node or npm no
// longer waits for a runner that has it on the service's PATH:
//   - the runner looks for every probed tool beside PATH too and says where it found each (Capabilities.ToolOrigins);
//   - a tool it does not have but can install is advertised in Capabilities.Installable, and the Control Plane places
//     a step that needs it on such a runner unless the project's Owner turned that off;
//   - the assignment names the step's capabilities (Assign.Capabilities) and the project's policy
//     (Assign.SDKInstall); the runner installs what is missing before the CLI starts, reports it on
//     execution.started (Started.SDKs) and fails the attempt with FailureSDKInstall and a fixed code otherwise.
//
// What can be installed and from where is this file's closed list. Nothing on the wire names a URL, a command or a
// path: the Control Plane sends capability names and on/off, the runner answers with an SDK of the list, a strict
// version, the list's host and a checksum. The version is the runner's choice from the checkout, inside its own
// allowed range. Every field is optional, so a runner and a Control Plane of different releases still talk: an older
// Control Plane ignores the new fields (Capabilities.Tools stays "found tools only", so it keeps waiting for a runner
// that has the tool), an older runner ignores the assignment's.

// CapabilitySDKInstall is advertised in Capabilities.Commands by a runner that installs SDKs for an assignment
// (Assign.Capabilities, Assign.SDKInstall). It is not a command; a runner whose operator turned the install off
// (ai-runner run --sdk-install=off) or that runs as root still advertises it and reports no installable tool.
const CapabilitySDKInstall = "execution.assign.sdk_install"

// Where a runner got a tool (Capabilities.ToolOrigins). None: a runner that predates the field (PATH).
const (
	ToolOriginPath      = "path"      // on the service's PATH or among the runner's own AI CLIs
	ToolOriginFound     = "found"     // in a standard install location or a version manager, beside PATH
	ToolOriginInstalled = "installed" // installed by the runner into its data directory
)

// The SDKs a runner can install.
const (
	SDKGo   = "go"
	SDKNode = "node" // brings npm
)

// InstallableSDKs lists them, sorted.
func InstallableSDKs() []string { return []string{SDKGo, SDKNode} }

// SDKOfTool is the SDK that provides a probed tool, when a runner can install one.
func SDKOfTool(tool string) (string, bool) {
	switch tool {
	case "go":
		return SDKGo, true
	case "node", "npm":
		return SDKNode, true
	}
	return "", false
}

// SDKSource is the official host an SDK is downloaded from, as install reports name it ("" for anything else). The
// runner pins the hosts it really talks to; this is the name the journal and the panel show.
func SDKSource(sdk string) string {
	switch sdk {
	case SDKGo:
		return "go.dev"
	case SDKNode:
		return "nodejs.org"
	}
	return ""
}

func sdkErr(field string) error { return fmt.Errorf("%w: sdk: %s", ErrChannelField, field) }

func (c Capabilities) hasTool(name string) bool {
	return slices.ContainsFunc(c.Tools, func(t Tool) bool { return t.Name == name })
}

// runnerInstalls reports a tool a runner may have installed itself: an SDK's tool or an AI CLI (cliinstall.go).
func runnerInstalls(tool string) bool {
	_, ok := SDKOfTool(tool)
	return ok || slices.Contains(InstallableCLIs(), tool)
}

// ToolOrigin is where the runner got a tool it has, as this release reads it: "" for a tool it did not report or
// one without an origin (a runner that predates the field), ToolOriginFound for an origin this release does not
// know (a newer runner's) and for "installed" on a tool no runner installs.
func (c Capabilities) ToolOrigin(name string) string {
	if !c.hasTool(name) {
		return ""
	}
	switch o := c.ToolOrigins[name]; o {
	case "", ToolOriginPath, ToolOriginFound:
		return o
	case ToolOriginInstalled:
		if runnerInstalls(name) {
			return o
		}
	}
	return ToolOriginFound
}

// InstallableTools are the tools the runner does not have and can install, as this release reads them: only tools
// of the closed list, without those in Tools, each once, sorted. Never nil.
func (c Capabilities) InstallableTools() []string {
	out := []string{}
	for _, name := range c.Installable {
		if _, ok := SDKOfTool(name); ok && !c.hasTool(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// CanInstall reports whether the runner advertised name as installable (InstallableTools).
func (c Capabilities) CanInstall(name string) bool {
	return slices.Contains(c.InstallableTools(), name)
}

// ValidateSDK checks ToolOrigins and Installable as a runner of this release sends them: an origin for reported
// tools only and of the known values ("installed" only for what a runner installs), installable tools of the closed
// list only, each once and none that the runner already has. A reader that must accept a newer runner uses
// ToolOrigin and InstallableTools instead.
func (c Capabilities) ValidateSDK() error {
	if len(c.ToolOrigins) > MaxTools || len(c.Installable) > MaxTools {
		return sdkErr("too many tools")
	}
	for name, o := range c.ToolOrigins {
		if !c.hasTool(name) {
			return sdkErr("origin of an unreported tool")
		}
		switch o {
		case ToolOriginPath, ToolOriginFound:
		case ToolOriginInstalled:
			if !runnerInstalls(name) {
				return sdkErr("tool origin")
			}
		default:
			return sdkErr("tool origin")
		}
	}
	for i, name := range c.Installable {
		if _, ok := SDKOfTool(name); !ok {
			return sdkErr("installable tool")
		}
		if c.hasTool(name) || slices.Contains(c.Installable[:i], name) {
			return sdkErr("installable tool listed twice or present")
		}
	}
	return nil
}

// The project's policy in an assignment (Assign.SDKInstall).
const (
	SDKInstallOn  = "on"
	SDKInstallOff = "off" // the project's Owner turned the install off: the runner uses only what it finds
)

// SDKInstallAllowed reports whether the assignment lets the runner install a missing SDK: absent (a Control Plane
// that predates the policy) or SDKInstallOn. Any other value forbids it. The runner's own switches come on top.
func (a Assign) SDKInstallAllowed() bool { return a.SDKInstall == "" || a.SDKInstall == SDKInstallOn }

// NeededSDKs are the SDKs that provide the step's capabilities, each once, sorted: the only things an assignment can
// make a runner install. A capability outside the list (python3, git, anything unknown) names none.
func (a Assign) NeededSDKs() []string {
	var out []string
	for _, c := range a.Capabilities {
		if sdk, ok := SDKOfTool(c); ok && !slices.Contains(out, sdk) {
			out = append(out, sdk)
		}
	}
	slices.Sort(out)
	return out
}

// MaxSDKReports bounds Started.SDKs.
const MaxSDKReports = 4

var sha256RE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SDKInstalled is one SDK of the runner's data directory an attempt runs with (Started.SDKs): what the journal, the
// audit and the task's chat say. Version is strict X.Y.Z, Source the SDK's official host (SDKSource), SHA256 the
// verified checksum of the downloaded archive. Reused: it was installed by an earlier attempt, nothing was downloaded.
type SDKInstalled struct {
	SDK     string `json:"sdk"`
	Version string `json:"version"`
	Source  string `json:"source"`
	SHA256  string `json:"sha256"`
	Reused  bool   `json:"reused,omitempty"`
}

// Validate checks every field: the Control Plane stores and shows what passes.
func (s SDKInstalled) Validate() error {
	if !slices.Contains(InstallableSDKs(), s.SDK) {
		return sdkErr("name")
	}
	if _, ok := ParseVersion(s.Version); !ok {
		return sdkErr("version")
	}
	if s.Source != SDKSource(s.SDK) {
		return sdkErr("source")
	}
	if !sha256RE.MatchString(s.SHA256) {
		return sdkErr("sha256")
	}
	return nil
}

// Validate checks the SDK report of execution.started: at most MaxSDKReports valid entries, one per SDK.
func (s Started) Validate() error {
	if len(s.SDKs) > MaxSDKReports {
		return sdkErr("too many reports")
	}
	seen := map[string]bool{}
	for _, r := range s.SDKs {
		if err := r.Validate(); err != nil {
			return err
		}
		if seen[r.SDK] {
			return sdkErr("duplicate report")
		}
		seen[r.SDK] = true
	}
	return nil
}

// FailureSDKInstall is Failure.Code of an attempt whose SDK install failed (Failure.SDK says which and why): the CLI
// never started. Trying again cannot mend most reasons, so the step waits for the Owner (BLOCKED with the code)
// instead of using its retry budget.
const FailureSDKInstall = "sdk_install"

// Why an SDK install failed (SDKFailure.Code): fixed values, never an error text (it could name a path or a proxy).
const (
	SDKErrDisabled       = "disabled"               // the install is off on this runner (its operator's flag, root) or for the project
	SDKErrPlatform       = InstallErrPlatform       // no official build for this OS and architecture
	SDKErrVersion        = "version"                // the version the checkout asks for is outside the allowed range or not published
	SDKErrSource         = "source"                 // the download left the pinned official hosts (another host, a redirect, http)
	SDKErrNetworkProfile = InstallErrNetworkProfile // the runner's network profile cannot be applied (strict without a proxy)
	SDKErrProxy          = InstallErrProxy
	SDKErrDownload       = InstallErrDownload     // the official source cannot be reached or refused
	SDKErrVerification   = InstallErrVerification // checksum or signature mismatch
	SDKErrPackage        = InstallErrPackage      // the archive is not what an SDK looks like (escapes, links, size)
	SDKErrNoSpace        = InstallErrNoSpace
	SDKErrDirectory      = InstallErrDirectory  // the SDK directory cannot be written or is not private to the runner
	SDKErrDoesNotRun     = InstallErrDoesNotRun // the installed SDK does not start on this machine
	SDKErrInterrupted    = InstallErrInterrupted
	SDKErrTimeout        = InstallErrTimeout
	SDKErrInternal       = InstallErrInternal // anything else: the runner's log has the details
)

// SDKInstallCodes lists every SDKFailure.Code.
func SDKInstallCodes() []string {
	return []string{SDKErrDisabled, SDKErrPlatform, SDKErrVersion, SDKErrSource, SDKErrNetworkProfile, SDKErrProxy,
		SDKErrDownload, SDKErrVerification, SDKErrPackage, SDKErrNoSpace, SDKErrDirectory, SDKErrDoesNotRun,
		SDKErrInterrupted, SDKErrTimeout, SDKErrInternal}
}

// SDKFailure is Failure.SDK: the SDK whose install failed, the version it was to be (once chosen) and the code.
type SDKFailure struct {
	SDK     string `json:"sdk"`
	Version string `json:"version,omitempty"`
	Code    string `json:"code"`
}

// Validate checks every field.
func (f SDKFailure) Validate() error {
	if !slices.Contains(InstallableSDKs(), f.SDK) {
		return sdkErr("name")
	}
	if _, ok := ParseVersion(f.Version); !ok && f.Version != "" {
		return sdkErr("version")
	}
	if !slices.Contains(SDKInstallCodes(), f.Code) {
		return sdkErr("failure code")
	}
	return nil
}

// Normalized maps a code a newer runner may use to internal and drops a version that is not strict. The SDK is kept
// as it is: one outside the list still fails Validate.
func (f SDKFailure) Normalized() SDKFailure {
	if !slices.Contains(SDKInstallCodes(), f.Code) {
		f.Code = SDKErrInternal
	}
	if _, ok := ParseVersion(f.Version); !ok {
		f.Version = ""
	}
	return f
}

// SDKInstallFailure is the body of execution.failed for a failed install. The reason is built from the normalized
// fields only, so no error text or checkout content reaches it.
func SDKInstallFailure(f SDKFailure) Failure {
	f = f.Normalized()
	what := f.SDK
	if f.Version != "" {
		what += " " + f.Version
	}
	return Failure{Reason: "sdk install failed: " + what + ": " + f.Code, Code: FailureSDKInstall, SDK: &f}
}
