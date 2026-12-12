package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/clidir"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/statefile"
	cliinstall "github.com/tr1gl1de/kindevai/internal/runner/cliinstall/app"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/configstore"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
)

// Installing Claude Code and Codex (KIN-290, KB KIN-A-18): nothing is installed by itself. The Owner can ask for it from
// the panel (cli.install, on unless the operator starts the runner with --cli-install=off), the operator with
// `ai-runner cli-install`. Both do the same: the vendor's official npm package, verified, into the runner's own directory
// below the CLIs' HOME, which the runner looks in after its PATH.

const cliInstallEnv = "KINDEV_RUNNER_CLI_INSTALL"

// cliInstallEnabled parses --cli-install.
func cliInstallEnabled(v string) (bool, error) {
	switch v {
	case "", "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("--cli-install %q: on or off", v)
}

// cliDir is the runner's CLI directory for the CLIs' HOME home.
func cliDir(home string) clidir.Dir { return clidir.Dir{Root: domain.Dir(home)} }

// cliSource returns the vendors' packages through the runner's default network profile at path. Only its proxy
// applies: the allowlist is for what an agent may reach, and the installer talks to one fixed host.
func cliSource(path string) (cliinstall.Source, error) {
	cu, _, err := configstore.File{Path: path}.Load() // none yet: direct, or the environment's proxy
	if err != nil {
		return nil, domain.Fail(protocol.InstallErrNetworkProfile, "%w", err)
	}
	if p := cu.Network.Default; p.Enforcement == "strict" && p.Proxy == nil {
		return nil, domain.Fail(protocol.InstallErrNetworkProfile, "the strict network profile has no proxy")
	}
	return npm.New(cu.Network.Default.Proxy), nil
}

// cliInstaller installs into dir. path is the runner's own PATH lookup, without dir.
func cliInstaller(dir clidir.Dir, path func(string) (string, error), source func() (cliinstall.Source, error), logger *slog.Logger) *cliinstall.Installer {
	return &cliinstall.Installer{Source: source, Release: dir.Release, Logger: logger,
		Begin: func() (cliinstall.Staging, error) {
			s, err := dir.Begin()
			if err != nil {
				return nil, err
			}
			return s, nil
		},
		Foreign: func(cli string) string {
			if p, err := path(cli); err == nil && !dir.Owns(p) {
				return p
			}
			return ""
		},
		Platform: domain.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH, Musl: runtime.GOOS == "linux" && musl("/")}}
}

// musl: the system at root has musl's loader and not glibc's.
func musl(root string) bool {
	has := func(patterns ...string) bool {
		for _, p := range patterns {
			if m, _ := filepath.Glob(filepath.Join(root, p)); len(m) > 0 {
				return true
			}
		}
		return false
	}
	return has("lib/ld-musl-*.so.1") && !has("lib64/ld-linux-*.so.*", "lib/ld-linux-*.so.*", "lib/*/ld-linux-*.so.*")
}

// cliInstallAgent handles cli.install for the daemon.
func cliInstallAgent(i *cliinstall.Installer, dataDir string, logger *slog.Logger) *cliinstall.Agent {
	a := &cliinstall.Agent{Installer: i, File: statefile.File{Path: filepath.Join(dataDir, "cli-install.json")}, Logger: logger, Now: time.Now}
	a.Start()
	return a
}

// withCLIInstall lets the agent (nil: turned off) take cli.install before the next handler. run bounds the installs.
func withCLIInstall(run context.Context, a *cliinstall.Agent, next app.CommandFunc) app.CommandFunc {
	if a == nil {
		return next
	}
	return func(ctx context.Context, c protocol.Command) error {
		if err := a.Command(run, c); !errors.Is(err, cliinstall.ErrNotInstallCommand) {
			return err
		}
		return next(ctx, c)
	}
}

var errRootInstall = errors.New("cli-install does not run as root: run it as the runner's user (sudo -u kindevai-runner …)")

var errCLIInstallUsage = errors.New("usage: ai-runner cli-install claude|codex [--cli-home DIR]")

// cliInstall is `ai-runner cli-install claude|codex`, run by the operator as the runner's user.
func cliInstall(ctx context.Context, args []string, e *env) error {
	if len(args) == 0 {
		return errCLIInstallUsage
	}
	spec, ok := domain.SpecOf(args[0])
	if !ok {
		return errCLIInstallUsage
	}
	if os.Geteuid() == 0 {
		return errRootInstall
	}
	fs, dataDir := flags("cli-install "+spec.CLI, e)
	homeFlag := cliHomeFlag(fs)
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errCLIInstallUsage
	}
	home, err := cliHome(*homeFlag, *dataDir)
	if err != nil {
		return err
	}
	if fi, err := os.Stat(home); err != nil || !ownedByMe(fi) { //nolint:gosec // G703: the operator's own --cli-home
		return fmt.Errorf("%s belongs to another user: run this command as the runner's user (sudo -u kindevai-runner …)", home)
	}
	look := basePath(e)
	source := e.cliSource
	if source == nil {
		source = func() (cliinstall.Source, error) {
			d, err := datadir.Inspect(*dataDir) // read-only: works while the daemon runs
			if err != nil {
				return nil, err
			}
			return cliSource(networkConfigPath(d))
		}
	}
	dir := cliDir(home)
	last := ""
	v, err := cliInstaller(dir, look, source, slog.New(slog.DiscardHandler)).Install(ctx, spec.CLI, func(phase string, percent int, v protocol.Version) {
		line := phase
		if phase == protocol.InstallDownloading {
			line = fmt.Sprintf("%s %s %s: %d%%", phase, spec.CLI, v, percent/10*10)
		}
		if line != last {
			last = line
			fmt.Fprintln(e.stderr, line)
		}
	})
	if err != nil {
		return fmt.Errorf("installing %s: %w", spec.CLI, err)
	}
	fmt.Fprintf(e.stdout, "%s %s is installed: %s\nThe runner uses it without a restart. Next: sign in with ai-runner cli-login %s%s\n",
		spec.CLI, v, filepath.Join(dir.Root, "bin", spec.CLI), spec.CLI, homeHint(*homeFlag))
	return nil
}

func ownedByMe(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int64(st.Uid) == int64(os.Geteuid())
}

// basePath looks a program up on this process's PATH.
func basePath(e *env) func(string) (string, error) {
	if e.lookPath != nil {
		return e.lookPath
	}
	return exec.LookPath
}

// cliLookPath is how the daemon finds the AI CLIs of home: its PATH, then the runner's own directory.
func cliLookPath(home string, e *env) func(string) (string, error) {
	return cliDir(home).LookPath(basePath(e))
}

func homeHint(home string) string {
	if strings.TrimSpace(home) == "" {
		return ""
	}
	return " --cli-home " + home
}
