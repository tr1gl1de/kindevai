package main

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	clistatus "github.com/tr1gl1de/kindevai/internal/runner/clistatus/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
)

// cliStatusReporter wires the AI CLIs' sign-in status (KIN-281): exe is this binary and home the CLIs' HOME.
func cliStatusReporter(exe, home string, lookPath func(string) (string, error)) *clistatus.Reporter {
	userHome, _ := os.UserHomeDir()
	return &clistatus.Reporter{Source: &cliagent.LoginStatus{Home: home, LookPath: lookPath, GOOS: runtime.GOOS,
		Layout: runnerLayout(resolved(exe), resolved(home), resolved(userHome))}}
}

// runnerLayout names how this runner is installed (protocol.Layout*) from resolved paths.
func runnerLayout(exe, home, userHome string) string {
	switch {
	case userHome != "" && home == userHome && exe == filepath.Join(userHome, protocol.UserRunnerBin):
		return protocol.LayoutUser
	case exe == protocol.SystemRunnerBin && home == protocol.SystemCLIHome:
		return protocol.LayoutSystem
	}
	return protocol.LayoutCustom
}
