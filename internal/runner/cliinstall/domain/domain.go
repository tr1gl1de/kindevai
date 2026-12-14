// Package domain says which AI CLIs the runner can install, from where and where to (KIN-290, KB KIN-A-18). The
// Control Plane names a CLI; everything else is fixed here: the vendor's official npm package with the native binary
// for this machine. Neither npm nor Node.js takes part and no script of a package is ever run.
package domain

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Bounds of an install. In December 2026 a package is up to 190 MB and unpacks to 420 MB.
const (
	MaxArchive  = 400 << 20
	MaxUnpacked = 1 << 30
	MaxFiles    = 5000
	MinFree     = 1 << 30 // free space needed before an install starts
	// Timeout bounds a whole install; the Control Plane waits a little longer (runners domain CLIInstallWindow).
	Timeout = 25 * time.Minute
)

// DirName is the install directory below the CLIs' HOME: the runner's own, apart from every place a person or a
// vendor's installer uses.
const DirName = ".local/share/kindevai-clis"

// Dir is the install directory for the CLIs' HOME home.
func Dir(home string) string { return filepath.Join(home, filepath.FromSlash(DirName)) }

// Error is a failed install: a fixed code for the panel (protocol.InstallErr…) and the details for the runner's log.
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

// CodeOf is the code of err.
func CodeOf(err error) string {
	if e, ok := errors.AsType[*Error](err); ok {
		return e.Code
	}
	return protocol.InstallErrInternal
}

// Platform is a machine an install is for. Musl: a Linux whose C library is musl (Alpine).
type Platform struct {
	OS, Arch string
	Musl     bool
}

// Spec is one CLI of the fixed list.
type Spec struct {
	CLI  string
	Main string // the npm package people install; its dist-tag Tag names the release
	Tag  string
	// Min is the oldest release accepted. Tags are not signed, only releases are: whoever can answer for the registry
	// could name an older genuine release, but none before Min. Raise it now and then.
	Min protocol.Version
}

// Specs: Claude Code from its stable channel (about a week behind, without releases with major regressions), Codex
// from its only stable tag.
var specs = map[string]Spec{
	protocol.CLIClaude: {CLI: protocol.CLIClaude, Main: "@anthropic-ai/claude-code", Tag: "stable", Min: protocol.Version{Major: 2, Minor: 1, Patch: 300}},
	protocol.CLICodex:  {CLI: protocol.CLICodex, Main: "@openai/codex", Tag: "latest", Min: protocol.Version{Minor: 170}},
}

// SpecOf returns the CLI's spec.
func SpecOf(cli string) (Spec, bool) {
	s, ok := specs[cli]
	return s, ok
}

// Package is the npm package of one release for one platform.
type Package struct {
	CLI     string
	Release protocol.Version
	Name    string // npm name
	Version string // npm version
	Entry   string // the CLI's binary inside the package, slash-separated
}

// File is the package's tarball name in the registry.
func (p Package) File() string { return path.Base(p.Name) + "-" + p.Version + ".tgz" }

// Rel is where, below the install directory, the package is unpacked: as npm would place it, so that the strict
// sandbox shows a task the whole package and nothing next to it.
func (p Package) Rel() string {
	return filepath.Join(p.CLI, p.Release.String(), "node_modules", filepath.FromSlash(p.Name))
}

// codexTargets are the directories of Codex's binaries by npm platform.
var codexTargets = map[string]string{
	"linux-x64": "x86_64-unknown-linux-musl", "linux-arm64": "aarch64-unknown-linux-musl", // static: any libc
	"darwin-x64": "x86_64-apple-darwin", "darwin-arm64": "aarch64-apple-darwin",
}

// Package is the spec's package of release v for pf: Linux (WSL2 included) and macOS on x64 and arm64.
func (s Spec) Package(pf Platform, v protocol.Version) (Package, error) {
	cpu := map[string]string{"amd64": "x64", "arm64": "arm64"}[pf.Arch]
	target, ok := codexTargets[pf.OS+"-"+cpu]
	if !ok {
		return Package{}, Fail(protocol.InstallErrPlatform, "no %s build for %s/%s", s.CLI, pf.OS, pf.Arch)
	}
	plat := pf.OS + "-" + cpu
	p := Package{CLI: s.CLI, Release: v}
	switch s.CLI {
	case protocol.CLIClaude:
		p.Name, p.Version, p.Entry = s.Main+"-"+plat, v.String(), "claude"
		if pf.OS == "linux" && pf.Musl {
			p.Name += "-musl"
		}
	case protocol.CLICodex:
		p.Name, p.Version, p.Entry = s.Main, v.String()+"-"+plat, "vendor/"+target+"/bin/codex"
	default:
		return Package{}, Fail(protocol.InstallErrPlatform, "unknown CLI %q", s.CLI)
	}
	return p, nil
}
