package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/binary"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/release"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/statefiles"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/adapters/systemctl"
	selfupdate "github.com/tr1gl1de/kindevai/internal/runner/selfupdate/app"
	"github.com/tr1gl1de/kindevai/internal/runner/selfupdate/domain"
)

// Self-update from the panel (KIN-232, KB KIN-A-18). `ai-runner run --self-update=system|user` advertises
// agent.update; the command makes the daemon write its request and start kindevai-runner-update.service, which runs
// `ai-runner self-update` (as root for a system install) to download, verify, swap, restart and, if the new agent
// does not connect in time, roll back.

const (
	selfUpdateEnv     = "KINDEV_RUNNER_SELF_UPDATE"
	updateStateDirEnv = "KINDEV_RUNNER_UPDATE_STATE_DIR"
	systemUpdateState = "/var/lib/kindevai-runner-update"
)

// defaultUpdateStateDir is the update unit's StateDirectory for the mode: /var/lib for a system unit,
// $XDG_STATE_HOME (else ~/.local/state) for a user unit.
func defaultUpdateStateDir(mode domain.Mode, home, xdgState string) string {
	switch mode {
	case domain.ModeSystem:
		return systemUpdateState
	case domain.ModeUser:
		if xdgState == "" {
			xdgState = filepath.Join(home, ".local", "state")
		}
		return filepath.Join(xdgState, "kindevai-runner-update")
	}
	return ""
}

// oldUpdateStateDir is where systemd before 254 (Debian 12, Ubuntu 22.04) has a user unit's StateDirectory (KIN-344); the
// daemon looks there too. A system unit's has always been /var/lib.
func oldUpdateStateDir(mode domain.Mode, home, xdgConfig string) string {
	if mode != domain.ModeUser {
		return ""
	}
	if xdgConfig == "" {
		xdgConfig = filepath.Join(home, ".config")
	}
	return filepath.Join(xdgConfig, "kindevai-runner-update")
}

// checkSelfUpdateMode validates --self-update: system or user, on Linux (systemd) only; empty: off.
func checkSelfUpdateMode(modeFlag, goos string) error {
	mode, err := domain.ParseMode(modeFlag)
	if err != nil {
		return err
	}
	if mode != domain.ModeOff && goos != "linux" {
		return fmt.Errorf("--self-update needs systemd (Linux); on %s update with install.sh", goos)
	}
	return nil
}

// selfUpdateAgent returns the daemon's self-update handler, or nil when --self-update is off.
func selfUpdateAgent(modeFlag, stateDir, dataDir, goos string, logger *slog.Logger) (*selfupdate.Agent, error) {
	if err := checkSelfUpdateMode(modeFlag, goos); err != nil {
		return nil, err
	}
	mode, _ := domain.ParseMode(modeFlag)
	if mode == domain.ModeOff {
		return nil, nil
	}
	files := statefiles.Files{DataDir: dataDir, StateDir: stateDir}
	if stateDir == "" {
		home, _ := os.UserHomeDir()
		files.StateDir = defaultUpdateStateDir(mode, home, os.Getenv("XDG_STATE_HOME"))
		files.OldStateDir = oldUpdateStateDir(mode, home, os.Getenv("XDG_CONFIG_HOME"))
	}
	return &selfupdate.Agent{Version: version, Files: files,
		Units: systemctl.Systemctl{User: mode == domain.ModeUser}, Logger: logger}, nil
}

// withSelfUpdate lets the agent take agent.update before the next handler.
func withSelfUpdate(a *selfupdate.Agent, next app.CommandFunc) app.CommandFunc {
	if a == nil {
		return next
	}
	return func(ctx context.Context, c protocol.Command) error {
		if err := a.Command(ctx, c); !errors.Is(err, selfupdate.ErrNotUpdateCommand) {
			return err
		}
		return next(ctx, c)
	}
}

// selfUpdateLink records every authorization, so the updater sees the new agent connect.
type selfUpdateLink struct{ a *selfupdate.Agent }

var _ app.LinkHandler = selfUpdateLink{}

func (l selfUpdateLink) Serve(context.Context, app.Conn) error { l.a.Authorized(); return nil }

func (selfUpdateLink) Handle(context.Context, app.Conn, protocol.Envelope) (bool, error) {
	return false, nil
}

// selfUpdateCmd is `ai-runner self-update`, run by kindevai-runner-update.service.
func selfUpdateCmd(ctx context.Context, args []string, e *env) error {
	fs, dataDir := flags("self-update", e)
	stateDir := fs.String("state-dir", "", "the update unit's state directory (the result is written there)")
	unit := fs.String("unit", domain.RunnerUnit, "the runner's systemd unit")
	user := fs.Bool("user", false, "the runner is a user service (systemctl --user)")
	timeout := fs.Duration("timeout", domain.DefaultTimeout, "how long the new agent has to connect before the rollback")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *stateDir == "" {
		return errors.New("--state-dir is required")
	}
	if err := domain.CheckTimeout(*timeout); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return fmt.Errorf("locating the installed ai-runner: %w", err)
	}
	rel, err := release.New(domain.ReleaseBase, nil)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(e.stderr, nil))
	u := &selfupdate.Updater{Version: version, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Unit: *unit, Releases: rel,
		Binary: binary.Binary{Exe: exe, TempDir: *stateDir}, Units: systemctl.Systemctl{User: *user},
		Files: statefiles.Files{DataDir: *dataDir, StateDir: *stateDir}, Timeout: *timeout, Logger: logger}
	return reportUpdate(u.Run(ctx))
}

// reportUpdate maps the outcome to the exit status: only an applied update (or nothing to do) succeeds.
func reportUpdate(res *protocol.AgentUpdateResult, err error) error {
	if err != nil || res == nil || res.Status == protocol.UpdateUpdated {
		return err
	}
	return fmt.Errorf("agent update to %s %s: %s", res.Version, res.Status, res.Error)
}
