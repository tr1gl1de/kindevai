// Package domain holds the rules of the runner's self-update (KIN-232, KB KIN-A-18): which release it may install,
// the asset name it derives itself, the checksum it must match and the files the daemon and the updater share.
// Pure Go, no I/O.
package domain

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// ReleaseBase is the only place releases are downloaded from: the GitHub releases of the runner's own repository.
// Nothing the Control Plane sends can change it.
const ReleaseBase = "https://github.com/tr1gl1de/kindevai/releases/download/"

// Files and units the daemon and the updater share.
const (
	// UpdateUnit is the oneshot unit that runs `ai-runner self-update`; the daemon may only start it.
	UpdateUnit = "kindevai-runner-update.service"
	// RunnerUnit is the daemon's own unit, restarted by the updater.
	RunnerUnit = "kindevai-runner"
	// RequestFile (data dir) is the update the daemon asks for; StatusFile (data dir) the daemon's version and its
	// last authorization; ResultFile (the updater's state dir) the outcome the daemon reports. PendingFile (the
	// updater's state dir, KIN-259) marks a swapped binary whose new agent is not confirmed yet: an updater that is
	// killed while it waits (a reboot, the OOM killer) leaves it, and the next run finishes the update from it.
	RequestFile = "update-request.json"
	StatusFile  = "agent-status.json"
	ResultFile  = "update-result.json"
	PendingFile = "update-pending.json"
)

// Bounds of what the updater reads and downloads.
const (
	MaxStateFile = 4 << 10   // request, status, result
	MaxSums      = 64 << 10  // SHA256SUMS
	MaxArchive   = 200 << 20 // the runner archive
	MaxBinary    = 200 << 20 // ai-runner inside it
)

// Time bounds of one update (KIN-259). DefaultTimeout is how long the new agent has to connect before the previous
// binary is restored; --timeout stays within [MinTimeout, MaxTimeout]. InstallTimeout bounds the download, check and
// swap. Together with a recovery wait and the restarts they fit in the update units' TimeoutStartSec (45 min), so
// systemd never kills an updater that is waiting for the new agent. Cooldown is the least time between two attempts:
// the runner's user can write a request and start the unit itself, so it bounds how often that downloads a release.
const (
	DefaultTimeout = 120 * time.Second
	MinTimeout     = 10 * time.Second
	MaxTimeout     = 10 * time.Minute
	InstallTimeout = 15 * time.Minute
	Cooldown       = time.Minute
)

// ErrTooSoon: an update was attempted less than Cooldown after the previous one.
var ErrTooSoon = errors.New("the previous agent update ended less than a minute ago; try again later")

// CheckTimeout validates --timeout.
func CheckTimeout(d time.Duration) error {
	if d < MinTimeout || d > MaxTimeout {
		return fmt.Errorf("--timeout must be between %s and %s", MinTimeout, MaxTimeout)
	}
	return nil
}

// Errors of the self-update rules.
var (
	ErrChecksum  = errors.New("release checksum")
	ErrNotNewer  = errors.New("the requested version is not newer than the installed agent")
	ErrDevBuild  = errors.New("a development build of the agent is never updated remotely")
	ErrPlatform  = errors.New("no release asset for this platform")
	ErrStateFile = errors.New("invalid self-update state file")
	ErrMode      = errors.New("--self-update must be system or user")
)

// Mode is how the runner is installed: a system service (the updater runs as root) or a user service.
type Mode string

const (
	ModeOff    Mode = ""
	ModeSystem Mode = "system"
	ModeUser   Mode = "user"
)

// ParseMode parses --self-update.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case ModeOff, ModeSystem, ModeUser:
		return m, nil
	}
	return ModeOff, ErrMode
}

var (
	goosOK   = map[string]bool{"linux": true, "darwin": true}
	goarchOK = map[string]bool{"amd64": true, "arm64": true}
)

// AssetName is the runner archive of release v for the platform, as the release workflow names it.
func AssetName(v protocol.Version, goos, goarch string) (string, error) {
	if !goosOK[goos] || !goarchOK[goarch] {
		return "", fmt.Errorf("%w: %s/%s", ErrPlatform, goos, goarch)
	}
	return "kindevai-runner_" + v.String() + "_" + goos + "_" + goarch + ".tar.gz", nil
}

// ReleaseFileURL is the download URL of a file of release v under base (ReleaseBase in production).
func ReleaseFileURL(base string, v protocol.Version, name string) string {
	return strings.TrimSuffix(base, "/") + "/v" + v.String() + "/" + name
}

// ChecksumFor finds the SHA-256 of name in a SHA256SUMS file ("<hex>  <name>" or "<hex> *<name>"); it must be
// listed exactly once.
func ChecksumFor(sums []byte, name string) ([32]byte, error) {
	var out [32]byte
	found := 0
	for line := range strings.SplitSeq(string(sums), "\n") {
		sum, file, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		file = strings.TrimPrefix(strings.TrimSpace(file), "*")
		if file != name {
			continue
		}
		found++
		b, err := hex.DecodeString(sum)
		if err != nil || len(b) != len(out) {
			return out, fmt.Errorf("%w: malformed entry for %s", ErrChecksum, name)
		}
		copy(out[:], b)
	}
	switch found {
	case 0:
		return out, fmt.Errorf("%w: %s is not listed in SHA256SUMS", ErrChecksum, name)
	case 1:
		return out, nil
	}
	return out, fmt.Errorf("%w: %s is listed more than once", ErrChecksum, name)
}

// strict decodes exactly one JSON object without unknown fields.
func strict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%w: %w", ErrStateFile, err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data", ErrStateFile)
	}
	return nil
}

// ParseRequest parses the daemon's update request strictly and validates it.
func ParseRequest(b []byte) (protocol.AgentUpdate, error) {
	var r protocol.AgentUpdate
	if err := strict(b, &r); err != nil {
		return protocol.AgentUpdate{}, err
	}
	if err := r.Validate(); err != nil {
		return protocol.AgentUpdate{}, fmt.Errorf("%w: %w", ErrStateFile, err)
	}
	return r, nil
}

// EncodeRequest is the request file's content.
func EncodeRequest(r protocol.AgentUpdate) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// CheckTarget refuses a target that is not newer than the installed agent's own version, and any update of a
// development build (its version cannot be compared).
func CheckTarget(own string, target protocol.Version) error {
	cur, ok := protocol.ParseVersion(own)
	if !ok {
		return ErrDevBuild
	}
	if target.Compare(cur) <= 0 {
		return fmt.Errorf("%w (%s, installed %s)", ErrNotNewer, target, cur)
	}
	return nil
}

// VersionOutputMatches checks the output of `<binary> version`: "ai-runner <version> <os>/<arch>".
func VersionOutputMatches(out []byte, want protocol.Version) bool {
	f := strings.Fields(string(out))
	return len(f) >= 2 && f[0] == "ai-runner" && f[1] == want.String()
}

// AgentStatus is what the daemon writes after every authorization: its version and when the Control Plane
// authorized it. The updater waits for the new version's authorization.
type AgentStatus struct {
	Version      string
	AuthorizedAt time.Time
}

type statusJSON struct {
	Version      string `json:"version"`
	AuthorizedAt string `json:"authorizedAt"`
}

// EncodeStatus is the status file's content.
func EncodeStatus(s AgentStatus) ([]byte, error) {
	return json.Marshal(statusJSON{Version: s.Version, AuthorizedAt: s.AuthorizedAt.UTC().Format(time.RFC3339Nano)})
}

// ParseStatus parses the status file strictly.
func ParseStatus(b []byte) (AgentStatus, error) {
	var j statusJSON
	if err := strict(b, &j); err != nil {
		return AgentStatus{}, err
	}
	at, err := time.Parse(time.RFC3339Nano, j.AuthorizedAt)
	if err != nil || len(j.Version) > 64 {
		return AgentStatus{}, fmt.Errorf("%w: status", ErrStateFile)
	}
	return AgentStatus{Version: j.Version, AuthorizedAt: at}, nil
}

// Confirms reports whether the status shows version v authorized after since (the restart).
func (s AgentStatus) Confirms(v protocol.Version, since time.Time) bool {
	return s.Version == v.String() && !s.AuthorizedAt.Before(since)
}

// EncodeResult is the result file's content.
func EncodeResult(r protocol.AgentUpdateResult) ([]byte, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// ParseResult parses the result file strictly and validates it.
func ParseResult(b []byte) (protocol.AgentUpdateResult, error) {
	var r protocol.AgentUpdateResult
	if err := strict(b, &r); err != nil {
		return protocol.AgentUpdateResult{}, err
	}
	if err := r.Validate(); err != nil {
		return protocol.AgentUpdateResult{}, fmt.Errorf("%w: %w", ErrStateFile, err)
	}
	return r, nil
}
