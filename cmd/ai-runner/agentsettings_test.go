package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// AC (KIN-423): the workspace's files at the base's head are sanitised; dropped keys are logged as warnings, the rule
// texts themselves are not.
func TestRepoRulesFromTheWorkspace(t *testing.T) {
	t.Parallel()
	r := repoRules([]workspacedomain.SettingsFile{
		{Path: workspacedomain.SettingsPaths[0], Present: true, SHA256: "h",
			Data: []byte(`{"hooks":{},"permissions":{"allow":["Bash(secret-cmd)"],"deny":["WebFetch"]}}`)},
		{Path: workspacedomain.SettingsPaths[1], Present: true, Problem: workspacedomain.SettingsTooLarge},
	})
	if !slices.Equal(r.Claude.Deny, []string{"WebFetch"}) || len(r.Warnings) != 2 ||
		r.Warnings[0].Code != sessiondomain.WarnIgnoredKey || r.Warnings[1].Code != sessiondomain.WarnTooLarge {
		t.Fatalf("%+v", r)
	}
	var buf bytes.Buffer
	logRepoRules(slog.New(slog.NewTextHandler(&buf, nil)), "st1", 1, r)
	if out := buf.String(); !strings.Contains(out, "detail=hooks") || !strings.Contains(out, "code=too_large") ||
		strings.Contains(out, "secret-cmd") {
		t.Fatalf("log:\n%s", out)
	}
	buf.Reset()
	logRepoRules(slog.New(slog.NewTextHandler(&buf, nil)), "st1", 1, repoRules(nil))
	if buf.Len() != 0 {
		t.Fatalf("nothing read, yet logged: %s", buf.String())
	}
}

func TestLogMachineSettings(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(`{"permissions":{"deny":["WebSearch"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	m := logMachineSettings(slog.New(slog.NewTextHandler(&buf, nil)), home, nil, sessiondomain.AgentExtensions{})
	if !slices.Equal(m.Claude.Deny, []string{"WebSearch"}) || !strings.Contains(buf.String(), "deny=1") {
		t.Fatalf("%+v\n%s", m, buf.String())
	}
}

// KIN-437 review: with the operator's MCP servers off, the start-up log names every Codex server switched off in tasks
// and the names Codex would not take; with --agent-mcp nothing is said.
func TestLogMachineSettingsNamesTheCodexServersSwitchedOff(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	toml := "[mcp_servers.docs]\ncommand = \"x\"\n[mcp_servers.\"odd name\"]\ncommand = \"y\"\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(toml), 0o600); err != nil {
		t.Fatal(err)
	}
	var off, on bytes.Buffer
	logMachineSettings(slog.New(slog.NewTextHandler(&off, nil)), home, nil, sessiondomain.AgentExtensions{})
	logMachineSettings(slog.New(slog.NewTextHandler(&on, nil)), home, nil, sessiondomain.AgentExtensions{MCP: true})
	if !strings.Contains(off.String(), "switched off") || !strings.Contains(off.String(), "server=docs") ||
		!strings.Contains(off.String(), `server="odd name"`) || strings.Contains(on.String(), "server=") {
		t.Fatalf("off:\n%s\non:\n%s", off.String(), on.String())
	}
}
