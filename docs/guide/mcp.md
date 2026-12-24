# MCP access for your coding agent

[Русская версия](mcp.ru.md) · [← README](../../README.md)

The panel is an [MCP](https://modelcontextprotocol.io) server: connect Claude Code, Codex or any MCP client and it
can look at your tasks and, if you allow it, work with them.

## Connect

1. Create an MCP token. Choose a name, **read only** or **read and actions**, all your projects or selected ones,
   and a lifetime (90 days by default, up to a year, or no expiry). You confirm the creation (step-up). The value is
   shown once; the panel keeps only its hash. Up to 20 tokens per user.
2. Add the server to your client with the token in the `Authorization: Bearer` header. The address is your panel's
   public address plus `/mcp`. Ready-to-paste variants are in [the API reference](mcp-api.md#connecting-a-client-for-the-screens-copy-paste-variants).

Use HTTPS (the `--public-url` of the panel): the token is a password to your tasks. Keep it out of repositories.

## What it can do

| Tool | Token | What it does |
|---|---|---|
| `list_projects` | any | projects the token sees |
| `list_tasks` | any | tasks of a project, newest first, by state, paged |
| `get_task` | any | state, steps, what waits for a person, open questions, pull request links |
| `get_task_messages` | any | the newest messages of the task's chat, plan discussion and notes |
| `create_task` | actions | a new task; nothing starts by itself |
| `send_message` | actions | a question, a note to the working agent or a message about the plan |
| `answer_question` | actions | pick an option of an agent's question (L0 and L1 plans only) |
| `stop_task`, `continue_task` | actions | pause a task and lift the pause |

A read-only token does not get the action tools at all.

## What it cannot do

No tool merges into `main` or `dev` or confirms a merge, approves a plan, answers a confirmation or a question of an
L2/L3 plan, changes rights, members, secrets, runners, integrations or settings, or creates tokens. These stay in
the panel.

## Rules

- Changing or removing your password and "end other sessions" delete your tokens too: create new ones afterwards.
- A token never gives more than its owner may do **now**: losing a project, being disabled or a password reset takes
  effect at the next call. Disabling an account, resetting its password and recovering the Owner account delete its
  tokens. Revoking a token works at once.
- What a client writes (titles, descriptions, messages) is stored like your own words, marked
  `[via MCP: <token name>]`, and treated by agents as untrusted data. It does not widen rights or autonomy.
- Text coming back is masked like the rest of the panel's outgoing text (secrets are replaced), long strings are cut
  and lists are paged.
- Limits: 30 requests at once and then one every 2 seconds per token, 60 and then one a second for all your tokens
  together, 2 requests of a token in progress; 64 KiB per request; maintenance mode refuses
  actions but serves reads.
- Tool calls are in the audit log: who, which token, which tool, which task — never the arguments. Every action is
  recorded before it runs and with its outcome; repeats of the same read are recorded once a minute.

## Protocol

Streamable HTTP at `/mcp`, `POST` only, one JSON answer per request: no streams, no sessions, no open connections.
Protocol revisions `2026-07-28`, `2025-11-25` and `2025-06-18`. A browser request from a foreign `Origin` is
refused. A missing, unknown, expired or revoked token gets a bare `401`.
