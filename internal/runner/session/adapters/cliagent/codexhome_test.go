//go:build unix

package cliagent

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// AC (KIN-426 review): every Codex run gets its own CODEX_HOME in the attempt's state directory — the operator's
// config.toml without its `projects` table (no path is trusted, so no repository's .codex config or rules load, not by
// an exact path, an ancestor or a main clone), links to the login and the operator's own rules, a sessions directory of
// its own (KIN-455), and their hooks.json only when the operator opted in. Nothing of it lies in the worktree.
func TestCodexRunsWithTheAttemptsOwnHome(t *testing.T) {
	t.Parallel()
	for _, hooks := range []bool{false, true} {
		f := newFixture(t)
		op := filepath.Join(f.home, ".codex")
		putFile(t, op, "config.toml", "model = \"gpt-5\"\n[projects.\""+f.workdir+"\"]\ntrust_level = \"trusted\"\n"+
			"[projects.\"/\"]\ntrust_level = \"trusted\"\n[mcp_servers.docs]\ncommand = \"x\"\n")
		putFile(t, op, "auth.json", "{}")
		putFile(t, op, "AGENTS.md", "operator rules")
		putFile(t, op, "skills/s/SKILL.md", "---\nname: s\n---\n")
		putFile(t, op, "hooks.json", "{}")
		a := f.adapter(Codex{})
		a.Config.Extensions = domain.AgentExtensions{Hooks: hooks}
		g := &Agents{Adapters: map[string]*Adapter{domain.AgentCodex: a}}
		state := t.TempDir()
		cmd, err := g.Prepare(state, domain.AgentRequest{Agent: domain.AgentCodex, Workdir: f.workdir, Timeout: 60e9}, "p",
			domain.PermissionsSafe)
		if err != nil {
			t.Fatal(err)
		}
		own := filepath.Join(state, CodexHomeDir)
		if v := envValue(cmd.Env, "CODEX_HOME"); v != own {
			t.Fatalf("CODEX_HOME = %q, want %q", v, own)
		}
		b, err := os.ReadFile(filepath.Join(own, "config.toml")) //nolint:gosec // the test's own file
		if err != nil || strings.Contains(string(b), "projects") || !strings.Contains(string(b), "[mcp_servers.docs]") {
			t.Errorf("config.toml %q %v", b, err)
		}
		for _, n := range []string{"auth.json", "AGENTS.md", "skills"} {
			if l, err := os.Readlink(filepath.Join(own, n)); err != nil || l != filepath.Join(op, n) {
				t.Errorf("%s -> %q %v", n, l, err)
			}
		}
		// KIN-455: exactly these entries; the sessions are the attempt's own, a real directory, never a link.
		want := []string{"AGENTS.md", "auth.json", "config.toml", "sessions", "skills"}
		if hooks {
			want = []string{"AGENTS.md", "auth.json", "config.toml", "hooks.json", "sessions", "skills"}
		}
		if got := entries(t, own); !slices.Equal(got, want) {
			t.Errorf("hooks=%v: the attempt's home holds %v, want %v", hooks, got, want)
		}
		if fi, err := os.Lstat(filepath.Join(own, "sessions")); err != nil || !fi.IsDir() || len(entries(t, filepath.Join(own, "sessions"))) != 0 {
			t.Errorf("the attempt has no empty sessions directory of its own: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(own, "hooks.json")); (err == nil) != hooks {
			t.Errorf("hooks=%v: hooks.json %v", hooks, err)
		}
		// The operator's own files are still what the attempt reports as the machine's.
		if !slices.ContainsFunc(cmd.RuleFiles.Files, func(r domain.RuleFile) bool { return r.Path == "~/.codex/AGENTS.md" }) {
			t.Errorf("rule files %+v", cmd.RuleFiles)
		}
		if !strings.Contains(strings.Join(cmd.Args, " "), "mcp_servers.docs.enabled=false") {
			t.Errorf("args %q", cmd.Args)
		}
	}
}

// An operator config.toml the runner cannot read cannot be filtered: the run is refused rather than handed over.
func TestCodexRefusesAnUnreadableOperatorConfig(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putFile(t, f.home, ".codex/config.toml", "[projects\n")
	a := f.adapter(Codex{})
	a.Config.Extensions = domain.AgentExtensions{MCP: true} // the MCP check would refuse it too
	g := &Agents{Adapters: map[string]*Adapter{domain.AgentCodex: a}}
	_, err := g.Prepare(t.TempDir(), domain.AgentRequest{Agent: domain.AgentCodex, Workdir: f.workdir, Timeout: 60e9}, "p",
		domain.PermissionsSafe)
	if !errors.Is(err, domain.ErrInvalidAgentRequest) {
		t.Errorf("err = %v", err)
	}
}
