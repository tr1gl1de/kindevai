package cliagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// ReadMachineFiles reads the runner machine's own agent settings (KIN-423): ~/.claude/settings.json, ~/.claude/CLAUDE.md
// and the skills under ~/.claude/skills; config.toml and AGENTS.md of CODEX_HOME (from env, the operator's CLI
// environment) or ~/.codex. The operator owns them, so they are trusted and symlinks are followed; they are still read
// bounded, and a settings path that is not a regular file is reported. domain.ReadMachineSettings parses the result.
func ReadMachineFiles(home string, env []string) domain.MachineFiles {
	codexHome := codexHomeOf(home, env)
	var out domain.MachineFiles
	out.ClaudeSettings = readSettingsFile(home, domain.MachineClaudeSettings)
	out.CodexConfig = readSettingsFile(codexHome, domain.MachineCodexConfig)
	out.ClaudeMemory = regular(home, domain.MachineClaudeMemory)
	out.CodexAgents = regular(codexHome, domain.MachineCodexAgents)
	out.Skills = skillDirs(filepath.Join(home, domain.MachineClaudeSkills))
	return out
}

// codexHomeOf is Codex's home: CODEX_HOME of env (the last absolute one) or ~/.codex.
func codexHomeOf(home string, env []string) string {
	codexHome := filepath.Join(home, ".codex")
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && filepath.IsAbs(v) {
			codexHome = v
		}
	}
	return codexHome
}

// readSettingsFile reads dir/name, a regular file of at most domain.MaxSettingsFile bytes. The operator's home is
// trusted, so a symlink is followed (dotfile managers link these files); a dangling one is not found.
func readSettingsFile(dir, name string) domain.SettingsFile {
	f := domain.SettingsFile{Path: filepath.Join(dir, name)}
	st, err := os.Stat(f.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f
	case err != nil:
		f.Present, f.Problem = true, domain.WarnUnreadable
		return f
	}
	f.Present = true
	if !st.Mode().IsRegular() {
		f.Problem = domain.WarnNotRegular
		return f
	}
	if st.Size() > domain.MaxSettingsFile {
		f.Problem = domain.WarnTooLarge
		return f
	}
	file, err := os.Open(f.Path)
	if err != nil {
		f.Problem = domain.WarnUnreadable
		return f
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, domain.MaxSettingsFile+1)) // bounded even if it grew after Stat
	switch {
	case err != nil:
		f.Problem = domain.WarnUnreadable
	case len(b) > domain.MaxSettingsFile:
		f.Problem = domain.WarnTooLarge
	default:
		sum := sha256.Sum256(b)
		f.Data, f.SHA256 = b, hex.EncodeToString(sum[:])
	}
	return f
}

// skillDirs lists the directories (or symlinks to them, the operator's choice) in dir (~/.claude/skills), bounded.
func skillDirs(dir string) []string {
	d, err := os.Open(dir) //nolint:gosec // G304: the operator's skills directory
	if err != nil {
		return nil
	}
	defer d.Close()
	entries, _ := d.ReadDir(2 * domain.MaxMachineSkills)
	var out []string
	for _, e := range entries {
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}
