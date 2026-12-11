package domain

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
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
