// Package app installs an AI CLI when the Owner asks for it from the panel (cli.install) or the machine's operator with
// `ai-runner cli-install` (KIN-290, KB KIN-A-18). Nothing is installed by itself, one install runs at a time, and a CLI
// the runner did not install is never touched.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

// ErrNotInstallCommand: the command is another handler's.
var ErrNotInstallCommand = errors.New("not cli.install")

// Source is the vendors' packages (adapters/npm). Download returns nil only when what it wrote is verified.
type Source interface {
	Latest(ctx context.Context, s domain.Spec) (protocol.Version, error)
	Download(ctx context.Context, p domain.Package, w io.Writer, progress func(percent int)) error
}

// Staging is one release being installed (adapters/clidir).
type Staging interface {
	io.Writer
	Unpack(ctx context.Context, p domain.Package) error
	Check(ctx context.Context, p domain.Package) error
	Activate(p domain.Package) error
	Close()
}

// Installer installs and updates CLIs.
type Installer struct {
	// Source is asked for at every install: the network profile may have changed.
	Source func() (Source, error)
	Begin  func() (Staging, error)
	// Release is the CLI's release the runner installed (false: none).
	Release func(cli string) (protocol.Version, bool)
	// Foreign is the CLI the runner's PATH leads to when the runner did not install it ("": none).
	Foreign  func(cli string) string
	Platform domain.Platform
	Logger   *slog.Logger
}

// Install installs cli, or updates the runner's own installation to the current release; progress is told every step.
func (i *Installer) Install(ctx context.Context, cli string, progress func(phase string, percent int, v protocol.Version)) (protocol.Version, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, domain.Timeout, errTimeout)
	defer cancel()
	v, err := i.install(ctx, cli, progress)
	if err != nil && ctx.Err() != nil {
		code := protocol.InstallErrInterrupted
		if errors.Is(context.Cause(ctx), errTimeout) {
			code = protocol.InstallErrTimeout
		}
		return v, &domain.Error{Code: code, Err: err}
	}
	return v, err
}

var errTimeout = errors.New("the install took too long")

func (i *Installer) install(ctx context.Context, cli string, progress func(string, int, protocol.Version)) (protocol.Version, error) {
	spec, ok := domain.SpecOf(cli)
	if !ok {
		return protocol.Version{}, domain.Fail(protocol.InstallErrPlatform, "%q is not a CLI this runner installs", cli)
	}
	if p := i.Foreign(cli); p != "" {
		return protocol.Version{}, domain.Fail(protocol.InstallErrAlreadyInstalled, "%s is installed at %s; the runner does not change it", cli, p)
	}
	var v protocol.Version
	if _, err := spec.Package(i.Platform, v); err != nil {
		return v, err
	}
	progress(protocol.InstallPreparing, 0, v)
	src, err := i.Source()
	if err != nil {
		return v, err
	}
	if v, err = src.Latest(ctx, spec); err != nil {
		return v, err
	}
	if cur, ok := i.Release(cli); ok && cur.Compare(v) >= 0 { // never back to an older one
		return cur, nil
	}
	p, err := spec.Package(i.Platform, v)
	if err != nil {
		return v, err
	}
	st, err := i.Begin()
	if err != nil {
		return v, err
	}
	defer st.Close()
	progress(protocol.InstallDownloading, 0, v)
	if err := src.Download(ctx, p, st, func(n int) { progress(protocol.InstallDownloading, n, v) }); err != nil {
		return v, err
	}
	progress(protocol.InstallUnpacking, 0, v)
	if err := st.Unpack(ctx, p); err != nil {
		return v, err
	}
	progress(protocol.InstallChecking, 0, v)
	if err := st.Check(ctx, p); err != nil {
		return v, err
	}
	return v, st.Activate(p)
}

// StateFile keeps the last state across restarts (adapters/statefile); nil, nil: none.
type StateFile interface {
	Load() (*protocol.CLIInstallState, error)
	Save(protocol.CLIInstallState) error
}

// reportEvery is the shortest time between two reports of a download's progress.
const reportEvery = 2 * time.Second

// Agent runs the installs the panel asks for and keeps the state of the last one for runner.cli.status.
type Agent struct {
	Installer *Installer
	File      StateFile
	Logger    *slog.Logger
	Now       func() time.Time

	mu       sync.Mutex
	state    *protocol.CLIInstallState
	reported time.Time
	running  bool
	wg       sync.WaitGroup
	changed  chan struct{}
}

// Start loads the last state. An install that was running when the runner stopped did not finish: nothing was changed.
func (a *Agent) Start() {
	a.changed = make(chan struct{}, 1)
	st, err := a.File.Load()
	if err != nil {
		a.Logger.Warn("reading the last CLI install's state", "err", err)
		return
	}
	a.state = st
	if st != nil && !st.Ended() {
		a.set(st.RequestID, st.CLI, protocol.InstallFailed, 0, st.Version, protocol.InstallErrInterrupted)
	}
}

// State is the running or last install (nil: none).
func (a *Agent) State() *protocol.CLIInstallState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == nil {
		return nil
	}
	st := *a.state
	return &st
}

// Changed signals that State should be reported now.
func (a *Agent) Changed() <-chan struct{} { return a.changed }

// Wait returns when no install runs (after the context of Command ended).
func (a *Agent) Wait() { a.wg.Wait() }

// Command starts the install of cli.install in the background, bounded by run. A command delivered again and a second
// one while an install runs do nothing.
func (a *Agent) Command(run context.Context, c protocol.Command) error {
	if c.Kind != protocol.CommandCLIInstall {
		return ErrNotInstallCommand
	}
	var req protocol.CLIInstall
	if err := json.Unmarshal(c.Body, &req); err != nil {
		a.Logger.Warn("ignoring a malformed cli.install")
		return nil
	}
	if err := req.Validate(); err != nil { // an unknown CLI included
		a.Logger.Warn("ignoring cli.install", "err", err)
		return nil
	}
	a.mu.Lock()
	if a.running || a.state != nil && a.state.RequestID == req.RequestID {
		a.mu.Unlock()
		return nil
	}
	a.running = true
	a.mu.Unlock()
	a.set(req.RequestID, req.CLI, protocol.InstallPreparing, 0, "", "")
	a.wg.Go(func() {
		defer func() {
			a.mu.Lock()
			a.running = false
			a.mu.Unlock()
		}()
		a.run(run, req)
	})
	return nil
}

func (a *Agent) run(ctx context.Context, req protocol.CLIInstall) {
	a.Logger.Info("installing an AI CLI, as asked from the panel", "cli", req.CLI, "request", req.RequestID)
	v, err := a.Installer.Install(ctx, req.CLI, func(phase string, percent int, v protocol.Version) {
		a.set(req.RequestID, req.CLI, phase, percent, versionText(v), "")
	})
	if err != nil {
		a.Logger.Error("the AI CLI was not installed", "cli", req.CLI, "err", err)
		a.set(req.RequestID, req.CLI, protocol.InstallFailed, 0, versionText(v), domain.CodeOf(err))
		return
	}
	a.Logger.Info("AI CLI installed", "cli", req.CLI, "version", v)
	a.set(req.RequestID, req.CLI, protocol.InstallInstalled, 0, versionText(v), "")
}

func versionText(v protocol.Version) string {
	if v == (protocol.Version{}) {
		return ""
	}
	return v.String()
}

// set records a step; every phase is kept on disk and reported at once, a download's progress now and then.
func (a *Agent) set(id, cli, phase string, percent int, version, code string) {
	now := a.Now()
	a.mu.Lock()
	newPhase := a.state == nil || a.state.RequestID != id || a.state.Phase != phase
	st := protocol.CLIInstallState{RequestID: id, CLI: cli, Phase: phase, Percent: percent, Version: version, Code: code,
		At: now.UTC().Format(time.RFC3339)}
	a.state = &st
	report := newPhase || now.Sub(a.reported) >= reportEvery
	if report {
		a.reported = now
	}
	a.mu.Unlock()
	if newPhase {
		if err := a.File.Save(st); err != nil {
			a.Logger.Warn("keeping the CLI install's state", "err", err)
		}
	}
	if report {
		select {
		case a.changed <- struct{}{}:
		default:
		}
	}
}
