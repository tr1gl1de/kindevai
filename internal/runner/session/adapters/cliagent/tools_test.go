//go:build unix

package cliagent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

const runToken = "kmcp_run-token-0123456789"

func panelTools() *domain.PanelTools {
	return &domain.PanelTools{URL: "https://panel.example/mcp", Token: domain.NewSecret(runToken),
		Names: []string{"list_tasks", "create_task"}}
}

func toolsCommand(t *testing.T, f *fixture, d Dialect, p domain.Permissions, tools *domain.PanelTools) Command {
	t.Helper()
	req := f.request(d.Name())
	req.Tools = tools
	c, err := f.adapter(d).Command(req, p)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// KIN-648 AC: a read-only Claude run gets the panel's server and only the listed tools; the write, shell and network
// tools stay denied and no other MCP server is loaded. The token is in the environment only.
func TestClaudePanelTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putFile(t, f.home, ClaudeMCPConfig, `{"mcpServers":{"mine":{"command":"x"}}}`)
	c := toolsCommand(t, f, Claude{}, domain.PermissionsReadOnly, panelTools())
	argv := c.Args
	if !slices.Contains(argv, "--strict-mcp-config") || !hasPair(argv, "--disallowedTools", readOnlyDenied) ||
		!hasPair(argv, "--permission-mode", "default") ||
		!hasPair(argv, "--allowedTools", "mcp__kindevai_panel__list_tasks,mcp__kindevai_panel__create_task") {
		t.Fatalf("argv = %q", argv)
	}
	i := slices.Index(argv, "--mcp-config")
	if i < 0 || i+1 >= len(argv) || i+2 < len(argv) && !strings.HasPrefix(argv[i+2], "--") {
		t.Fatalf("one MCP configuration expected (the machine's stays out): %q", argv)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Type, URL string
			Headers   map[string]string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(argv[i+1]), &cfg); err != nil {
		t.Fatalf("%v: %s", err, argv[i+1])
	}
	s := cfg.MCPServers["kindevai_panel"]
	if len(cfg.MCPServers) != 1 || s.Type != "http" || s.URL != "https://panel.example/mcp" ||
		s.Headers["Authorization"] != "Bearer ${KINDEVAI_MCP_TOKEN}" {
		t.Fatalf("config = %+v", cfg)
	}
	if envValue(c.Env, "KINDEVAI_MCP_TOKEN") != runToken || strings.Contains(strings.Join(argv, " "), runToken) {
		t.Fatalf("the token belongs in the environment only: %q", argv)
	}
}

// KIN-648: with the operator's MCP opt-in their file stays, the panel's server is added to the same flag.
func TestClaudePanelToolsBesideTheOperatorsServers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	putFile(t, f.home, ClaudeMCPConfig, `{}`)
	a := f.adapter(Claude{})
	a.Config.Extensions = domain.AgentExtensions{MCP: true}
	req := f.request(domain.AgentClaude)
	req.Tools = panelTools()
	argv := args(t, a, req, domain.PermissionsSafe)
	i := slices.Index(argv, "--mcp-config")
	if i < 0 || !strings.HasSuffix(argv[i+1], ClaudeMCPConfig) || !strings.Contains(argv[i+2], "kindevai_panel") {
		t.Fatalf("argv = %q", argv)
	}
}

// KIN-648 AC: a read-only Codex run gets the server by -c overrides, limited to the listed tools and approved (exec
// cancels a tool call that would ask); the model's shell does not get the token.
func TestCodexPanelTools(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := toolsCommand(t, f, Codex{}, domain.PermissionsReadOnly, panelTools())
	for _, v := range []string{
		`mcp_servers.kindevai_panel.url="https://panel.example/mcp"`,
		`mcp_servers.kindevai_panel.bearer_token_env_var="KINDEVAI_MCP_TOKEN"`,
		`mcp_servers.kindevai_panel.enabled_tools=["list_tasks","create_task"]`,
		`mcp_servers.kindevai_panel.default_tools_approval_mode="approve"`,
		`shell_environment_policy.ignore_default_excludes=false`,
	} {
		if !hasPair(c.Args, "-c", v) {
			t.Errorf("no -c %s in %q", v, c.Args)
		}
	}
	if !hasPair(c.Args, "--sandbox", "read-only") || c.Args[len(c.Args)-1] != "-" {
		t.Fatalf("argv = %q", c.Args)
	}
	if envValue(c.Env, "KINDEVAI_MCP_TOKEN") != runToken || strings.Contains(strings.Join(c.Args, " "), runToken) {
		t.Fatalf("the token belongs in the environment only: %q", c.Args)
	}
}

// KIN-648 AC: without the field nothing changes.
func TestNoPanelToolsNoChange(t *testing.T) {
	t.Parallel()
	for _, d := range []Dialect{Claude{}, Codex{}} {
		f := newFixture(t)
		c := toolsCommand(t, f, d, domain.PermissionsReadOnly, nil)
		joined := strings.Join(append(append([]string{}, c.Args...), c.Env...), " ")
		for _, s := range []string{"kindevai_panel", "KINDEVAI_MCP_TOKEN", "--allowedTools", "--mcp-config", "shell_environment"} {
			if strings.Contains(joined, s) {
				t.Errorf("%s: %s without tools", d.Name(), s)
			}
		}
	}
}
