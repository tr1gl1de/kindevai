package domain

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Agent version and commands (KIN-231). A runner reports its agent version and the command kinds it implements on
// every connect; the Control Plane compares the version with its own release and never sends a kind the runner did
// not advertise.

// MaxCommands bounds the advertised command kinds (protocol.MaxCommands).
const MaxCommands = 32

var commandKindRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// WithAgent returns c with the runner's agent version and advertised command kinds (sorted). nil commands: a runner
// that predates advertising them (it implements the legacy kinds).
func (c Capabilities) WithAgent(version string, commands []string) (Capabilities, error) {
	version = strings.TrimSpace(version)
	if !printable(version, 64) {
		return Capabilities{}, &ValidationError{Field: "agentVersion", Code: "version_format"}
	}
	if len(commands) > MaxCommands {
		return Capabilities{}, &ValidationError{Field: "commands", Code: "too_many"}
	}
	var ks []string
	if commands != nil {
		ks = slices.Clone(commands)
		for _, k := range ks {
			if len(k) > 128 || !commandKindRe.MatchString(k) {
				return Capabilities{}, &ValidationError{Field: "commands", Code: "kind_format"}
			}
		}
		slices.Sort(ks)
		if len(slices.Compact(slices.Clone(ks))) != len(ks) {
			return Capabilities{}, &ValidationError{Field: "commands", Code: "duplicate_kind"}
		}
	}
	c.AgentVersion, c.Commands = version, ks
	return c, nil
}

// Release is a stable release version X.Y.Z.
type Release struct{ Major, Minor, Patch int }

// Compare orders releases.
func (r Release) Compare(o Release) int {
	return cmp.Or(cmp.Compare(r.Major, o.Major), cmp.Compare(r.Minor, o.Minor), cmp.Compare(r.Patch, o.Patch))
}

func (r Release) String() string {
	return strconv.Itoa(r.Major) + "." + strconv.Itoa(r.Minor) + "." + strconv.Itoa(r.Patch)
}

var releaseRe = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

// ParseRelease parses a stable release version ("1.4.0" or "v1.4.0"); dev builds and pre-releases are not releases.
func ParseRelease(v string) (Release, bool) {
	m := releaseRe.FindStringSubmatch(v)
	if m == nil {
		return Release{}, false
	}
	n := func(s string) int { x, _ := strconv.Atoi(s); return x }
	return Release{n(m[1]), n(m[2]), n(m[3])}, true
}

// AgentStatus compares a runner's agent with the Control Plane's release.
type AgentStatus string

const (
	AgentCurrent  AgentStatus = "current"
	AgentOutdated AgentStatus = "outdated" // older than the Control Plane, or predates version reporting
	AgentNewer    AgentStatus = "newer"
	AgentUnknown  AgentStatus = "unknown" // never connected, or a dev build on either side
)

// AgentStatusOf compares the runner's last capability report (nil: never reported) with the Control Plane's version.
func AgentStatusOf(c *Capabilities, controlPlane string) AgentStatus {
	cp, ok := ParseRelease(controlPlane)
	if !ok || c == nil {
		return AgentUnknown
	}
	if c.AgentVersion == "" {
		return AgentOutdated // a runner from before KIN-231 reports no version
	}
	a, ok := ParseRelease(c.AgentVersion)
	if !ok {
		return AgentUnknown
	}
	switch a.Compare(cp) {
	case -1:
		return AgentOutdated
	case 1:
		return AgentNewer
	}
	return AgentCurrent
}

// Updating an agent from the panel (KIN-232). The Control Plane asks an outdated runner that advertised
// agent.update to update itself to the Control Plane's own release; the runner reports the outcome in its next
// capability report.

var (
	// ErrNoReleaseVersion: the Control Plane is a development build; it has no release to update agents to.
	ErrNoReleaseVersion = errors.New("the Control Plane is not a release build")
	// ErrAgentCurrent: the runner's agent is not older than the Control Plane (or its version is unknown).
	ErrAgentCurrent = errors.New("the runner's agent is not outdated")
	// ErrAgentUpdateRunning: an agent update of the runner was requested and has no outcome yet (KIN-257).
	ErrAgentUpdateRunning = errors.New("an agent update of this runner is still running")
)

// MaxAgentUpdates bounds one bulk update.
const MaxAgentUpdates = 100

// AgentUpdateResult is the last self-update a runner reported (validated by the gateway): updated, rolled_back or
// failed.
type AgentUpdateResult struct {
	RequestID string
	Version   string
	From      string
	Status    string
	Error     string
	At        time.Time
}

// AgentUpdateRequest is an agent update the Control Plane asked a runner for (KIN-259). Status is the latest outcome
// the runner reported for it, FinishedAt when the first arrived (unset: no outcome yet).
type AgentUpdateRequest struct {
	RequestID, RunnerID, From, To string
	RequestedAt                   time.Time
	Status                        string
	FinishedAt                    *time.Time
}

// AgentUpdateWindow is how long a request without an outcome blocks the next one for the runner (KIN-257): the
// update unit's TimeoutStartSec, so a runner that never reports is free again once its updater surely ended.
const AgentUpdateWindow = 45 * time.Minute

// Integrity flags of a reported self-update outcome (KIN-259). The runner's own user can write the files the outcome
// comes from, so the Control Plane checks it against what it asked for and audits a mismatch instead of trusting it.
const (
	UpdateUnsolicited          = "unsolicited"            // no such request for this runner
	UpdateTargetMismatch       = "target_mismatch"        // another version than the one asked for
	UpdateAgentVersionMismatch = "agent_version_mismatch" // "updated", but the runner reports another agent version
)

// Integrity checks an outcome against the request it names (nil: never issued) and the agent version the runner
// reported with it; "" when it is consistent.
func (r *AgentUpdateResult) Integrity(req *AgentUpdateRequest, agentVersion string) string {
	switch {
	case req == nil:
		return UpdateUnsolicited
	case r.Version != req.To:
		return UpdateTargetMismatch
	case r.Status == "updated" && agentVersion != r.Version:
		return UpdateAgentVersionMismatch
	}
	return ""
}

// Same reports whether two results are the same outcome of the same request (audited once).
func (r *AgentUpdateResult) Same(o *AgentUpdateResult) bool {
	return r != nil && o != nil && r.RequestID == o.RequestID && r.Status == o.Status
}
