//go:build unix

package cliagent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The attempt's own CODEX_HOME (KIN-426 review). Codex loads a repository's .codex/config.toml (MCP servers, started
// on the host) and .codex/rules (execpolicy: an allow lets a command out of Codex's sandbox) when the `projects` table
// of its config.toml trusts the worktree — by its exact path or that of the main clone the worktree belongs to (checked
// with Codex 0.178.0). Each run therefore gets a CODEX_HOME of its own in the attempt's state directory whose
// config.toml is the operator's without that table: no project is trusted at all. The `-c projects=…` override
// (Codex.Args) stays as a second layer.
//
// The rest of the operator's CODEX_HOME is linked, not copied: the login (a token Codex refreshes is written where the
// operator's CLI reads it), their AGENTS.md, skills, rules and prompts, and hooks.json only when the operator opted in
// to their hooks. The links name the operator's paths; in the strict sandbox the same paths hold the copies of the login
// files (nsbox), and the worktree is seen at its host path, which no project table names anyway.
//
// The sessions are not linked (KIN-455): the operator's sessions directory holds every task's rollouts and the
// operator's own. The attempt's home has a sessions directory of its own, empty but for a copy of the one session the
// run resumes — only a session an attempt of the same task ran on this runner (Resume.SeedCodex, from the per-task
// index of KIN-418). When an attempt ends its own rollout is copied into the task's session store in the runner's data
// directory (Resume.Remember), on the host as in the sandbox, so the next attempt and a chat turn find it; no agent
// ever writes to the operator's own sessions. A chat turn's rollout stays in its state directory and goes with it.
//
// The config.toml is the operator's: paths it names (model_instructions_file, notify, …) still lead to the operator's
// files, as they did for the operator's own CLI.

// CodexHomeDir is the attempt's CODEX_HOME in its state directory.
const CodexHomeDir = "codex-home"

// codexHomeLinks are the entries of the operator's CODEX_HOME linked into the attempt's (those that exist).
var codexHomeLinks = []string{"auth.json", "AGENTS.md", "AGENTS.override.md", "skills", "rules", "prompts"}

// codexSessionsDir is the directory below CODEX_HOME Codex keeps its rollouts in.
const codexSessionsDir = "sessions"

// buildCodexHome makes dst the attempt's CODEX_HOME from the operator's (op), with an empty sessions directory of its
// own.
func buildCodexHome(dst, op string, hooks bool) error {
	b, err := os.ReadFile(filepath.Join(op, domain.MachineCodexConfig)) //nolint:gosec // G304: the operator's own config
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: reading the machine's Codex config.toml: %w", domain.ErrInvalidAgentRequest, err)
	}
	cfg, err := domain.CodexConfigWithoutProjects(b)
	if err != nil {
		return fmt.Errorf("%w: the machine's Codex config.toml cannot be read to leave out its trusted projects (%w)",
			domain.ErrInvalidAgentRequest, err)
	}
	if err := os.RemoveAll(dst); err != nil {
		return fmt.Errorf("clearing the attempt's Codex home: %w", err)
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return fmt.Errorf("creating the attempt's Codex home: %w", err)
	}
	//nolint:gosec // G703: dst is the attempt's own directory in its state directory, not a path from input
	if err := os.WriteFile(filepath.Join(dst, domain.MachineCodexConfig), cfg, 0o600); err != nil {
		return fmt.Errorf("writing the attempt's Codex config: %w", err)
	}
	if err := os.Mkdir(filepath.Join(dst, codexSessionsDir), 0o700); err != nil {
		return fmt.Errorf("creating the attempt's Codex sessions directory: %w", err)
	}
	links := codexHomeLinks
	if hooks {
		links = append(append([]string{}, links...), "hooks.json")
	}
	for _, n := range links {
		if _, err := os.Lstat(filepath.Join(op, n)); err != nil {
			continue
		}
		if err := os.Symlink(filepath.Join(op, n), filepath.Join(dst, n)); err != nil {
			return fmt.Errorf("linking the Codex %s: %w", n, err)
		}
	}
	return nil
}
