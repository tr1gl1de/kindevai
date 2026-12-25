//go:build unix

package cliagent

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// What a CLI run loads besides the platform's own arguments (KIN-437), checked against Claude Code 2.1.348 and Codex
// 0.178.0 with a fake API that records the request:
//
//   - Claude with `--setting-sources user` loads the machine's ~/.claude/CLAUDE.md, ~/.claude/rules and
//     ~/.claude/skills but none of the repository's CLAUDE.md, .claude/rules, skills or agents. The repository's
//     CLAUDE.md and rules come in as copies in the attempt's state directory, added with
//     CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1 (never the worktree itself), and its skills as a plugin of
//     sanitised copies (repocopy.go). Its .claude/agents/*.md come in the same plugin (KIN-449), as "repo:<name>",
//     keeping only name, description, model and color: a subagent inherits the session's effective rules. Not in
//     read-only, where the Task tool is denied.
//   - Codex loads AGENTS.md and skills (.codex/skills, .agents/skills) of the repository and of CODEX_HOME by itself;
//     an untrusted project's .codex/config.toml and its MCP servers are ignored, the machine's MCP servers start.
//   - Hooks and MCP servers: the machine's only, when the runner's operator opted in (Config.Extensions) and the floor
//     allows (domain.AgentExtensions.For: never in read-only). Claude gets `disableAllHooks:false` and
//     `--mcp-config ~/.claude.json` (the operator's user-scope servers, by path; --strict-mcp-config keeps every
//     other source out, the repository's .mcp.json included); Codex gets `-c features.hooks=false` and every machine
//     server `-c mcp_servers.<name>.enabled=false` when they are off.
//   - Codex loads a project's .codex/config.toml (its MCP servers, which start on the host, and its execpolicy
//     .codex/rules, whose allow lets a command out of Codex's sandbox, read-only included) only when the `projects`
//     table of its config.toml trusts the worktree's path or its main clone (KIN-426, checked with 0.178.0; notify,
//     profile(s) and model_provider(s) of a project are ignored even then). Every run has a CODEX_HOME of its own whose
//     config.toml has no such table (codexhome.go), and Codex.Args names the worktree untrusted as a second layer.

// ClaudeMemoryEnv makes Claude Code load CLAUDE.md and .claude/rules of its added directories: the copy of the
// repository's (MemoryDirName).
const ClaudeMemoryEnv = "CLAUDE_CODE_ADDITIONAL_DIRECTORIES_CLAUDE_MD=1"

// ClaudeMCPConfig is the operator's Claude MCP configuration relative to HOME: its top-level mcpServers are the
// user-scope servers (`claude mcp add --scope user`).
const ClaudeMCPConfig = ".claude.json"

// SkillsPluginDir is the directory, in the attempt's state directory, of the repository's skills (and agents, KIN-449)
// as a Claude plugin.
const SkillsPluginDir = "repo-skills"

// skillsPluginName is the plugin's name: its skills and agents are "repo:<name>" to Claude.
const skillsPluginName = "repo"

// Bounds of the repository's skills copied into the plugin and of a rule file hashed.
const (
	maxRepoSkills     = 64
	maxSkillBytes     = 8 << 20 // all skills together
	maxSkillDepth     = 4
	maxRuleFileHashed = 1 << 20
	maxRulesListed    = 256 // rules files looked at per directory tree
)

var (
	skillNameRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	codexServerRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	codexMemories   = []string{"AGENTS.md", "AGENTS.override.md"}
	codexSkillsDirs = []string{".codex/skills", ".agents/skills"}
)

// extensions sets what the CLI loads besides its user settings (see above) on req for permission mode p.
func (a *Adapter) extensions(req *domain.AgentRequest, p domain.Permissions, home string, machine domain.MachineRules) error {
	req.Ext = a.Config.Extensions.For(p)
	if req.Chat { // KIN-654: what a chat turn may call is fixed, the operator's own MCP servers are not part of it
		req.Ext.MCP = false
	}
	req.MCPConfig, req.CodexMCPServers = "", nil
	switch a.Dialect.Name() {
	case domain.AgentClaude:
		if req.Ext.MCP && isRegular(filepath.Join(home, ClaudeMCPConfig)) {
			req.MCPConfig = filepath.Join(home, ClaudeMCPConfig)
		}
	case domain.AgentCodex:
		if wd, err := filepath.EvalSymlinks(req.Workdir); err == nil {
			req.WorkdirResolved = wd
		}
		// Codex reads AGENTS.md itself and follows a symlink: one that leaves the worktree (~/.aws/credentials) would
		// put a file of the host into the agent's context, so the run is refused.
		for _, m := range codexMemories {
			if escapes(req.Workdir, m) {
				return fmt.Errorf("%w: the repository's %s is a symbolic link out of the worktree", domain.ErrInvalidAgentRequest, m)
			}
		}
		if !req.Ext.MCP {
			if machine.CodexConfigUnread {
				return fmt.Errorf("%w: the machine's Codex config.toml could not be read, so its MCP servers cannot be "+
					"switched off (fix it, or start the runner with --agent-mcp)", domain.ErrInvalidAgentRequest)
			}
			for _, s := range machine.CodexMCPServers {
				if CodexServerName(s) {
					req.CodexMCPServers = append(req.CodexMCPServers, s)
				}
			}
		}
	}
	return nil
}

// CodexServerName reports whether Codex can have an MCP server of that name (0.178.0 does not start one with other
// characters), so that the runner can switch it off with -c mcp_servers.<name>.enabled=false.
func CodexServerName(s string) bool { return codexServerRe.MatchString(s) }

// escapes reports whether workdir/rel is a symlink that does not resolve inside workdir (a dangling one included).
func escapes(workdir, rel string) bool {
	p := filepath.Join(workdir, rel)
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	r, err := filepath.EvalSymlinks(p)
	wd, werr := filepath.EvalSymlinks(workdir)
	return err != nil || werr != nil || !domain.Within(r, wd)
}

// otherMemory reports whether a directory the CLI gets besides the repository's memory (attachments, copies of
// other repositories, the outbox) has a CLAUDE.md of its own at its top: ClaudeMemoryEnv would load it too.
func otherMemory(req domain.AgentRequest) bool {
	return slices.ContainsFunc(append(append(slices.Clone(req.AddDirs), req.ReadDirs...), req.Outputs), hasMemory)
}

func hasMemory(dir string) bool {
	if dir == "" {
		return false
	}
	for _, n := range []string{"CLAUDE.md", "CLAUDE.local.md", ".claude"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
			return true
		}
		// a case-insensitive file system would match other spellings; checked by name only
	}
	return false
}

func isRegular(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// ruleFiles lists the files the CLI loads as rules for req (names and hashes, never content): the repository's and
// the machine's memory, rules, skills and settings, and the operator's MCP configuration when it is passed.
func ruleFiles(agent string, req domain.AgentRequest, home, codexHome string) domain.RuleFiles {
	var out domain.RuleFiles
	repo := func(kind, rel string) {
		if sum, ok := hashFile(filepath.Join(req.Workdir, rel), false); ok {
			out.Add(domain.RuleFile{Source: domain.SourceRepository, Kind: kind, Path: rel, SHA256: sum})
		}
	}
	mach := func(kind, dir, shown, rel string) {
		if sum, ok := hashFile(filepath.Join(dir, rel), true); ok {
			out.Add(domain.RuleFile{Source: domain.SourceMachine, Kind: kind, Path: shown + "/" + filepath.ToSlash(rel), SHA256: sum})
		}
	}
	for _, d := range req.Repo.Files { // the repository's settings: their effective rules apply (KIN-424)
		if agent == domain.AgentClaude && d.Path == domain.RepoClaudeSettings || agent == domain.AgentCodex && d.Path == domain.RepoCodexConfig {
			out.Add(domain.RuleFile{Source: domain.SourceRepository, Kind: domain.RuleSettings, Path: d.Path, SHA256: d.SHA256})
		}
	}
	if agent == domain.AgentClaude {
		for _, f := range req.Copied { // what was copied for the CLI (memory, rules, skills), or why not
			out.Add(f)
		}
		mach(domain.RuleMemory, home, "~", ".claude/CLAUDE.md")
		for _, r := range listTree(home, ".claude/rules", true, ".md") {
			mach(domain.RuleRule, home, "~", r)
		}
		for _, s := range machineSkills(filepath.Join(home, ".claude/skills")) {
			mach(domain.RuleSkill, home, "~", ".claude/skills/"+s+"/SKILL.md")
		}
		mach(domain.RuleSettings, home, "~", domain.MachineClaudeSettings)
		if req.MCPConfig != "" {
			mach(domain.RuleMCP, home, "~", ClaudeMCPConfig)
		}
		return out
	}
	for _, m := range codexMemories {
		repo(domain.RuleMemory, m)
	}
	for _, d := range codexSkillsDirs {
		for _, s := range repoSkills(req.Workdir, d) {
			repo(domain.RuleSkill, d+"/"+s+"/SKILL.md")
		}
	}
	shown := "$CODEX_HOME"
	if rel, err := filepath.Rel(home, codexHome); err == nil && filepath.IsLocal(rel) {
		shown = "~/" + filepath.ToSlash(rel)
	}
	for _, m := range codexMemories {
		mach(domain.RuleMemory, codexHome, shown, m)
	}
	for _, s := range machineSkills(filepath.Join(codexHome, "skills")) {
		mach(domain.RuleSkill, codexHome, shown, "skills/"+s+"/SKILL.md")
	}
	mach(domain.RuleSettings, codexHome, shown, domain.MachineCodexConfig)
	return out
}

// hashFile is the SHA-256 of a regular file (a symlink is followed only when follow: the machine's files are the
// operator's, the repository's are not) and whether there is one; a file over maxRuleFileHashed has no hash.
func hashFile(p string, follow bool) (string, bool) {
	stat := os.Lstat
	if follow {
		stat = os.Stat
	}
	fi, err := stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	if fi.Size() > maxRuleFileHashed {
		return "", true
	}
	f, err := os.Open(p) //nolint:gosec // G304: a rules file the CLI loads
	if err != nil {
		return "", true
	}
	defer f.Close()
	h := sha256.New()
	if n, err := io.Copy(h, io.LimitReader(f, maxRuleFileHashed+1)); err != nil || n > maxRuleFileHashed {
		return "", true
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// listTree lists the files with suffix below root/rel (relative to root, slash-separated, sorted), bounded; symlinks
// are followed only when follow (otherwise a symlink with the suffix is listed, never entered).
func listTree(root, rel string, follow bool, suffix string) []string {
	var out []string
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		entries, err := os.ReadDir(filepath.Join(root, rel))
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(out) >= maxRulesListed {
				return
			}
			p := filepath.Join(rel, e.Name())
			t := e.Type()
			if t&fs.ModeSymlink != 0 && follow {
				if fi, err := os.Stat(filepath.Join(root, p)); err == nil {
					t = fi.Mode().Type()
				}
			}
			switch {
			case t.IsDir() && depth < maxSkillDepth:
				walk(p, depth+1)
			case (t.IsRegular() || t&fs.ModeSymlink != 0) && strings.HasSuffix(e.Name(), suffix):
				// a symlink not followed is listed too: the reader refuses it and says so
				out = append(out, filepath.ToSlash(p))
			}
		}
	}
	walk(rel, 0)
	return out
}

// repoSkills are the names of the repository's skills under workdir/rel: directories (not symlinks) with a regular
// SKILL.md, bounded.
func repoSkills(workdir, rel string) []string {
	entries, err := os.ReadDir(filepath.Join(workdir, rel))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if len(out) == maxRepoSkills {
			break
		}
		if !e.IsDir() || !skillNameRe.MatchString(e.Name()) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(workdir, rel, e.Name(), "SKILL.md")); err == nil && fi.Mode().IsRegular() {
			out = append(out, e.Name())
		}
	}
	return out
}

// machineSkills are the names of the operator's skills in dir with a SKILL.md (symlinks followed), bounded.
func machineSkills(dir string) []string {
	var out []string
	for _, s := range skillDirs(dir) {
		if skillNameRe.MatchString(s) && isRegular(filepath.Join(dir, s, "SKILL.md")) {
			out = append(out, s)
		}
	}
	return out
}
