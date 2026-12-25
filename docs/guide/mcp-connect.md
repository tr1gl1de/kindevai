# Connect your agent through MCP

[Русский](mcp-connect.ru.md) · What an agent can and cannot do, and the limits: [MCP access](mcp.md)

Claude Code, Codex and any other MCP client can work with your Kindevai tasks with a token of yours. The HTTP API
behind the screen is described in [MCP tokens — HTTP API contract](mcp-api.md).

## 1. Create a token

In the panel open the user menu (your login, top right) → **MCP access**, then press **Create token**. The name is
filled in. Under **Customize** you can change the expiry (90 days by default), make the token read only, or limit it to
selected projects. Creating a token asks you to confirm it is you.

The value is shown **once**. Copy the ready text of your client before you close the block. A lost value cannot be read
again: revoke the token and create another.

The server address is `https://<your panel>/mcp`; the screen fills it in. The commands below show
`https://kindevai.example.com/mcp` and `YOUR_TOKEN`.

## 2. Connect the client

### Claude Code

```sh
claude mcp add --transport http --scope user kindevai 'https://kindevai.example.com/mcp' --header 'Authorization: Bearer YOUR_TOKEN'
```

`--scope user` makes the server available in every folder; Claude Code keeps the token in your user configuration.
Do not use `--scope project`: it writes the header into `.mcp.json` in the repository. Check with `claude mcp list`.
Source: [Claude Code, MCP](https://code.claude.com/docs/en/mcp).

### Codex

Codex reads the token from an environment variable, so its configuration does not hold it:

```sh
export KINDEVAI_MCP_TOKEN='YOUR_TOKEN'
codex mcp add kindevai --url 'https://kindevai.example.com/mcp' --bearer-token-env-var KINDEVAI_MCP_TOKEN
```

Or write it into `~/.codex/config.toml` yourself:

```toml
[mcp_servers.kindevai]
url = "https://kindevai.example.com/mcp"
bearer_token_env_var = "KINDEVAI_MCP_TOKEN"
```

`export` lasts for that terminal only: keep the variable in your shell profile or a secret manager. Sources:
[Codex, MCP](https://learn.chatgpt.com/docs/extend/mcp),
[`codex mcp add` options](https://github.com/openai/codex/blob/main/codex-rs/cli/src/mcp_cmd.rs).

### Another client

Any client that speaks MCP over Streamable HTTP needs the address and one header,
`Authorization: Bearer YOUR_TOKEN`. Many take this fragment:

```json
{
  "mcpServers": {
    "kindevai": {
      "type": "http",
      "url": "https://kindevai.example.com/mcp",
      "headers": { "Authorization": "Bearer YOUR_TOKEN" }
    }
  }
}
```

The names of the keys differ between clients: check its own documentation.

The commands are written for a POSIX shell (Linux, macOS, WSL). In PowerShell set the variable with
`$env:KINDEVAI_MCP_TOKEN = 'YOUR_TOKEN'`.

## 3. Revoke

**MCP access** lists your tokens with their last characters and last use. **Revoke** cuts access at once.
Changing or removing your password and "end other sessions" delete your tokens too. Requests of one token are
limited in rate and in how many run at once: see [the limits](mcp.md#rules).
