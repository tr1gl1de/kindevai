# Connect your agent through MCP

Claude Code, Codex and any other MCP client can work with your Kindevai tasks with a token of yours. The HTTP API
behind the screen is described in [MCP tokens — HTTP API contract](https://github.com/tr1gl1de/kindevai/blob/dev/docs/guide/mcp-api.md).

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
Changing or removing your password and "end other sessions" delete your tokens too. A token never gives more than
you may do now, and its requests are limited in rate and in how many run at once.

## What your agent can do { #tools }

The panel offers 26 operations. A read-only token gets the first group only; the other group needs a token with actions.

| Token | Operations |
|---|---|
| Any | `list_projects`, `list_tasks`, `get_task`, `get_task_messages`, `list_running`, `list_waiting`: your projects, tasks, their state and chats, what runs and what waits for a person |
| Any | `tracker_task`, `tracker_search`, `tracker_list`, `tracker_article`: tasks in the built-in board or the linked YouTrack project, and its Knowledge Base |
| Actions | `create_task`, `send_message`, `answer_question` (simple plans only), `stop_task`, `continue_task` |
| Actions | `tracker_create`, `tracker_comment`, `tracker_set_stage` (a stage that closes a task is refused), `start_task` |
| Actions | `raise_task`, `pin_task`, `unpin_task`: the order of the queue (Owner or project manager) |
| Any | `get_project_chat`: the project's chat with the orchestrator, for the Owner and project admins |
| Any | `list_artifacts`, `read_artifact`: files agents returned for a task or, for the Owner and project admins, for the project. Text of up to 1 MiB is read in parts; `GET /mcp/artifacts/<id>` with the same token downloads a file. Secrets in text are masked either way; longer text is only in the panel |
| Actions | `ask_project`: ask that chat in free text; every change it proposes waits for a person's confirmation in the panel |

Limits to know: a text file read or downloaded over MCP comes with secrets masked; text over 1 MiB or not in UTF-8 is
refused (`403` on download; download it in the panel). A change asked for in a message sent over MCP always waits for a person's tap
in the panel; only a [report](orchestrator.md#reports), which changes nothing, may start by itself. Such a message is never read as a
[command](orchestrator.md#commands), and it carries no files.

## What it cannot do { #cannot }

No operation merges into `main` or `dev` or confirms a merge, approves a plan, answers a confirmation, changes rights,
members, secrets, machines, integrations or settings, or creates tokens. These stay in the panel. A token acts as you, so it
reads what you see; what only some people see in YouTrack comes marked `restricted`: do not copy it where others read. What
your agent writes is marked `[via MCP: <token name>]` and every call is in the [audit log](security.md#mcp).
