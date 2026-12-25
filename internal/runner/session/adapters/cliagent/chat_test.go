//go:build unix

package cliagent

import (
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// KIN-654: a chat turn reads untrusted text, so it has a fixed list of built-in tools (Claude), not only a list of
// denied ones: nothing that sends messages, schedules, starts agents or workflows is there to call.
func TestClaudeChatHasOnlyTheReadingTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putFile(t, f.home, ClaudeMCPConfig, `{"mcpServers":{"mine":{"command":"x"}}}`)
	a := f.adapter(Claude{})
	a.Config.Extensions = domain.AgentExtensions{MCP: true}
	req := f.request(domain.AgentClaude)
	req.Chat, req.Tools = true, panelTools()
	argv := args(t, a, req, domain.PermissionsReadOnly)
	if !hasPair(argv, "--tools", "Read,Glob,Grep") || !hasPair(argv, "--permission-mode", "default") ||
		!slices.Contains(argv, "--disable-slash-commands") || !slices.Contains(argv, "--no-chrome") ||
		!hasPair(argv, "--disallowedTools", readOnlyDenied+",mcp__claude-artifacts") {
		t.Fatalf("argv = %q", argv)
	}
	if strings.Contains(strings.Join(argv, " "), f.home) {
		t.Fatalf("the operator's MCP servers are not part of a chat turn: %q", argv)
	}
	// A reviewer is read-only too, but keeps its tools.
	req.Chat = false
	if argv := args(t, a, req, domain.PermissionsReadOnly); slices.Contains(argv, "--tools") {
		t.Fatalf("reviewer argv = %q", argv)
	}
}

// KIN-654: Codex has no list of allowed tools, so a chat turn switches off what the installed version knows of: agents,
// messages between them, apps, plugins, the web.
func TestCodexChatSwitchesOffWhatReachesOut(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	features := "apps stable true\nmulti_agent deprecated true\nmulti_agent_v2 stable false\nshell_tool stable true\ngoals stable true"
	req := f.request(domain.AgentCodex)
	req.Chat = true
	argv := args(t, f.adapter(Codex{}, "FAKE_FEATURES="+features), req, domain.PermissionsReadOnly)
	for _, want := range []string{`web_search="disabled"`, "features.apps=false", "features.multi_agent=false",
		"features.multi_agent_v2=false", "features.goals=false", "agents.enabled=false", "features.shell_tool=false"} {
		if !hasPair(argv, "-c", want) {
			t.Fatalf("missing %s: %q", want, argv)
		}
	}
	// A key this version does not know would fail the run.
	for _, bad := range []string{"features.browser_use=false", "features.unified_exec=false"} {
		if hasPair(argv, "-c", bad) {
			t.Fatalf("unexpected %s: %q", bad, argv)
		}
	}
}

// KIN-654: without knowing what the CLI can do, a chat turn does not run.
func TestCodexChatFailsClosed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	req := f.request(domain.AgentCodex)
	req.Chat = true
	if _, err := f.adapter(Codex{}, "FAKE_FEATURES_FAIL=1").Command(req, domain.PermissionsReadOnly); err == nil {
		t.Fatal("the run was built without the list of features")
	}
	// KIN-655: nor when its shell cannot be switched off: the shell reads the host's files, the CLI's login included.
	if _, err := f.adapter(Codex{}, "FAKE_FEATURES=apps stable true").Command(req, domain.PermissionsReadOnly); err == nil {
		t.Fatal("the run was built with a shell")
	}
}

// KIN-655: an operator's settings that widen what may be read are not loaded into a Claude chat turn; what its login
// needs is kept, the variables in the environment only.
func TestClaudeChatDoesNotLoadSettingsThatWidenReads(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		settings string
		isolated bool
	}{
		"none":                  {"", false},
		"no permissions":        {`{"model":"x","env":{"A":"b"}}`, false},
		"deny only":             {`{"permissions":{"deny":["Read(~/.ssh/**)"]}}`, false},
		"allow":                 {`{"env":{"K_TOKEN":"sk-secret"},"apiKeyHelper":"/bin/key","permissions":{"allow":["Read"]}}`, true},
		"additional dirs":       {`{"permissions":{"additionalDirectories":["/"]}}`, true},
		"unreadable as written": {`{"permissions":`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			if c.settings != "" {
				putFile(t, f.home, ".claude/settings.json", c.settings)
			}
			req := f.request(domain.AgentClaude)
			req.Chat = true
			cmd, err := f.adapter(Claude{}).Command(req, domain.PermissionsReadOnly)
			if err != nil {
				t.Fatal(err)
			}
			want := "user"
			if c.isolated {
				want = ""
			}
			if !hasPair(cmd.Args, "--setting-sources", want) {
				t.Fatalf("args = %q", cmd.Args)
			}
			if name == "allow" {
				line := strings.Join(cmd.Args, " ")
				if strings.Contains(line, "sk-secret") || !strings.Contains(line, `"apiKeyHelper":"/bin/key"`) ||
					!slices.Contains(cmd.Env, "K_TOKEN=sk-secret") {
					t.Fatalf("args = %q", cmd.Args)
				}
			}
		})
	}
}
