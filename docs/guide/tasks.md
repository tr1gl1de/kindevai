# Tasks, chat and approvals

[Русская версия](tasks.ru.md) · [← README](../../README.md)

## Local tracker (kanban)

Every project has its own board of cards (`<KEY>-<n>`, key from the project slug) with columns, priorities,
assignees (a member or the agent), labels, estimates, Markdown descriptions, comments, links
(`blocks`, `parent`/`subtask`, `relates`; one parent per card, cycles are refused) and a per-card history. Members create, edit, move and comment on cards; the Owner and the
project admin delete cards and configure columns, WIP limits, the key and the provider. Edits carry the card's
`version` (`409` when stale); the board answers `304` to `If-None-Match`. API: `GET /api/projects/{id}/board`,
`POST /api/projects/{id}/issues`, `GET/PATCH/DELETE /api/issues/{key}`, `POST /api/issues/{key}/move`,
`GET /api/issues/{key}/history`, `/api/issues/{key}/comments`, `/api/issues/{key}/links`,
`GET/PUT /api/projects/{id}/tracker`, `/api/projects/{id}/labels`.

Limits: 10,000 cards, 12 columns and 200 labels per project; 20 labels, 2,000 comments (16 KiB each) and 200 links per
card (`422 validation`: `too_many_comments`, `too_many_links`); per user 60 new cards and 120 changes of any kind a minute (`429
rate_limited`). The agent's context holds the newest 20 comments by people. Moving a card with an active agent task to a
backlog, to do or done column cancels the task and needs the Owner or a project admin. Taking a blocking link off a card is
audited (`tracker.blocker_removed`).

**Run with agent** (`POST /api/issues/{key}/run`, whoever may start agents in the project) creates the card's one workflow task and
starts planning with the card's description, comments and links as untrusted context; a card blocked by a card that
is not done does not start unless the Owner forces it (`{"force": true}`, audited). Moving an agent's card into the
auto-run column starts it the same way. The task moves its card by the state map (in progress, review, blocked,
done) and posts the plan and the outcome as agent comments; YouTrack projects keep their YouTrack write-back.

A project takes its tasks from one source, chosen on its **Tracker** tab (`/projects/{id}/tracker`, KIN-248): the
built-in board (the default) or YouTrack. The switch needs a project without active agent tasks (`409 active_tasks`)
and moves no data. While the source is YouTrack the built-in board is a read-only archive (KIN-261): every write answers
`409 not_local_tracker`, the Owner's too. On the built-in board the project's YouTrack intake is paused and nothing is written to YouTrack;
linking a YouTrack project makes YouTrack the source. The tab also edits the key, the columns, the auto-run column
and the state map.

**Import from YouTrack** (same tab, Owner and project admin, KIN-252) is a separate, explicit action for a project on
the built-in board that is still linked to a YouTrack project. *Check open issues* lists them with a suggested column
for each state and what is left out; *Import* then creates one card per issue: title, description, state, priority,
estimate, tags as labels, comments (author and date as text), links between imported issues (dependencies,
parent and subtask, the rest as `relates`) and a reference to the source. It runs in small steps through the outbox, survives a restart, can be cancelled or continued, and only reads
YouTrack. Importing again adds new issues only: existing cards are never changed, deleted ones do not come back.
Attachments, assignees, and issues or comments with restricted visibility are not imported, and the agent never starts
by itself. API: `GET /api/projects/{id}/tracker/import`, `POST …/import/preview|start|cancel`.

**Blockers** (`GET /api/blockers`) answer who and where blocks which task, for local and YouTrack projects: pending
approvals, CI and merges, runners, CLI limits, the network, review findings, failures, blocked-by cards (with the
chain up to the root blocker) and cards put into a blocked column. Each one says who must act, what to do, since
when, where, and how many tasks it holds up. Filters: `projectId`, `issue`, `taskId`, `mine=1`, `kind`, `who`;
`sort=age|impact`. Members see their projects only. Board cards carry the same blockers. In the Dashboard: **Waiting for you → Blockers** (`/blockers`;
the **Agent queue** button there, `/queues`, shows what runs now and what starts next per runner and AI program). A card's new blocker (a
`blocks` link to an open card, or a move into a blocked column) is one Telegram message to the people it waits for,
under the "task or card is blocked" setting; `startapp=issue_<KEY-n>`, `board_<project>` and `blockers_all` open the
Mini App there (KIN-249).

**Start order**: queued agent work (planning, tasks ready to start, next steps waiting for a runner) starts by the
card's priority, then first in first out; `GET /api/agent-queues` shows the same order. Work without a card and
YouTrack projects count as `normal`. A running step is never interrupted: a `critical` card takes the next free
slot. Changing a card's priority moves its work that is still queued. So that `low` cards are not starved, having
waited 24 hours longer makes up for one priority level.

Cards carry files (KIN-250): members upload, anyone who sees the project downloads, the uploader or a project admin
deletes (`GET/POST /api/issues/{key}/attachments`, `GET/DELETE /api/issues/{key}/attachments/{id}`). The plan chat's
rules apply: the type comes from the bytes, 20 MiB per file, 10 files and 50 MiB per card, one shared quota
(`--attachments-quota-mb`); files live under `<data>/artifacts/card-attachments`. When the card is run with an agent,
its planner gets the files like a plan chat message's, and the publish leak guard covers them. Retention as for the
plan chat: files go `--attachments-terminal-grace` after the card's task is COMPLETED or CANCELLED (or the card sits in
a done column without a running task), `--attachments-failed-grace` after it FAILED, and after
`--attachments-max-age-days` in any case, also on the archive board of a YouTrack project; deleting the card deletes its files. A removed file keeps its name and size
and is shown as removed with the reason.

## Chats and orchestrator

Three chats: the **main chat** over all the projects a person manages (start page `/`; on a computer the right pane outside
project and task pages, on a phone and in the Mini App the start page opens with it), the **project chat** (Owner and the
project's managers) and the **task chat**. A read-only AI CLI on a runner answers the first two and may ask for actions.

- **Tracker:** the chat reads the project's tracker (built-in board or linked YouTrack) and can start a task by key, create
  one (and start it), comment and change the stage. With a `--public-url` the runners reach, the CLI calls the panel's tools
  itself with a token of that one run (40 calls); otherwise the server puts the named tasks into the prompt. Restricted
  content is not given; a stage that closes a task is refused. Task agents and task chats have read-only tracker tools.
- **Main chat placement:** a runner that may serve the most projects; a project's facts reach only a runner granted it, the
  rest are listed as not covered and actions on them are refused (`not_covered`).
- **Closed list of actions:** create a task, start, comment, set a stage, cancel, interrupt, revise the plan of a running
  task, a note to the agent, reorder, pause, resume, answer. Anything else, or a task outside the chat's projects, is refused
  and audited. The model cannot grant itself rights: each action runs as the person whose message it answers. Merging,
  settings, rights, secrets and runners are not reachable from a chat.
- **Automatic or a card:** at once only when the person's own words ask for it and name the target without doubt; ambiguous, pasted or
  quoted text, questions and many at once get a card. In detail: a request counts on the first line of a message and outside quotes; pause, resume and
  reorder need their task named once the run was given any task's title, a note needs a named task and the person's words. Cancel, interrupt and plan revision run at
  once only for a task the message **names** (task id, YouTrack key or board key); a new task only when the message asks for
  one. Anything else becomes a card with **Confirm** (runs with the confirming manager's rights) and **Dismiss**; an
  unconfirmed card expires after 24 h. This lowers the risk that text from task titles or repository files steers the model into
  destructive actions; it is a safeguard, not a guarantee (see Limits below). Caps: 3 destructive and 3 creating actions per run, 30 automatic actions per project per hour.
- **Restart:** messages no reply answered are picked up again after a restart.
- **Task controls** (task and queue pages, the same as the chat uses): **Interrupt** stops the agent at a safe point (it waits at most 2 minutes for the current tool call) and
  resumes it with your message, keeping the worktree; **Pause / Resume** per task (only READY and RUNNING tasks can be paused; a READY one is simply not started; managers and the member who created the task may pause or resume); a running task's plan can be revised
  without a new approval, but never widened (no new scope, capabilities, migrations or parallelism, no dropped review);
  **Raise** and **Pin** change the start order, never taking a running step back.
- **Parallel work:** independent tasks start together on free runner slots; tasks touching the same area, or two that add
  migrations, wait one after another and the queue says why. A runner gives 6 steps at once by default; the Owner sets the
  limit per runner up to the platform ceiling (`--runner-slot-ceiling`, 1..64, default 6).
- **Finish summary:** when a task is done, failed or needs review, a summary with the PR link is posted to the chat and sent
  to Telegram in your language.
- **History:** the Owner's settings `orchestrator.keep_messages` (default 500) and `orchestrator.keep_action_days` (default 90)
  bound what is kept (messages 50..100000, days 1..3650; an out-of-range value falls back to the default and logs a warning). An action is kept while it is younger than the limit or while its message is still in the chat.

- **Commands:** a message a person types in the panel that begins with `/` and a name is answered by the Control Plane
  (context `orchestrator`), never by the CLI: no run is started. Catalog (`GET /api/projects/{id}/orchestrator/commands`
  and `GET /api/orchestrator/commands`, for whoever may use the chat): `/help`, `/tasks` and `/waiting` (at most 20 tasks,
  read with the caller's rights), `/new <text>` and `/report <topic>` (project chat only; always a card, through the same
  action log, checks and audit as the model's actions), `/clear` (the next run starts a new CLI session and is told nothing
  from before it; the history stays until retention). The reply is a platform message with a notice code
  (`command_help`, `command_tasks`, `command_waiting`, `command_unknown`, `command_unavailable`, `command_usage`,
  `command_held`, `chat_cleared`) that the UI words in EN/RU; the user's message carries `command`. An unknown name gets
  `command_unknown` and is not sent to the CLI. A replay with the same `requestKey` does not run the command again. A
  message with origin MCP (`ask_project`) is never parsed as a command. A `/` that is not the first visible character, a
  path (`/etc/hosts`) and a lone `/` are ordinary text.
- **Files:** `POST .../orchestrator/attachments` (multipart, part `file`) stores the caller's draft, `POST .../messages`
  binds drafts by id (`attachments`) in the transaction that stores the message; with a file the text may be empty.
  `GET .../attachments/limits`, `GET|DELETE .../attachments/{id}`. The plan chat's intake applies: type from the bytes
  (images, video, text, PDF/office, zip/tar), 20 MiB per file, 10 files and 50 MiB per message (the plan chat's built-in limits, not
  configurable; `GET .../attachments/limits` returns them), the shared quota `--attachments-quota-mb`; a person's unsent
  files are bounded per chat (one message's worth, `too_many_files`/`message_too_large`) and over all chats (two messages'
  worth of bytes, 100 MiB, `drafts_too_large`). A sent file is downloaded by whoever may read the chat, a draft by its uploader only; anything else is 404,
  another chat's file and another person's draft included. Downloads are served as attachments with `nosniff` and a
  sandbox CSP (raster images inline). Files live under `<data>/artifacts/chat-attachments/<session>/` and are part of
  `ai-platform export`. A run gets the files of the messages it answers (newest first, at most 10 files and 128 MiB) in
  `execution.assign` `attachments`, each with a download token bound to the runner and the attempt
  (`GET /runner/attachments/{id}`, refused for another runner or a finished attempt); the runner puts them into the
  attempt's directory, outside the checkout. The prompt lists them in an `<untrusted source="attachments">` block; the run
  keeps the chat role (read-only) and its set of tools. Rows go with their message or chat (history retention, a deleted
  project or account); the 10-minute sweep removes drafts older than 24 hours and stored files without a row.

**Limits.** Codex chat turns do not read attached files: only images are passed, as `--image`, and only to a new session (a resumed one gets their paths in the prompt and cannot open them). A chat turn reads its checkout and the files of the messages it answers (the attempt's directory, outside the checkout), nothing else; Codex chat turns have no shell and read no files (runner update needed).
The assistant's CLI can read the repository checkout and may echo it into a reply; replies get only line-level
redaction (`redact.Lines`). "Named" means the task id or key appears in the text of the person who wrote the message. `create_task`
runs without a card only for an imperative at the start of a sentence or clause ("create a task ...", "please add a ticket ...";
a question, a negated clause, "issue" or "file" does not count): one automatic create per request. An auto-created task's title
and description come from your own words, taken by the server from your message, never from the model; if the model proposes
a different title or body, or anything else, it is a card to tap (KIN-556, KIN-562). At most one task is created without a tap per message; fenced and quoted lines are not read as requests.

User guide: [docs/site/content/orchestrator.md](../site/content/orchestrator.md).

## Approvals and risk policy

Every plan revision gets its effective risk from a deterministic **Policy Evaluator**: the project's rules (paths,
migrations, auth/security, database schema — globs, `**` matches any folders) can only raise the level the AI proposed,
never lower it. The agent starts work on its own. L0/L1 changes are merged into dev by policy where the project's
autonomy allows it; L2/L3 ones wait under **Waiting for you → Decisions** for the Owner to approve the *merge into dev* after
verification. On the **Risk policy** tab the Owner sets one switch per category ("ask me before merging"): on is L2 (L3 for
security), off is L0, and a level left untouched is saved as stored. **Add the recommended paths** adds the
server's default paths a category lacks; its own ones (up to 32) stay, folded under **Which files belong here**. `internal/auth`
and `internal/auth/**` cover the whole folder, `Makefile` that file, `**/*.sql` such files in any folder, `*.sql` only those at the
root. In a list that is changed, paths that do not work as written are refused with the reason: a comma, `{a,b}`, a leading `!`, `C:`,
`**` inside a longer name; ones stored earlier stay in force and are marked. A category without paths matches nothing, so it never holds a merge, and the panel says so. A decision
names the plan revision and its `planHash`; a newer revision supersedes pending approvals and approving an older one
returns 409. Files changed outside the plan's list are shown to you when a merge waits for your review, but do not stop the step,
and the merge gate rates every changed file against the policy, so a file of a switched-on category makes the merge wait. Only the Owner decides and edits the policy; Project Admins see their
projects' approvals and policy. API: `GET /api/approvals?state=pending|decided|all`, `GET /api/approvals/{id}`,
`POST /api/approvals/{id}/{approve|reject}` (`planRevision`, `planHash`, `comment` — required to reject),
`GET/PUT /api/projects/{id}/risk-policy` (answers `rules`, the recommended `defaults` and a `version`, which a PUT must send back: 409 `policy_changed` if the rules changed meanwhile).
`POST /api/projects/{id}/risk-policy/reset` (`version`, `defaultsVersion`; same Owner confirmation) drops the project's own rules so that it follows the default ones again, also as they change (**Return to the default rules** in the dialog).
Any plan revision of a task, with what changed since the previous one (steps added, removed or changed; scope,
risk, tests, migrations), is at `/tasks/{id}/plan/revisions/{n}` for everyone who sees the task
(`GET /api/tasks/{id}/revisions/{n}?base=m` compares with revision `m` instead).

## Audit log

Security-relevant actions are recorded in an append-only audit log in the same transaction as the action itself:
first-run setup completed; sign-in, failed sign-in (address and reason; the login only if that account exists,
never the password; attempts refused by the rate limiter are not recorded) and sign-out; account created, disabled,
enabled, password reset or changed; invitations created, revoked or accepted; project created and member role set or
removed; runner enrollment tokens created or revoked, runners enrolled (or rejected attempts with a known token), approved, given projects, disabled, enabled or revoked (later contexts — approvals, integrations — add theirs). Records cannot be changed or deleted (database triggers
refuse it, and there is no API for it); values that look like passwords or tokens are stored as `[redacted]`. The
Owner reads the log on the **Audit log** page or at `GET /api/audit?actor=&project=&kind=&from=&to=&before=&limit=`
(newest first, `next` is the cursor for the following page); other users get `403`. No automatic retention in the MVP.
