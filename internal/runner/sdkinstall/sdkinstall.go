//go:build unix

// Package sdkinstall puts the runner's SDK installer together (KB KIN-A-15, KIN-A-18): the official sources reached
// through the runner's network profile, the SDK directory and the install journal below the data directory, and
// the version files of an attempt's checkout. The runner's wiring makes one Installer and asks it, before an AI CLI
// starts, for every SDK the step's capabilities name:
//
//	use, err := installer.Ensure(ctx, app.Request{SDK: "go", Task: id, Dir: worktree, Forbidden: !assign.SDKInstallAllowed()}, progress)
//	// err: domain.CodeOf(err) is the fixed code of the failed attempt; otherwise put use.BinDir on the session's
//	// PATH, report use.Installed, and call use.Done() when the attempt ended.
//
// Installer.Installable feeds the capabilities (Tool.Installable) and Installer.Tools the tools already installed
// (origin "installed"). A release in the directory is read-only, directories included: show it to a sandbox
// read-only, and delete it with Dir.Destroy or Dir.Remove (and the purge it returns), not os.RemoveAll.
package sdkinstall

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/checkout"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/journal"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/official"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/sdkdir"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/app"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// JournalName is the install journal's file in the data directory.
const JournalName = "sdk-installs.jsonl"

// Why a runner installs nothing (app.Installer.Off).
const (
	OffByOperator = "installing SDKs is turned off on this runner (--sdk-install=off)"
	OffAsRoot     = "the runner runs as root and installs no SDK"
)

// Config is what the runner knows.
type Config struct {
	// DataDir is the runner's data directory: SDKs go to its sdks/, the journal next to it.
	DataDir string
	// Enabled is the operator's switch (ai-runner run --sdk-install); as root nothing is installed either way.
	Enabled bool
	// Profile is the runner's default network profile as it is now; downloads go out through its proxy.
	Profile func() (protocol.NetworkProfile, error)
	// Platform is the machine: runtime.GOOS, runtime.GOARCH and whether its C library is musl.
	Platform domain.Platform
	Logger   *slog.Logger
	// Now is the clock; nil: time.Now.
	Now func() time.Time

	// source replaces the official sources, euid the user and free the free space, in tests.
	source func(protocol.NetworkProfile) (app.Source, error)
	euid   func() int
	free   func(dir string) (uint64, error)
}

// Dir is the SDK directory of the data directory.
func Dir(dataDir string) sdkdir.Dir { return sdkdir.Dir{Root: domain.Dir(dataDir)} }

// New is the runner's installer.
func New(cfg Config) *app.Installer {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.euid == nil {
		cfg.euid = os.Geteuid
	}
	if cfg.source == nil {
		cfg.source = func(p protocol.NetworkProfile) (app.Source, error) { return official.ForProfile(p) }
	}
	off := ""
	switch {
	case cfg.euid() == 0:
		off = OffAsRoot
	case !cfg.Enabled:
		off = OffByOperator
	}
	return &app.Installer{
		Source: func() (app.Source, error) {
			p, err := cfg.Profile()
			if err != nil {
				return nil, domain.Fail(domain.ErrNetworkProfile, "%w", err)
			}
			return cfg.source(p)
		},
		Store:    store{sdkdir.Dir{Root: domain.Dir(cfg.DataDir), Free: cfg.free}},
		Checkout: checkout.Read,
		Journal:  &journal.File{Path: filepath.Join(cfg.DataDir, JournalName)},
		Platform: cfg.Platform,
		Off:      off,
		Logger:   cfg.Logger,
		Now:      cfg.Now,
	}
}

// store is the SDK directory as the installer uses it.
type store struct{ sdkdir.Dir }

func (s store) Begin(ctx context.Context, rel domain.Release) (app.Staging, error) {
	st, err := s.Dir.Begin(ctx, rel)
	if err != nil {
		return nil, err
	}
	return st, nil
}
