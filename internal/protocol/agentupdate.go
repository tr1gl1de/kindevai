package protocol

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Updating a runner's agent from the panel (KIN-232, KB KIN-A-18). The Control Plane sends agent.update only to a
// runner that advertised it (ai-runner run --self-update) and only with its own release version: never a URL, a
// checksum or an asset name. The runner derives the asset name itself, downloads it from the fixed GitHub release
// of its repository, verifies the SHA-256 against the release's SHA256SUMS, replaces its binary atomically and
// restarts; if the new agent does not connect in time, the previous binary is restored. The outcome is reported in
// Capabilities.Update on the next connect.
const CommandAgentUpdate = "agent.update" // body: AgentUpdate

// Self-update outcomes (AgentUpdateResult.Status).
const (
	UpdateUpdated    = "updated"     // the new agent connected
	UpdateRolledBack = "rolled_back" // the new agent did not connect in time; the previous binary runs again
	UpdateFailed     = "failed"      // nothing was replaced (download, checksum, refused version, ...)
)

// MaxUpdateError bounds AgentUpdateResult.Error (bytes).
const MaxUpdateError = 256

// AgentUpdate is the body of agent.update: update to Version (X.Y.Z, the Control Plane's own release).
type AgentUpdate struct {
	RequestID string `json:"requestId"`
	Version   string `json:"version"`
}

// Validate checks the request id and the strict release version.
func (u AgentUpdate) Validate() error {
	if err := checkUpdateID(u.RequestID); err != nil {
		return err
	}
	if _, ok := ParseVersion(u.Version); !ok {
		return fmt.Errorf("%w: version", ErrChannelField)
	}
	return nil
}

// AgentUpdateResult is the last self-update the runner found (Capabilities.Update): the request it answers, the
// target and previous version, the outcome, a short error and when it ended (RFC 3339).
type AgentUpdateResult struct {
	RequestID string `json:"requestId"`
	Version   string `json:"version"`
	From      string `json:"from,omitempty"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	At        string `json:"at"`
}

// Validate checks every field: the Control Plane stores and audits what passes.
func (r AgentUpdateResult) Validate() error {
	if err := checkUpdateID(r.RequestID); err != nil {
		return err
	}
	if _, ok := ParseVersion(r.Version); !ok {
		return fmt.Errorf("%w: update version", ErrChannelField)
	}
	if !printableText(r.From, 64) {
		return fmt.Errorf("%w: update from", ErrChannelField)
	}
	switch r.Status {
	case UpdateUpdated, UpdateRolledBack, UpdateFailed:
	default:
		return fmt.Errorf("%w: update status", ErrChannelField)
	}
	if !printableText(r.Error, MaxUpdateError) {
		return fmt.Errorf("%w: update error", ErrChannelField)
	}
	if _, err := time.Parse(time.RFC3339, r.At); err != nil {
		return fmt.Errorf("%w: update time", ErrChannelField)
	}
	return nil
}

// SanitizeUpdateError makes an error message fit AgentUpdateResult.Error: valid UTF-8, control characters replaced,
// at most MaxUpdateError bytes.
func SanitizeUpdateError(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	s = strings.TrimSpace(s)
	for len(s) > MaxUpdateError {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

func checkUpdateID(id string) error {
	if !updateIDRE.MatchString(id) {
		return fmt.Errorf("%w: requestId", ErrChannelField)
	}
	return nil
}

var updateIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func printableText(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Version is a stable release X.Y.Z of the agent (no "v", no pre-release, no build metadata).
type Version struct{ Major, Minor, Patch int }

var versionRE = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

// ParseVersion parses a strict release version; dev builds ("dev", "dev-abc1234") are not releases.
func ParseVersion(s string) (Version, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	n := func(s string) int { x, _ := strconv.Atoi(s); return x }
	return Version{n(m[1]), n(m[2]), n(m[3])}, true
}

// Compare orders versions numerically.
func (v Version) Compare(o Version) int {
	return cmp.Or(cmp.Compare(v.Major, o.Major), cmp.Compare(v.Minor, o.Minor), cmp.Compare(v.Patch, o.Patch))
}

func (v Version) String() string {
	return strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
}
