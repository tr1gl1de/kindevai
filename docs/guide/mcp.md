# MCP access for your coding agent

[Русская версия](mcp.ru.md) · [← README](../../README.md)

The panel is an [MCP](https://modelcontextprotocol.io) server: connect Claude Code, Codex or any MCP client and it
can look at your tasks and, if you allow it, work with them.

## Connect

1. Create an MCP token. Choose a name, **read only** or **read and actions**, all your projects or selected ones,
   and a lifetime (90 days by default, up to a year, or no expiry). You confirm the creation (step-up). The value is
   shown once; the panel keeps only its hash. Up to 20 tokens per user.
2. Add the server to your client with the token in the `Authorization: Bearer` header. The address is your panel's
   public address plus `/mcp`. Step by step, with ready-to-paste variants: [Connect your agent through MCP](mcp-connect.md).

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
| `list_running`, `list_waiting` | any | across your projects: tasks in progress, and tasks that wait for a person |
| `raise_task`, `pin_task`, `unpin_task` | actions | order the queue (Owner or project manager) |
| `tracker_task`, `tracker_search`, `tracker_list` | any | read the project's tasks in its tracker: YouTrack or the built-in board |
| `tracker_article` | any | read an article of the linked YouTrack project's Knowledge Base |
| `tracker_create`, `tracker_comment`, `tracker_set_stage` | actions | add a task, comment, move to a stage; a stage that closes a task is refused |
| `start_task` | actions | start the agent on a tracker task, as the card's button does |
| `ask_project` | actions | ask the project's chat with the orchestrator, in free text (Owner or project admin) |
| `get_project_chat` | any | follow that chat: messages, the state of the answer and why it waits, action cards (Owner or project admin) |
| `list_artifacts` | any | files agents returned: the project's own, such as reports of its chat (Owner or project admin), or a task's |
| `read_artifact` | any | read a text file of up to 1 MiB in parts |

A read-only token does not get the action tools at all.

## Ask the project's chat

`ask_project` posts your agent's question or errand and returns a `cursor`; the answer comes later. Poll
`get_project_chat` with `after` set to that cursor every few seconds. People ask in the same chat, so look for your own
answer: a message with `toYou: true` and `repliesTo` equal to your cursor or later. With the code `run_failed` it is a
failed try: `retrying: true` means keep polling, `retrying: false` that no answer comes. `state` is the chat's latest
run, whoever asked (`waiting` with a `waitReason`, `running`, `answered`, `failed`). Send a `requestKey`: a retry with
the same key posts nothing twice.

In the chat the message is marked `[via MCP: <token name>]`. Whatever the orchestrator wants to change in answer to it
becomes a card, even when the message names the task: a person confirms it in the panel, never a client over MCP.
A text that begins with `/` is an ordinary message here: the chat's [commands](../site/content/orchestrator.md#commands)
are only for what a person types in the panel. `ask_project` sends text only; files are attached in the panel.

A report is the exception, as it only reads. A message that plainly asks for one in its first line ("Describe all of the
business logic") starts it without a card: one per message, four an hour in a chat. It takes many minutes and needs Claude on a
machine of the project; the limits of reports are in [Chats](../site/content/orchestrator.md#reports). The message
with the code `report_done` or `report_failed` has `report` (`id`, `state`, `error`) and the `files` it ended in: get them as below.

## Get the files

`list_artifacts` with a `projectId` lists the project's files, with a `taskId` as well the files of that task, newest
first. `read_artifact` answers a text file (Markdown, CSV, JSON, plain text) in parts of about 7000 characters: call it
again with `offset` set to `next` until there is no `next`. The parts joined are the whole file, with secrets masked.

Files of other kinds (images, PDF, archives) go over HTTP, with the same token:

```sh
curl -OJ -H "Authorization: Bearer $KINDEVAI_MCP_TOKEN" https://kindevai.example.com/mcp/artifacts/<id>
```

A text file can be downloaded this way too, whole and **with secrets masked**, so its size may differ from the listed one.
Text over 1 MiB, or not valid UTF-8, is not masked and therefore not sent: `403`, download it in the panel. Other kinds
are sent as stored and are not searched for secrets. The answer is always an attachment and `Range` resumes it. A file
outside the token's projects, or one you may not see now, is a plain `404`. Downloads and readings are in the audit log
with the token and the way (`read_artifact` or `http`); a resumed one is one entry an hour.

## What it cannot do

No tool merges into `main` or `dev` or confirms a merge, approves a plan, answers a confirmation or a question of an
L2/L3 plan, changes rights, members, secrets, runners, integrations or settings, or creates tokens. These stay in
the panel.

The tracker tools work only with the tracker linked to the project; its token stays in the panel. A token acts as you,
so it reads what you see, and what only some people see in YouTrack comes marked `restricted`: do not copy it where
others read. A YouTrack write can answer `queued` (not confirmed yet, the same call later tells) or `refused`.

## Rules

- Changing or removing your password and "end other sessions" delete your tokens too: create new ones afterwards.
- A token never gives more than its owner may do **now**: losing a project, being disabled or a password reset takes
  effect at the next call. Disabling an account, resetting its password and recovering the Owner account delete its
  tokens. Revoking a token works at once.
- What a client writes (titles, descriptions, messages) is stored like your own words, marked
  `[via MCP: <token name>]` (in the tracker: in the description and in comments), and treated by agents as untrusted data. It does not widen rights or autonomy.
- Text that tools return is masked like the rest of the panel's outgoing text (secrets are replaced), long strings are cut
  and lists are paged.
- Limits: 30 requests at once and then one every 2 seconds per token, 60 and then one a second for all your tokens
  together, 2 requests of a token in progress; `ask_project`: 10 questions and then one a minute per token, 20 and then
  one every 30 seconds for all your tokens; 2 downloads at once per person, 4 in all; 64 KiB per request; maintenance mode refuses
  actions but serves reads.
- Tool calls are in the audit log: who, which token, which tool, which task — never the arguments. Every action is
  recorded before it runs and with its outcome; repeats of the same read are recorded once a minute.

## Protocol

Streamable HTTP at `/mcp`, `POST` only, one JSON answer per request: no streams, no sessions, no open connections.
Files are at `/mcp/artifacts/<id>`, `GET` and `HEAD` only.
Protocol revisions `2026-07-28`, `2025-11-25` and `2025-06-18`. A browser request from a foreign `Origin` is
refused. A missing, unknown, expired or revoked token gets a bare `401`.
