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
		"features.multi_agent_v2=false", "features.goals=false", "agents.enabled=false"} {
		if !hasPair(argv, "-c", want) {
			t.Fatalf("missing %s: %q", want, argv)
		}
	}
	// A key this version does not know would fail the run; the shell stays, as it is how Codex reads files.
	for _, bad := range []string{"features.browser_use=false", "features.shell_tool=false"} {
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
}
