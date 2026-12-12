package main

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
)

// cliStatus wires the check of the AI CLIs' files and sign-in status (KIN-281, KIN-285): exe is this binary and home
// the CLIs' HOME.
func cliStatus(exe, home string, lookPath func(string) (string, error)) *cliagent.LoginStatus {
	userHome, _ := os.UserHomeDir()
	return &cliagent.LoginStatus{Home: home, LookPath: lookPath, GOOS: runtime.GOOS,
		Layout: runnerLayout(resolved(exe), resolved(home), resolved(userHome)), UserBins: cliagent.UserBinDirs(userHome, home)}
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
