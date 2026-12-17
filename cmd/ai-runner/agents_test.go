package main

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func TestCLIAgentsUsesTheCLIsOnThePath(t *testing.T) {
	t.Parallel()
	look := func(name string) (string, error) {
		switch name {
		case "claude":
			return "/usr/local/bin/claude", nil
		case "codex":
			return "codex", nil // relative (PATH contains "."): never used
		}
		return "", errors.New("not found")
	}
	g := cliAgents("/home/runner", look)
	if a, ok := g.Adapters["claude"].Installed(); !ok || a.Config.Binary != "/usr/local/bin/claude" || a.Config.Home != "/home/runner" {
		t.Fatalf("claude adapter %+v", a)
	}
	if a, ok := g.Adapters["codex"].Installed(); ok {
		t.Fatalf("a relative CLI path was used: %+v", a)
	}
}

// cliHost is a machine whose service PATH is one directory.
type cliHost struct {
	t         *testing.T
	bin, home string
}

func newCLIHost(t *testing.T) *cliHost {
	t.Helper()
	h := &cliHost{t: t, bin: filepath.Join(t.TempDir(), "bin"), home: filepath.Join(t.TempDir(), "home")}
	if err := errors.Join(os.Mkdir(h.bin, 0o700), os.Mkdir(h.home, 0o700)); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *cliHost) look(name string) (string, error) {
	p := filepath.Join(h.bin, name)
	if _, err := os.Stat(p); err != nil {
		return "", err
	}
	return p, nil
}

// install puts a fake CLI (it only prints its version) in dir.
func (h *cliHost) install(dir, name, version string) {
	h.t.Helper()
	tmp := filepath.Join(h.t.TempDir(), name)
	err := errors.Join(os.MkdirAll(dir, 0o700), os.WriteFile(tmp, []byte("#!/bin/sh\necho "+version+"\n"), 0o700), //nolint:gosec // G306: a fake CLI
		os.Rename(tmp, filepath.Join(dir, name)))
	if err != nil {
		h.t.Fatal(err)
	}
}

// KIN-285: a CLI installed, updated or removed after the runner started counts for the next attempt and is advertised
// again; its sign-in warning is logged when it appears.
func TestCLIsAreFollowedWhileTheRunnerRuns(t *testing.T) {
	t.Parallel()
	h := newCLIHost(t)
	g := cliAgents(h.home, h.look)
	var log bytes.Buffer
	st := &cliagent.LoginStatus{Home: h.home, LookPath: h.look, GOOS: "linux", UserBins: []string{filepath.Join(h.home, ".nvm/versions/node/*/bin")}}
	w, changed := cliWatcher(g, st.Binaries, slog.New(slog.NewTextHandler(&log, nil)))
	signalled := func() bool {
		w.Look()
		select {
		case <-changed:
			return true
		default:
			return false
		}
	}
	prepare := func() (sessionapp.AgentCommand, error) {
		return g.Prepare(t.TempDir(), domain.AgentRequest{Agent: domain.AgentCodex, Timeout: time.Minute}, "x", domain.PermissionsSafe)
	}
	if signalled() {
		t.Fatal("signalled with no CLI")
	}
	if _, err := prepare(); !errors.Is(err, sessionapp.ErrNoAgent) {
		t.Fatalf("without the CLI: %v", err)
	}

	h.install(filepath.Join(h.home, ".nvm/versions/node/v22.1.0/bin"), "codex", "1")
	if signalled() || !strings.Contains(log.String(), "not on the PATH") {
		t.Fatalf("outside the PATH: log\n%s", log.String())
	}
	if _, err := prepare(); !errors.Is(err, sessionapp.ErrNoAgent) {
		t.Fatalf("a CLI outside the PATH was used: %v", err)
	}

	h.install(h.bin, "codex", "1")
	if !signalled() || !strings.Contains(log.String(), "AI CLI available") || !strings.Contains(log.String(), "cli-login codex") {
		t.Fatalf("installed: log\n%s", log.String())
	}
	cmd, err := prepare()
	if err != nil || cmd.Path != filepath.Join(h.bin, "codex") {
		t.Fatalf("command %+v, %v", cmd, err)
	}
	if signalled() {
		t.Fatal("signalled without a change")
	}

	h.install(h.bin, "codex", "2") // the same size
	if !signalled() || !strings.Contains(log.String(), "AI CLI updated") {
		t.Fatalf("updated: log\n%s", log.String())
	}
	if err := os.Remove(filepath.Join(h.bin, "codex")); err != nil {
		t.Fatal(err)
	}
	if !signalled() || !strings.Contains(log.String(), "AI CLI removed") {
		t.Fatalf("removed: log\n%s", log.String())
	}
	if _, err := prepare(); !errors.Is(err, sessionapp.ErrNoAgent) {
		t.Fatalf("after removal: %v", err)
	}
}

// Every source (the CLIs, a self-update outcome: KIN-257) makes the runner report its capabilities again.
func TestAdvertiseMergesItsSources(t *testing.T) {
	t.Parallel()
	a, b := make(chan struct{}, 1), make(chan struct{}, 1)
	rep := &connapp.Reporter{}
	advertise(t.Context(), rep, a, b)
	for _, c := range []chan struct{}{a, b, a} {
		c <- struct{}{}
		<-rep.Recheck // the test binary's deadline bounds a lost signal
	}
}

// AC (KIN-495): the operator scopes the tools' git credentials by default, lists extra URL prefixes or opts out; a
// prefix that could carry a credential or another mode stops the runner from starting.
func TestAgentGitCredentialsSettings(t *testing.T) {
	t.Parallel()
	c, warn, err := agentGitCredentials("", "https://Git.corp.example/, git@github.com:acme-partner/x.git", "https://github.com")
	if err != nil || warn != "" || c.Operator || c.BaseURL != "https://github.com" || // canonical: what the log shows
		strings.Join(c.Allow, " ") != "https://git.corp.example/ ssh://github.com/acme-partner/x/" {
		t.Errorf("default: %+v %q %v", c, warn, err)
	}
	// Review: a base no prefix can express (scripts/measure-cp.sh runs with file://) starts the runner; scoped, the
	// project's repositories then get no credentials (only the allowlist) and the runner warns; the opt-out checks nothing.
	for _, base := range []string{"file:///srv/git", "http://[::1]:8080", "https://h.example/a%20b"} {
		c, warn, err := agentGitCredentials("", "https://git.corp.example/", base)
		if err != nil || warn == "" || c.Operator {
			t.Errorf("scoped, base %q: %+v %q %v", base, c, warn, err)
		}
		if c, warn, err := agentGitCredentials("operator", "not a prefix", base); err != nil || warn != "" || !c.Operator {
			t.Errorf("operator, base %q: %+v %q %v", base, c, warn, err)
		}
	}
	if c, _, err := agentGitCredentials("scoped", "", "https://github.com"); err != nil || c.Operator {
		t.Errorf("scoped: %+v %v", c, err)
	}
	if c, _, err := agentGitCredentials("operator", "", "https://github.com"); err != nil || !c.Operator {
		t.Errorf("operator: %+v %v", c, err)
	}
	for _, bad := range [][2]string{{"all", ""}, {"", "https://user:pw@github.com/acme"}, {"", "github.com"}, {"", "tok:secret@host:path"}} {
		if _, _, err := agentGitCredentials(bad[0], bad[1], "https://github.com"); err == nil {
			t.Errorf("%q: accepted", bad)
		}
	}
}
