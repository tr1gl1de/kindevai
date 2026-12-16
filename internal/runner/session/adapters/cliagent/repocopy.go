//go:build unix

package cliagent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The repository's rules for Claude are copies in the attempt's state directory (KIN-437 review), never the worktree
// itself as an added directory: an added directory brings more than CLAUDE.md along (its settings files are watched,
// a later CLI may read its skills or plugins). Only regular files are read — a symlink (CLAUDE.md -> ~/.aws/credentials)
// is never followed, it is reported as not applied — each bounded, and what is copied is neutralised: memory cannot
// import other files, a skill has no hooks, tool grants or shell injections, and no scripts or executables come along.

// MemoryDirName is the directory, in the attempt's state directory, of the copy of the repository's CLAUDE.md and rules.
const MemoryDirName = "repo-memory"

// Bounds of the copies.
const (
	maxRepoFile     = 256 << 10 // one memory, rule or skill file
	maxMemoryFiles  = 64
	maxMemoryBytes  = 2 << 20
	maxSkillSibling = 32 // text files besides SKILL.md per skill
	maxRepoAgents   = 32 // .claude/agents/*.md (KIN-449)
	maxAgentBytes   = 2 << 20
	maxAgentEntries = 1024 // entries of .claude/agents looked at
	agentBatch      = 64
)

// skillTextExts are the siblings of a SKILL.md that are copied: text the skill refers to, nothing that runs.
var skillTextExts = []string{".md", ".markdown", ".txt"}

// copier copies the repository's files into dst within a byte budget and records what it did.
type copier struct {
	workdir, dst string
	files, bytes int
	out          []domain.RuleFile
}

// copyFile copies workdir/rel to dst/to (transformed; the transform may return a status for the record, such as
// RuleTruncated), recording it as kind; a file that is not regular, larger
// than maxRepoFile or past the budget is recorded with why and not copied. It reports whether the file was copied.
func (c *copier) copyFile(kind, rel, to string, transform func([]byte) ([]byte, string)) (bool, error) {
	rec := domain.RuleFile{Source: domain.SourceRepository, Kind: kind, Path: rel}
	b, status := readRepoFile(filepath.Join(c.workdir, rel), maxRepoFile)
	if status == "" && !plainPath(c.workdir, rel) { // a symlinked directory on the way (.claude -> ~/.aws)
		b, status = nil, domain.RuleNotRegular
	}
	switch {
	case status == "" && (c.files <= 0 || len(b) > c.bytes):
		status = domain.RuleOverLimit
	case status == "notfound":
		return false, nil
	}
	if status != "" {
		rec.Status = status
		c.out = append(c.out, rec)
		return false, nil
	}
	sum := sha256.Sum256(b)
	rec.SHA256 = hex.EncodeToString(sum[:])
	if transform != nil {
		b, rec.Status = transform(b)
	}
	p := filepath.Join(c.dst, filepath.FromSlash(to))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return false, fmt.Errorf("copying %s: %w", rel, err)
	}
	if err := os.WriteFile(p, b, 0o600); err != nil {
		return false, fmt.Errorf("copying %s: %w", rel, err)
	}
	c.files--
	c.bytes -= len(b)
	c.out = append(c.out, rec)
	return true, nil
}

// plainPath reports whether no directory between workdir and workdir/rel is a symlink: the file lies in the worktree
// itself.
func plainPath(workdir, rel string) bool {
	dir := workdir
	parts := strings.Split(filepath.ToSlash(filepath.Dir(rel)), "/")
	for _, part := range parts {
		if part == "." || part == "" {
			continue
		}
		if part == ".." {
			return false
		}
		dir = filepath.Join(dir, part)
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

// readRepoFile reads p if it is a regular file (never through a symlink) of at most max bytes; otherwise status says
// why not ("notfound" when there is nothing).
func readRepoFile(p string, max int) ([]byte, string) {
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "notfound"
	case err != nil || !fi.Mode().IsRegular():
		return nil, domain.RuleNotRegular
	case fi.Size() > int64(max):
		return nil, domain.RuleTooLarge
	}
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // G304: the repository's own file, no symlink
	if err != nil {
		return nil, domain.RuleNotRegular
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() { // replaced since the Lstat
		return nil, domain.RuleNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	switch {
	case err != nil:
		return nil, domain.RuleNotRegular
	case len(b) > max:
		return nil, domain.RuleTooLarge
	}
	return b, ""
}

// BuildMemoryDir copies the repository's CLAUDE.md, .claude/CLAUDE.md and .claude/rules/**/*.md into dst (memory
// that cannot import other files) and reports what it did; dst is removed when nothing was copied (ok false).
func BuildMemoryDir(workdir, dst string) (ok bool, files []domain.RuleFile, err error) {
	if err := os.RemoveAll(dst); err != nil {
		return false, nil, fmt.Errorf("clearing the repository's memory copy: %w", err)
	}
	c := &copier{workdir: workdir, dst: dst, files: maxMemoryFiles, bytes: maxMemoryBytes}
	n := 0
	for _, m := range []string{"CLAUDE.md", ".claude/CLAUDE.md"} {
		copied, err := c.copyFile(domain.RuleMemory, m, m, neutralised)
		if err != nil {
			return false, c.out, err
		}
		if copied {
			n++
		}
	}
	for _, r := range listTree(workdir, ".claude/rules", false, ".md") {
		copied, err := c.copyFile(domain.RuleRule, r, r, neutralised)
		if err != nil {
			return false, c.out, err
		}
		if copied {
			n++
		}
	}
	if n == 0 {
		_ = os.RemoveAll(dst)
	}
	return n > 0, c.out, nil
}

// BuildSkillsPlugin makes dst a Claude Code plugin of the repository's skills under workdir/.claude/skills: each
// SKILL.md sanitised (domain.SanitiseSkill: no hooks, no tool grants, no shell injection) and its text siblings
// (.md, .markdown, .txt; no scripts/ directory, nothing executable, no symlink). With agents, the repository's
// .claude/agents/*.md come along too (KIN-449), sanitised (domain.SanitiseAgentReport: name, description and color
// only; model always "inherit"). Skills are written under dst/skills and agents under dst/agents only, so a skill's file
// (a skill named "agents" included) never becomes an agent and an agent never overwrites a skill. The plugin has
// nothing else — no hooks, MCP servers or commands. dst is removed when there is no skill and no agent (ok false).
func BuildSkillsPlugin(workdir, dst string, opts PluginOptions) (ok bool, files []domain.RuleFile, err error) {
	if err := os.RemoveAll(dst); err != nil {
		return false, nil, fmt.Errorf("clearing the skills plugin: %w", err)
	}
	c := &copier{workdir: workdir, dst: filepath.Join(dst, "skills"), files: maxRepoSkills * (1 + maxSkillSibling),
		bytes: maxSkillBytes}
	n := 0
	for _, name := range repoSkills(workdir, ".claude/skills") {
		rel := ".claude/skills/" + name
		copied, err := c.copyFile(domain.RuleSkill, rel+"/SKILL.md", name+"/SKILL.md",
			func(b []byte) ([]byte, string) { return domain.SanitiseSkill(name, b), "" })
		if err != nil {
			return false, c.out, err
		}
		if !copied {
			continue
		}
		n++
		siblings := 0
		for _, f := range skillTexts(workdir, rel) {
			if siblings == maxSkillSibling {
				break
			}
			before := len(c.out)
			if _, err := c.copyFile(domain.RuleSkill, rel+"/"+f, name+"/"+f, func(b []byte) ([]byte, string) {
				return domain.NeutraliseImports(domain.NoShellInjection(b)), ""
			}); err != nil {
				return false, c.out, err
			}
			c.out = c.out[:before] // a sibling is part of its skill: only SKILL.md is reported
			siblings++
		}
	}
	out := c.out
	if opts.Agents {
		a := &copier{workdir: workdir, dst: filepath.Join(dst, "agents"), files: maxRepoAgents, bytes: maxAgentBytes}
		for _, name := range repoAgents(workdir) {
			copied, err := a.copyFile(domain.RuleAgent, repoAgentsDir+"/"+name+".md", name+".md",
				func(b []byte) ([]byte, string) {
					out, cut := domain.SanitiseAgentReport(name, b)
					if cut {
						return out, domain.RuleTruncated
					}
					return out, ""
				})
			if err != nil {
				return false, append(out, a.out...), err
			}
			if copied {
				n++
			}
		}
		out = append(out, a.out...)
	}
	if n == 0 {
		_ = os.RemoveAll(dst)
		return false, out, nil
	}
	if err := os.MkdirAll(filepath.Join(dst, ".claude-plugin"), 0o700); err != nil {
		return false, out, fmt.Errorf("creating the skills plugin: %w", err)
	}
	manifest, _ := json.Marshal(map[string]string{"name": skillsPluginName,
		"description": "The repository's skills and agents, copied by the kindevai runner without hooks, tool grants, " +
			"MCP servers or scripts"})
	if err := os.WriteFile(filepath.Join(dst, ".claude-plugin", "plugin.json"), manifest, 0o600); err != nil {
		return false, out, fmt.Errorf("creating the skills plugin: %w", err)
	}
	return true, out, nil
}

// PluginOptions say what BuildSkillsPlugin adds besides the skills: the repository's agents (not in read-only).
type PluginOptions struct {
	Agents bool
}

// neutralised is a memory or rule file that cannot import other files or run commands.
func neutralised(b []byte) ([]byte, string) {
	return domain.NeutraliseImports(domain.NoShellInjection(b)), ""
}

// repoAgentsDir holds the repository's agents.
const repoAgentsDir = ".claude/agents"

// repoAgents are the names (without .md) of the entries of workdir/.claude/agents that may be agents: a name
// domain.AgentNameRe accepts, a regular file or a symlink (which the copier refuses and reports); subdirectories are
// not looked into. The directory is read in batches up to maxAgentEntries entries; the names are sorted and then cut
// at twice maxRepoAgents (so that the ones past maxRepoAgents are reported), so which ones are kept does not depend on
// the directory's order.
func repoAgents(workdir string) []string {
	d, err := os.Open(filepath.Join(workdir, repoAgentsDir)) //nolint:gosec // G304: the worktree's directory; plainPath guards the copy
	if err != nil {
		return nil
	}
	defer d.Close()
	var out []string
	for seen := 0; seen < maxAgentEntries; {
		entries, err := d.ReadDir(min(agentBatch, maxAgentEntries-seen))
		for _, e := range entries {
			seen++
			base, ok := strings.CutSuffix(e.Name(), ".md")
			if ok && domain.AgentNameRe.MatchString(base) && !e.IsDir() {
				out = append(out, base)
			}
		}
		if err != nil || len(entries) == 0 {
			break
		}
	}
	slices.Sort(out)
	return out[:min(len(out), 2*maxRepoAgents)]
}

// skillTexts are a skill's text files besides SKILL.md (relative to the skill, sorted): regular, not executable, not
// under a scripts directory, never through a symlink.
func skillTexts(workdir, rel string) []string {
	var out []string
	for _, f := range listTree(workdir, rel, false, "") {
		f = strings.TrimPrefix(f, rel+"/")
		if f == "SKILL.md" || slices.Contains(strings.Split(f, "/"), "scripts") ||
			!slices.Contains(skillTextExts, strings.ToLower(filepath.Ext(f))) {
			continue
		}
		fi, err := os.Lstat(filepath.Join(workdir, rel, f))
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 != 0 {
			continue
		}
		out = append(out, f)
	}
	return out
}
