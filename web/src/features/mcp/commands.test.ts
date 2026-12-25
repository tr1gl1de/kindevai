import { describe, expect, it } from "vitest";
import { claudeCommand, codexCommands, codexToml, genericJson } from "./commands";

const url = "https://panel.example.com/mcp";
const token = "kmcp_Ab-9_z";

describe("connection snippets (KIN-645)", () => {
  it("adds the server to Claude Code for every project of the user, the header after the address", () => {
    expect(claudeCommand(url, token)).toBe(
      "claude mcp add --transport http --scope user kindevai 'https://panel.example.com/mcp' --header 'Authorization: Bearer kmcp_Ab-9_z'",
    );
  });

  it("keeps the token in an environment variable for Codex", () => {
    expect(codexCommands(url, token)).toBe(
      "export KINDEVAI_MCP_TOKEN='kmcp_Ab-9_z'\ncodex mcp add kindevai --url 'https://panel.example.com/mcp' --bearer-token-env-var KINDEVAI_MCP_TOKEN",
    );
    expect(codexToml(url)).toBe(
      '[mcp_servers.kindevai]\nurl = "https://panel.example.com/mcp"\nbearer_token_env_var = "KINDEVAI_MCP_TOKEN"',
    );
  });

  it("gives other clients the standard mcpServers fragment", () => {
    expect(JSON.parse(genericJson(url, token))).toEqual({
      mcpServers: { kindevai: { type: "http", url, headers: { Authorization: `Bearer ${token}` } } },
    });
  });

  it("quotes a hostile address for the shell", () => {
    expect(claudeCommand("https://x/'$(id)", token)).toContain("'https://x/'\\''$(id)'");
    expect(codexCommands("https://x/a'b", token)).toContain("--url 'https://x/a'\\''b'");
  });
});
