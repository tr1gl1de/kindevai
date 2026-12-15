package cliagent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// AC (owner, 2026-12-16): the runner machine's own settings (~/.claude, CODEX_HOME or ~/.codex) are read and reported
// as trusted: settings, memory file, skills. A symlink is followed (dotfile managers link them), a dangling one is
// "not found", a directory is reported, an oversized file is not read.
func TestReadMachineFiles(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	put(t, filepath.Join(home, ".claude", "settings.json"), `{"permissions":{"deny":["WebSearch"]}}`)
	put(t, filepath.Join(home, ".claude", "CLAUDE.md"), "rules\n")
	put(t, filepath.Join(home, ".claude", "skills", "deploy", "SKILL.md"), "x")
	put(t, filepath.Join(home, ".claude", "skills", "review", "SKILL.md"), "x")
	put(t, filepath.Join(home, ".claude", "skills", "notes.txt"), "not a skill")
	put(t, filepath.Join(home, ".codex", "config.toml"), `sandbox_mode = "read-only"`)
	got := ReadMachineFiles(home, nil)
	if !got.ClaudeSettings.Present || string(got.ClaudeSettings.Data) != `{"permissions":{"deny":["WebSearch"]}}` || got.ClaudeSettings.SHA256 == "" ||
		!got.CodexConfig.Present || !got.ClaudeMemory || got.CodexAgents || !slices.Equal(got.Skills, []string{"deploy", "review"}) {
		t.Fatalf("%+v", got)
	}
	rules := domain.ReadMachineSettings(got)
	if !slices.Equal(rules.Claude.Deny, []string{"WebSearch"}) || rules.Codex.SandboxMode != domain.CodexReadOnly {
		t.Fatalf("%+v", rules)
	}

	// CODEX_HOME from the operator's env; a settings file linked from a dotfiles checkout and an oversized config.
	other, codex, dotfiles := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(dotfiles, "claude-settings.json"), `{"permissions":{"ask":["Bash"]}}`)
	if err := os.MkdirAll(filepath.Join(other, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "claude-settings.json"), filepath.Join(other, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(codex, "config.toml"), strings.Repeat("#", domain.MaxSettingsFile+1))
	put(t, filepath.Join(codex, "AGENTS.md"), "x")
	got = ReadMachineFiles(other, []string{"CODEX_HOME=" + codex})
	if string(got.ClaudeSettings.Data) != `{"permissions":{"ask":["Bash"]}}` || got.ClaudeSettings.Problem != "" ||
		got.CodexConfig.Problem != domain.WarnTooLarge || got.CodexConfig.Data != nil || !got.CodexAgents || got.ClaudeMemory || got.Skills != nil {
		t.Fatalf("%+v", got)
	}

	// A dangling link is not found; a directory in the file's place is reported.
	dangling := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dangling, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dangling, "gone.json"), filepath.Join(dangling, ".claude", "settings.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dangling, ".codex", "config.toml"), 0o700); err != nil {
		t.Fatal(err)
	}
	got = ReadMachineFiles(dangling, nil)
	if got.ClaudeSettings.Present || !got.CodexConfig.Present || got.CodexConfig.Problem != domain.WarnNotRegular {
		t.Fatalf("%+v", got)
	}
	if got := ReadMachineFiles(t.TempDir(), nil); got.ClaudeSettings.Present || got.CodexConfig.Present {
		t.Fatalf("empty home: %+v", got)
	}
}
