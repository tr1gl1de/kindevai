package main

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	termpty "github.com/tr1gl1de/kindevai/internal/runner/terminal/adapters/pty"
	termapp "github.com/tr1gl1de/kindevai/internal/runner/terminal/app"
	termdomain "github.com/tr1gl1de/kindevai/internal/runner/terminal/domain"
)

// terminalOptions are the operator's terminal flags of `ai-runner run` (KIN-138). Nothing else enables the terminal:
// no environment variable, config file or Control Plane message.
type terminalOptions struct {
	allow    bool
	shell    string // empty: the runner user's login shell ($SHELL), else /bin/sh
	sessions int    // concurrent sessions, 1..3
}

// terminalHandler wires the runner terminal. Disabled (the default), it only refuses terminal messages and logs
// them; enabled, it starts the operator's shell as the runner user, outside every task sandbox, with a scrubbed
// environment (domain.ShellEnv: no KINDEV_*, proxy credentials, API keys or agent sockets of the runner).
func terminalHandler(o terminalOptions, runnerID string, getenv func(string) (string, bool), logger *slog.Logger) (*termapp.Handler, error) {
	limits, err := termdomain.NewLimits(o.sessions)
	if err != nil {
		return nil, fmt.Errorf("--terminal-sessions %d: %w", o.sessions, err)
	}
	h := &termapp.Handler{RunnerID: runnerID, Limits: limits, Rate: terminalRate, Logger: logger.With("component", "terminal")}
	if !o.allow {
		return h, nil
	}
	shell := o.shell
	if shell == "" {
		if s, ok := getenv("SHELL"); ok && filepath.IsAbs(s) {
			shell = s
		} else {
			shell = "/bin/sh"
		}
	}
	if !filepath.IsAbs(shell) {
		return nil, fmt.Errorf("--terminal-shell %q: must be an absolute path", shell)
	}
	if st, err := os.Stat(shell); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("--terminal-shell %s: not an executable file", shell)
	}
	home, _ := getenv("HOME")
	if home == "" {
		home = "/"
	}
	h.Enabled, h.Spawner = true, termpty.Spawner{}
	h.Shell = termapp.Spec{Path: shell, Argv0: termdomain.LoginArgv0(shell), Env: termdomain.ShellEnv(getenv, shell), Dir: home}
	return h, h.Validate()
}

// terminalRate bounds each session's output (bytes/s) so terminal traffic stays a small share of the link next to
// attempt events; the 64 KiB window bounds it further on a slow path.
const terminalRate = 1 << 20
