package main

import (
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func lookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// KIN-138: without --allow-terminal the handler is disabled, whatever the environment says.
func TestTerminalIsOffByDefault(t *testing.T) {
	t.Parallel()
	h, err := terminalHandler(terminalOptions{sessions: 1}, "r1",
		lookup(map[string]string{"SHELL": "/bin/sh", "KINDEV_RUNNER_ALLOW_TERMINAL": "1", "ALLOW_TERMINAL": "true"}),
		slog.New(slog.DiscardHandler))
	if err != nil || h.Enabled || h.Spawner != nil {
		t.Fatalf("enabled %v spawner %v err %v", h.Enabled, h.Spawner, err)
	}
}

func TestAllowTerminalWiresAScrubbedShell(t *testing.T) {
	t.Parallel()
	env := map[string]string{"SHELL": "/bin/sh", "HOME": t.TempDir(), "PATH": "/usr/bin:/bin",
		"KINDEV_RUNNER_GIT_BASE_URL": "https://x", "HTTPS_PROXY": "http://u:secret@p"}
	h, err := terminalHandler(terminalOptions{allow: true, sessions: 2}, "r1", lookup(env), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	if !h.Enabled || h.Shell.Path != "/bin/sh" || h.Shell.Argv0 != "-sh" || h.Limits.MaxSessions != 2 || h.Shell.Dir != env["HOME"] {
		t.Fatalf("handler %+v", h)
	}
	if slices.ContainsFunc(h.Shell.Env, func(s string) bool {
		return strings.HasPrefix(s, "KINDEV_") || strings.Contains(s, "secret")
	}) {
		t.Fatalf("env not scrubbed: %v", h.Shell.Env)
	}
}

func TestTerminalFlagsAreValidated(t *testing.T) {
	t.Parallel()
	for name, o := range map[string]terminalOptions{
		"4 sessions":     {allow: true, sessions: 4},
		"relative shell": {allow: true, shell: "bash", sessions: 1},
		"missing shell":  {allow: true, shell: filepath.Join(t.TempDir(), "nosh"), sessions: 1},
		"dir as shell":   {allow: true, shell: t.TempDir(), sessions: 1},
	} {
		if _, err := terminalHandler(o, "r1", lookup(nil), slog.New(slog.DiscardHandler)); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
