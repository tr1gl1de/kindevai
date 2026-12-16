package main

import (
	"log/slog"

	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workspacedomain "github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// repoRules sanitises the repository's agent settings the workspace read from the base's head (KIN-423): untrusted,
// narrow only. The CLI adapter applies them over the platform floor and the machine's settings (KIN-424).
func repoRules(files []workspacedomain.SettingsFile) sessiondomain.RepoRules {
	in := make([]sessiondomain.SettingsFile, 0, len(files))
	for _, f := range files {
		in = append(in, sessiondomain.SettingsFile{Path: f.Path, Present: f.Present, Data: f.Data, SHA256: f.SHA256,
			Problem: f.Problem})
	}
	return sessiondomain.SanitiseRepoSettings(in)
}

// logRepoRules logs what was taken of a repository's settings and what was dropped (rule texts are not logged).
func logRepoRules(logger *slog.Logger, step string, fence int64, r sessiondomain.RepoRules) {
	if len(r.Files) == 0 && len(r.Warnings) == 0 {
		return
	}
	logger.Info("repository agent settings read (narrow only: deny/ask apply, allow only where the machine allows)",
		"step", step, "fence", fence,
		"allow", len(r.Claude.Allow), "deny", len(r.Claude.Deny), "ask", len(r.Claude.Ask),
		"codexSandbox", r.Codex.SandboxMode, "ignored", len(r.Warnings))
	for _, w := range r.Warnings {
		logger.Warn("repository agent setting ignored", "step", step, "fence", fence, "file", w.File, "code", w.Code,
			"detail", w.Detail)
	}
}

// logMachineSettings reports the runner machine's own agent settings once at start (KIN-423): the operator's, trusted.
// With the operator's MCP servers off (no --agent-mcp, KIN-437), each Codex server that tasks will not start is named.
func logMachineSettings(logger *slog.Logger, home string, env []string, ext sessiondomain.AgentExtensions) sessiondomain.MachineRules {
	m := sessiondomain.ReadMachineSettings(cliagent.ReadMachineFiles(home, env))
	logger.Info("machine agent settings", "allow", len(m.Claude.Allow), "deny", len(m.Claude.Deny), "ask", len(m.Claude.Ask),
		"codexSandbox", m.Codex.SandboxMode, "claudeMemory", m.ClaudeMemory, "codexAgents", m.CodexAgents, "skills", len(m.Skills))
	for _, w := range m.Warnings {
		logger.Warn("machine agent settings file not used", "file", w.File, "code", w.Code, "detail", w.Detail)
	}
	if !ext.MCP {
		for _, s := range m.CodexMCPServers {
			if cliagent.CodexServerName(s) {
				logger.Info("Codex MCP server of this machine switched off in tasks (start the runner with --agent-mcp to "+
					"allow it)", "server", s)
			} else {
				logger.Warn("Codex MCP server name Codex does not accept: skipped", "server", s)
			}
		}
		if m.CodexConfigUnread {
			logger.Warn("the machine's Codex config.toml could not be read: Codex tasks fail until it is fixed or the " +
				"runner starts with --agent-mcp")
		}
	}
	return m
}
