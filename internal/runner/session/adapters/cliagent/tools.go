//go:build unix

package cliagent

import (
	"encoding/json"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The panel's tools (KIN-648): the CLI is given one remote MCP server for the run, limited to the listed tools. Checked
// with Claude Code 2.1.358 and Codex 0.180.0 against a local stub server:
//
//   - Claude: the server is an inline --mcp-config whose Authorization header names the environment variable, so
//     neither argv nor a file holds the token; --strict-mcp-config stays. --allowedTools permits the listed tools; any
//     other tool of the server is denied in print mode, read-only's denied tools stay denied.
//   - Codex: -c overrides of mcp_servers.<name>. exec cancels a call that would ask for approval (every tool not marked
//     read-only), so the listed tools are approved; enabled_tools hides the others. The MCP client runs outside
//     --sandbox read-only, which keeps the model's shell without network; the shell gets no *TOKEN* variable.
//
// Both send the requests through HTTP_PROXY/HTTPS_PROXY, as in the strict egress sandbox.

// panelServer is the MCP server's name in the CLI: unlikely to be one of the operator's own.
const panelServer = "kindevai_panel"

// panelTokenEnv is the variable of the CLI's environment that carries the run's token.
const panelTokenEnv = "KINDEVAI_MCP_TOKEN" //nolint:gosec // G101: the variable's name, not a credential

// claudePanelConfig is the --mcp-config value of the panel's server; alwaysLoad keeps its tools out of the tool
// search, which would cost a turn.
func claudePanelConfig(t *domain.PanelTools) string {
	type server struct {
		Type       string            `json:"type"`
		URL        string            `json:"url"`
		Headers    map[string]string `json:"headers"`
		AlwaysLoad bool              `json:"alwaysLoad"`
	}
	b, _ := json.Marshal(map[string]map[string]server{"mcpServers": {panelServer: {Type: "http", URL: t.URL,
		Headers: map[string]string{"Authorization": "Bearer ${" + panelTokenEnv + "}"}, AlwaysLoad: true}}})
	return string(b)
}

func claudePanelAllowed(t *domain.PanelTools) string {
	names := make([]string, len(t.Names))
	for i, n := range t.Names {
		names[i] = "mcp__" + panelServer + "__" + n
	}
	return strings.Join(names, ",")
}

func codexPanelArgs(t *domain.PanelTools) []string {
	names := make([]string, len(t.Names))
	for i, n := range t.Names {
		names[i] = tomlString(n)
	}
	const key = "mcp_servers." + panelServer + "."
	return []string{
		"-c", key + "url=" + tomlString(t.URL),
		"-c", key + "bearer_token_env_var=" + tomlString(panelTokenEnv),
		"-c", key + "enabled_tools=[" + strings.Join(names, ",") + "]",
		"-c", key + `default_tools_approval_mode="approve"`,
		"-c", "shell_environment_policy.ignore_default_excludes=false",
	}
}
