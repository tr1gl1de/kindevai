// KIN-645: the texts a person copies to connect a coding agent. Syntax as documented on 2026-12-25: Claude Code
// (code.claude.com/docs/en/mcp), Codex (learn.chatgpt.com/docs/extend/mcp, openai/codex codex-rs/cli/src/mcp_cmd.rs).

export const SERVER_NAME = "kindevai";
export const TOKEN_VARIABLE = "KINDEVAI_MCP_TOKEN";
/** Stands where the value would be for a token made earlier: it cannot be read again. */
export const TOKEN_PLACEHOLDER = "YOUR_TOKEN";

/** One word of a POSIX shell, whatever it holds. */
const quote = (s: string) => `'${s.replaceAll("'", `'\\''`)}'`;
const bearer = (token: string) => `Authorization: Bearer ${token}`;

/** `--header` takes several values, so it stands after the name and the address. User scope: every folder, not the repository. */
export const claudeCommand = (url: string, token: string) =>
  `claude mcp add --transport http --scope user ${SERVER_NAME} ${quote(url)} --header ${quote(bearer(token))}`;

/** Codex reads the token from a variable, so its configuration never holds it. */
export const codexCommands = (url: string, token: string) =>
  `export ${TOKEN_VARIABLE}=${quote(token)}\ncodex mcp add ${SERVER_NAME} --url ${quote(url)} --bearer-token-env-var ${TOKEN_VARIABLE}`;

/** A JSON string is a valid TOML basic string. */
export const codexToml = (url: string) =>
  `[mcp_servers.${SERVER_NAME}]\nurl = ${JSON.stringify(url)}\nbearer_token_env_var = "${TOKEN_VARIABLE}"`;

export const authorizationHeader = bearer;

export const genericJson = (url: string, token: string) =>
  JSON.stringify({ mcpServers: { [SERVER_NAME]: { type: "http", url, headers: { Authorization: `Bearer ${token}` } } } }, null, 2);
