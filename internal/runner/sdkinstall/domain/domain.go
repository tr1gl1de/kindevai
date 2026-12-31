// Package domain says which SDKs the runner installs by itself, from where, which versions and where to (KB
// KIN-A-15, KIN-A-18). A step that needs go, node or npm no longer waits for the machine's owner: the runner unpacks
// the official build into its own data directory, without root and without touching the system.
//
// Everything that decides what runs on the machine is fixed here: the closed list of SDKs, their official hosts, the
// names of the files, the allowed range of versions and the bounds of an archive. A checkout (untrusted) only picks
// a version inside that range (version.go); it cannot name a URL, a file, a command or a path.
package domain

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// The SDKs the runner installs. Node brings npm and npx.
const (
	SDKGo   = "go"
	SDKNode = "node"
)

// SDKs lists them, sorted.
func SDKs() []string { return []string{SDKGo, SDKNode} }

// SDKOfTool is the SDK that provides a probed tool (a step's capability), when the runner installs one.
func SDKOfTool(tool string) (string, bool) {
	switch tool {
	case "go":
		return SDKGo, true
	case "node", "npm":
		return SDKNode, true
	}
	return "", false
}

// Why an install failed: fixed codes for the Control Plane and the panel, the same values as the wire's SDK install
// codes. The first three exist only for SDKs; the others are the AI CLI installer's.
const (
	ErrDisabled = "disabled" // the install is off: the operator's flag, root, or the project's setting
	ErrVersion  = "version"  // the version the checkout asks for is outside the allowed range or not published
	ErrSource   = "source"   // the download left the pinned official hosts (another host, a redirect, http)

	ErrPlatform       = protocol.InstallErrPlatform
	ErrNetworkProfile = protocol.InstallErrNetworkProfile
	ErrProxy          = protocol.InstallErrProxy
	ErrDownload       = protocol.InstallErrDownload
	ErrVerification   = protocol.InstallErrVerification
	ErrPackage        = protocol.InstallErrPackage
	ErrNoSpace        = protocol.InstallErrNoSpace
	ErrDirectory      = protocol.InstallErrDirectory
	ErrDoesNotRun     = protocol.InstallErrDoesNotRun
	ErrInterrupted    = protocol.InstallErrInterrupted
	ErrTimeout        = protocol.InstallErrTimeout
	ErrInternal       = protocol.InstallErrInternal
)

// Codes lists every code.
func Codes() []string {
	return []string{ErrDisabled, ErrPlatform, ErrVersion, ErrSource, ErrNetworkProfile, ErrProxy, ErrDownload,
		ErrVerification, ErrPackage, ErrNoSpace, ErrDirectory, ErrDoesNotRun, ErrInterrupted, ErrTimeout, ErrInternal}
}

// Error is a failed install: a fixed code for the panel and the details for the runner's log only.
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string { return e.Code + ": " + e.Err.Error() }

// Unwrap returns the details.
func (e *Error) Unwrap() error { return e.Err }

// Fail is an *Error with details in the form of fmt.Errorf.
func Fail(code, format string, args ...any) error {
	return &Error{Code: code, Err: fmt.Errorf(format, args...)}
}

// CodeOf is the code of err: ErrInternal for an error without one.
func CodeOf(err error) string {
	if e, ok := errors.AsType[*Error](err); ok && slices.Contains(Codes(), e.Code) {
		return e.Code
	}
	return ErrInternal
}

// Bounds of an install. In December 2026 Go's archive is 72 MB and unpacks to 233 MB in 17 000 entries, Node's is
// 64 MB and 217 MB in 5 800.
const (
	MaxArchive  = 400 << 20
	MaxUnpacked = 1 << 30
	MaxFiles    = 60000
	MinFree     = 1 << 30 // free space needed before an install starts
	// Timeout bounds one install.
	Timeout = 20 * time.Minute
)

// Retention of installed versions (Stale): the Keep most recently used versions of an SDK always stay, an older one
// goes once nothing has used it for MinIdle. An attempt that runs with a version holds it whatever its age.
const (
	Keep    = 3
	MinIdle = 24 * time.Hour
)

// RefreshAfter is how long an installed version answers a request without a fixed version before the official index
// is asked for a newer one, and how long it goes on answering after the index had none.
const RefreshAfter = 30 * 24 * time.Hour

// DirName is the SDK directory below the runner's data directory: the runner's own, apart from every place a person,
// a package manager or a version manager uses.
const DirName = "sdks"

// Dir is the SDK directory of the data directory dataDir.
func Dir(dataDir string) string { return filepath.Join(dataDir, DirName) }

// Platform is the machine an install is for. Musl: a Linux whose C library is musl (Alpine).
type Platform struct {
	OS, Arch string
	Musl     bool
}

// Spec is one SDK of the closed list.
type Spec struct {
	SDK string
	// Source is the official host as the journal and the panel name it; Hosts are all the hosts a download may talk
	// to (the index, the files and where the official site redirects its files to), over https only.
	Source string
	Hosts  []string
	// Min and Max bound the versions a checkout may pick: Min ≤ version < Max. Below Min the official builds have
	// another layout or are long out of support; Max is the next major this code knows nothing about.
	Min, Max protocol.Version
	// Tools are the probed tools (a step's capabilities) the SDK provides, each a command in bin/ of a release.
	Tools []string
}

var specs = map[string]Spec{
	SDKGo: {SDK: SDKGo, Source: "go.dev", Hosts: []string{"go.dev", "dl.google.com"},
		Min: protocol.Version{Major: 1, Minor: 21}, Max: protocol.Version{Major: 2}, Tools: []string{"go"}},
	SDKNode: {SDK: SDKNode, Source: "nodejs.org", Hosts: []string{"nodejs.org"},
		Min: protocol.Version{Major: 20}, Max: protocol.Version{Major: 40}, Tools: []string{"node", "npm"}},
}

// SpecOf returns the SDK's spec.
func SpecOf(sdk string) (Spec, bool) {
	s, ok := specs[sdk]
	return s, ok
}

// Allows reports that v is inside the spec's range.
func (s Spec) Allows(v protocol.Version) bool { return v.Compare(s.Min) >= 0 && v.Compare(s.Max) < 0 }

// Release is one version of an SDK for one platform. Every name of it is computed here, never read from an index.
type Release struct {
	SDK      string
	Version  protocol.Version
	Platform Platform
}

// Release is version v of the spec's SDK for pf: Linux (WSL2 included) and macOS on x64 and arm64, inside the range.
func (s Spec) Release(pf Platform, v protocol.Version) (Release, error) {
	if err := s.Supports(pf); err != nil {
		return Release{}, err
	}
	if !s.Allows(v) {
		return Release{}, Fail(ErrVersion, "%s %s is outside the allowed range %s ≤ v < %s", s.SDK, v, s.Min, s.Max)
	}
	return Release{SDK: s.SDK, Version: v, Platform: pf}, nil
}

// Supports says whether the SDK has an official build for pf. For musl (Alpine) nodejs.org/dist has Node on x64
// only, and only from 22.23.3, 24.20 and 26.8 on (August 2026): an older version there is not published for the
// machine, which is the code "version" (adapters/official's tests read this off the real SHASUMS256.txt).
func (s Spec) Supports(pf Platform) error {
	if _, ok := specs[s.SDK]; !ok {
		return Fail(ErrPlatform, "%q is not an SDK this runner installs", s.SDK)
	}
	if (pf.OS != "linux" && pf.OS != "darwin") || (pf.Arch != "amd64" && pf.Arch != "arm64") {
		return Fail(ErrPlatform, "no %s build for %s/%s", s.SDK, pf.OS, pf.Arch)
	}
	if s.SDK == SDKNode && pf.Musl && pf.Arch != "amd64" {
		return Fail(ErrPlatform, "no %s build for musl on %s", s.SDK, pf.Arch)
	}
	return nil
}

// nodePlatform is the platform's name in Node's file names.
func (r Release) nodePlatform() string {
	cpu := map[string]string{"amd64": "x64", "arm64": "arm64"}[r.Platform.Arch]
	p := r.Platform.OS + "-" + cpu
	if r.Platform.OS == "linux" && r.Platform.Musl {
		p += "-musl"
	}
	return p
}

// IndexKey is the name of the build in the files list of Node's index ("" for Go, whose index lists file names).
func (r Release) IndexKey() string {
	if r.SDK != SDKNode {
		return ""
	}
	cpu := map[string]string{"amd64": "x64", "arm64": "arm64"}[r.Platform.Arch]
	if r.Platform.OS == "darwin" {
		return "osx-" + cpu + "-tar"
	}
	return r.nodePlatform()
}

// Top is the one directory the archive holds everything in.
func (r Release) Top() string {
	if r.SDK == SDKNode {
		return "node-v" + r.Version.String() + "-" + r.nodePlatform()
	}
	return "go"
}

// File is the archive's name at the official source.
func (r Release) File() string {
	if r.SDK == SDKNode {
		return r.Top() + ".tar.gz"
	}
	return "go" + r.Version.String() + "." + r.Platform.OS + "-" + r.Platform.Arch + ".tar.gz"
}

// Tag is the version as the SDK's sources and its own --version name it: go1.27.5, v26.15.1.
func (r Release) Tag() string {
	if r.SDK == SDKNode {
		return "v" + r.Version.String()
	}
	return "go" + r.Version.String()
}

// Rel is where, below the SDK directory, the release is unpacked.
func (r Release) Rel() string { return filepath.Join(r.SDK, r.Version.String()) }

// BinRel is the directory of the release's commands below the SDK directory: what goes on a session's PATH.
func (r Release) BinRel() string { return filepath.Join(r.Rel(), "bin") }

// Entry is the command that proves the release starts, slash-separated below the release; VersionArgs make it print
// Tag.
func (r Release) Entry() string {
	if r.SDK == SDKNode {
		return "bin/node"
	}
	return "bin/go"
}

// VersionArgs are Entry's arguments.
func (r Release) VersionArgs() []string {
	if r.SDK == SDKNode {
		return []string{"--version"}
	}
	return []string{"version"}
}

// Links are the only symbolic links an archive may hold, by name below the release, with their targets. Go's
// archive has none; Node's commands written in JavaScript are links into its own lib/. Any other link, and every
// hard link, makes the archive unacceptable.
func (r Release) Links() map[string]string {
	if r.SDK != SDKNode {
		return nil
	}
	return map[string]string{
		"bin/npm":      "../lib/node_modules/npm/bin/npm-cli.js",
		"bin/npx":      "../lib/node_modules/npm/bin/npx-cli.js",
		"bin/corepack": "../lib/node_modules/corepack/dist/corepack.js", // up to Node 24
	}
}

// Installed is a release in the SDK directory and what is known about its install.
type Installed struct {
	Release Release
	// SHA256 is the verified checksum of the archive it was unpacked from, hex.
	SHA256 string
	// Stable: the index offered it as a version to install when nothing asks for another one (Published.Stable)
	// at the time of the install. Only such a version answers a request without a fixed version by itself.
	Stable      bool
	InstalledAt time.Time
	UsedAt      time.Time
	// CheckedAt is when the official index was last asked whether a newer version answers what this one answers
	// (zero: not since it was installed).
	CheckedAt time.Time
}

// Fresh reports that the release answers a request without a fixed version at now without asking the index: it
// was installed, or the index was asked, less than RefreshAfter ago.
func (in Installed) Fresh(now time.Time) bool {
	last := in.InstalledAt
	if in.CheckedAt.After(last) {
		last = in.CheckedAt
	}
	return now.Sub(last) < RefreshAfter
}

// Stale are the versions of one SDK to remove at now: all but the Keep most recently used, unless an attempt runs
// with one (held) or something used it within MinIdle.
func Stale(installed []Installed, held func(Release) bool, now time.Time) []Release {
	byUse := slices.Clone(installed)
	slices.SortStableFunc(byUse, func(a, b Installed) int {
		if c := b.UsedAt.Compare(a.UsedAt); c != 0 {
			return c
		}
		return b.Release.Version.Compare(a.Release.Version)
	})
	var out []Release
	for i, in := range byUse {
		if i < Keep || held(in.Release) || now.Sub(in.UsedAt) < MinIdle {
			continue
		}
		out = append(out, in.Release)
	}
	return out
}

// Entry is one line of the install journal: what the runner installed or reused, which version, from where, with
// which checksum and for which task.
type Entry struct {
	At      time.Time `json:"at"`
	SDK     string    `json:"sdk"`
	Tools   []string  `json:"tools"`
	Version string    `json:"version"`
	Source  string    `json:"source"`
	File    string    `json:"file"`
	SHA256  string    `json:"sha256"`
	Task    string    `json:"task"`
	Reused  bool      `json:"reused,omitempty"`
}
