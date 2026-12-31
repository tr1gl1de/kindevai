# Runner daemon (`ai-runner`)

[Русская версия](runner-daemon.ru.md) · [← README](../../README.md)

`ai-runner` is the second binary (`cmd/ai-runner`, linux/darwin × amd64/arm64, release archives
`kindevai-runner_<version>_<os>_<arch>.tar.gz`). Commands: `enroll`, `fingerprint`, `run`, `version`.

```bash
ai-runner enroll --server https://kindevai.example.com   # prompts for the token without echo
ai-runner fingerprint                                    # compare with the runner's card before approving
```

- The token is read from the hidden prompt, from stdin (`… | ai-runner enroll --server …`) or from
  `--token-file <path>` (the file must be mode 0600); `--token` and positional arguments are refused.
- The Ed25519 key is generated once at the first `enroll` (`keys/ed25519.pem`, PKCS#8, mode 0600) and never replaced:
  a corrupt key is an error, and a key or config file that other users can access is refused (`chmod 600`).
  A retry with the same token after a dropped connection reuses the key. The fingerprint the Control Plane returns must
  match the local key, otherwise the enrollment is not saved.
- TLS certificates are always verified; there is no insecure flag. `http://` works only for a Control Plane on
  `localhost`/loopback, and plain-http connections may only reach a loopback address. Proxy variables (`HTTPS_PROXY`) are ignored for the management connection and redirects are
  not followed.
- Data directory (`--data-dir`): `/var/lib/kindevai-runner` as root, otherwise `$XDG_DATA_HOME/kindevai-runner` or
  `~/.local/share/kindevai-runner`. It holds `config.json` (server, runner id, fingerprint; 0600), `keys/` and
  `repos/ workspaces/ sessions/ events/ proxy/`, all mode 0700; one process at a time (lock file).
- Services: `deploy/runner/kindevai-runner.service` (systemd system service with its own user),
  `kindevai-runner-user.service` (systemd user service, e.g. WSL2, so AI programs use your logins) and
  `io.kindevai.runner.plist` (macOS launchd agent); install steps are in each file. Stopping or restarting the
  service stops only the daemon (`KillMode=process`, launchd `AbandonProcessGroup`): running attempts keep going and
  the next start adopts them, recognising each process by its pid and start time so a reused pid is never taken for
  it. To stop the attempts as well, disable the runner in the Dashboard or use `systemctl kill` (KIN-64).
- `ai-runner run` keeps an outbound WebSocket to `wss://<server>/runner/connect` (`ws://` only for a Control Plane on
  loopback). Each connection is authenticated by challenge-response: the Control Plane sends a single-use 32-byte
  nonce bound to the connection id and its own address, the runner signs
  `kindevai-runner-auth/1\n<runner id>\n<audience>\n<nonce>\n<expiry>\n<connection id>` with its Ed25519 key, and
  only an **approved** runner is let in (pending/disabled are refused and retried, revoked stops the daemon with exit
  code 78). Disabling or revoking a runner closes its live connection immediately and, in the same transaction, fails
  its running attempts (retried on another runner); the runner stops their processes itself as soon as it is told it
  was disabled or revoked, without waiting for the Control Plane (KIN-63). The runner reconnects with jittered
  exponential backoff (1 s … 60 s); a TLS verification failure or a challenge for another address stops it (78).
- Limits on the Control Plane: 64 KiB per message, 10 s to authenticate, ping every 30 s (15 s to answer), 30
  connection attempts per minute per address, 256 connections (32 still authenticating); browsers (an `Origin`
  header) are refused. Plain `ws://` is accepted only from loopback (in Docker also from the compose network,
  `KINDEV_RUNNER_PLAIN_WS_PEERS`); remote runners use the HTTPS profile, where Caddy proxies the WebSocket upgrade.
  `--public-url` / `KINDEV_PUBLIC_URL` (e.g. `https://ai.example.com`) pins the origins runners may dial; a connection
  addressed to another host is refused (421), so a relay cannot obtain a signature for itself. A revoked or disabled
  runner that ignores the close frame is cut off after 1 s.
- Command/event channel: commands from the Control Plane (a per-runner transactional log written with the domain
  change, monotonic seq) are applied once each, in commit order, and re-sent until the runner acknowledges them. Runner events (accepted, started,
  output, completed, failed) are written to an on-disk spool first (`events/`, fsync, 256 MiB; when it is full the
  output is dropped and reported as `execution.output.dropped`, lifecycle events are kept) and deleted only after the
  Control Plane committed and acknowledged them, so a disconnect or a restart of either side loses nothing. Every
  event carries its attempt's fencing token: a stale runner's events are rejected and it is told to cancel the
  process. Each session starts with `runner.reconcile` (running attempts, unacknowledged results, spool offsets).
- Secrets in runner output: the runner masks the secrets it holds (the assignment's git token, proxy passwords) by
  exact value and secret shapes (tokens, API keys, passwords in URLs, `key=value` pairs, PEM keys) before output is
  spooled, holding a partial line back (at most 8 KiB, up to 1 s) so a secret split across writes is masked too; the
  Control Plane masks every output chunk and failure reason again before it is stored, and once more when the task
  UI reads them. Lines are kept: a masked value becomes `[redacted]` in place.
- Retention of recorded runner events: nothing of a running execution is deleted. Output goes 14 days after its
  execution finished (`--runner-output-retention-days` / `KINDEV_RUNNER_OUTPUT_RETENTION_DAYS`), other events after
  30 days (`--runner-event-retention-days` / `KINDEV_RUNNER_EVENT_RETENTION_DAYS`); acknowledged commands after 7
  days; the whole command log of a revoked runner (it never connects again) within an hour. Output is capped at 16 MiB per attempt and 1 GiB in total (`--runner-output-limit-mb` /
  `KINDEV_RUNNER_OUTPUT_LIMIT_MB`): over the limit the oldest output of finished executions is evicted first, and if
  only running executions hold output, new output is stored without its body (`output_storage_limit`) and a
  warning is logged. The cleanup runs at start and hourly in small batches.
- Plan chat attachments (KIN-123): images, video, text/code, PDF/office documents and zip/tar archives, typed by
  their bytes (the client's MIME is ignored); 20 MiB per file, 50 MiB and 10 files per message, 2 GiB stored in total
  (`--attachments-quota-mb` / `KINDEV_ATTACHMENTS_QUOTA_MB`, 0 turns uploads off). Files live under
  `<data>/artifacts/attachments` (included in `ai-platform export`); drafts never sent are removed after 24 hours and
  files go with their task.
  Retention (KIN-229): files are needed only while the task is worked on. Once the task is COMPLETED or CANCELLED,
  the 10-minute sweep removes its files after `--attachments-terminal-grace` / `KINDEV_ATTACHMENTS_TERMINAL_GRACE`
  (default `1h`, `0` = with the next sweep). A FAILED task can be retried, so its files stay for
  `--attachments-failed-grace` / `KINDEV_ATTACHMENTS_FAILED_GRACE` (default `168h` = 7 days, `0` = the terminal
  grace; KIN-256); a retry cancels the pending removal and failing again starts the grace over. Sent files of a task still open go
  after `--attachments-max-age-days` / `KINDEV_ATTACHMENTS_MAX_AGE_DAYS` (default 30, 0 = off). Files from before these
  rules (v0.1.0) stay 30 days from the first start after the upgrade, whatever the periods, then the rules apply: the
  Overview lists their tasks (`GET /api/attachments/kept`) and the log names the date (KIN-297). The Owner or a
  project admin can delete a sent file at any time (e.g. a secret sent by mistake). A removed file keeps its name,
  size and SHA-256: the chat shows it as removed with the reason, its download answers 410, and every removal is
  audited (once per task for the sweep). On the runner the copies live in the attempt's state directory and are
  removed when the attempt ends. Before publishing a work branch the runner refuses the push if a file the work
  added or changed is an exact byte copy (same size and SHA-256) of one of the task's attachments (files unpacked
  from an attached archive or edited copies are not detected); runners older than KIN-229 skip this check.
- Agent artifacts (KIN-131): files an agent returns from a plan chat turn or a task step are uploaded by the runner
  (`POST /runner/outputs`, a per-attempt token, accepted only while the attempt is current) and stored under
  `<data>/artifacts/outputs` (included in `ai-platform export`); typed by their bytes (unknown types are download
  only); 20 files and 50 MiB per attempt, 50 MiB per file, 2 GiB in total (`--artifacts-quota-mb` /
  `KINDEV_ARTIFACTS_QUOTA_MB`, 0 = no quota). Every project member lists and downloads them
  (`GET /api/tasks/{id}/artifacts[/{art}]`), the Owner deletes; they go with their task, or earlier with
  `--artifacts-retention-days` / `KINDEV_ARTIFACTS_RETENTION_DAYS` (default 0 = keep with the task).
  Files of a project's chat (KIN-699) belong to the project instead of a task and share the store, the limits, the quota
  and the retention. Only the Owner and the project's admins list and download them (`GET /api/projects/{id}/files[/{fileId}]`).
  On the runner (KIN-132) every writing CLI attempt gets an outbox, `$KINDEV_OUTPUTS` = `<state dir>/outputs`
  (outside the worktree; Claude `--add-dir`, Codex writable root; named in the prompt). After the CLI exits
  `agent-exec` collects it (inside the sandbox when there is one): top-level files as they are, top-level
  directories as deterministic zips (≤ 10,000 entries, depth ≤ 32); symlinks, hardlinks, devices, FIFOs and sockets
  are skipped with a reason, never followed. The runner uploads the result (retried while the attempt is current,
  resumed after a runner restart) and lists it in the attempt's report; an outbox over 256 MiB stops the attempt.
  Tracker actions (KIN-478): the agent has no tracker token; to have an issue closed, moved or commented it writes
  `$KINDEV_TRACKER_ACTIONS` = `<outbox>/.tracker-actions.json` (format in its prompt, KB KIN-A-29). It is never an
  artifact: only a regular single-link file ≤ 16 KiB is collected, re-read without following links, checked against
  the Control Plane's bounds (strict JSON, version 1, ≤ 10 actions) and sent with a completed attempt's report; any
  other file is ignored with a `[tracker actions] ignored: <reason>` line in the attempt's output.
  Decision requests (KIN-480): the agent works on its own; when it needs the owner to confirm an action or to choose
  between options of the plan it writes `$KINDEV_DECISION_REQUEST` = `<outbox>/.decision-request.json`
  (`{"version":1,"kind":"choice|confirm","question","options":[{"id","label","detail"}],"recommended"}`, ≤ 8 KiB,
  collected and checked like the tracker actions file) and ends its run. The Control Plane checks it strictly (2–6
  options, plain text, recommended among them), masks every string and pauses the step (`WAITING`, reason
  `decision`) with the CLI session saved and the runner kept; an invalid request fails the attempt with the reason.
  `GET /api/tasks/{id}/decisions` lists the requests; `POST /api/tasks/{id}/decisions/{decision}/answer`
  `{"option":"<id>"}` (confirm/deny for a confirmation) answers one — only an offered option, idempotent, audited —
  and the next attempt resumes the session (`--resume`) with the answer (the question fenced as untrusted text, the
  answer quoted by the platform, within the prompt's bound). On an L2/L3 task the answer needs a step-up like an
  approval (`decision`, single-use `decision_critical`). Unanswered for 72 h, the request expires and the step fails;
  a cancelled task cancels its request; a released runner (it held the session) cancels it as `runner_lost` and the
  step starts over.
  In the panel (KIN-481, KIN-435) a request that waits is a card at the top of the task's page: the question as plain
  text, the options as buttons with the recommended one marked and none chosen in advance. The task's chat has a line that
  leads to it, and later says what was answered, or why the request expired or was cancelled. An answer given elsewhere
  shows within seconds, and the left list shows such a task under "Waiting for you" as "Waiting for your answer".
  Upload tokens are signed with a key kept in the database sealed with the master key, so they survive a Control
  Plane restart; each stored file sends the "artifact returned" Telegram notice.
  Right after that grouped notice the bot also sends the files themselves (KIN-134) to each linked recipient who is
  a project member, wants the "Artifacts" type and has not muted the project: one file as a document, several as an
  album of up to 10 (≤ 50 MiB per request), with the file name and task title as the caption. A file over 50 MiB, or
  one Telegram refused, comes as a message with a "Download in the app" button (Mini App, `startapp=artifact_…`,
  opening `/tasks/<id>#file-<art>`) — never a public share link; a refused delivery also raises the project alert
  `artifact_telegram_failed`. Each delivered file is audited as `artifact.sent_telegram`.
  In the UI (KIN-135) they show as file cards under the AI answer in the plan chat and in the "Files" panel of the
  task (the context column; after the page on phones and in Telegram) with a preview: markdown rendered without HTML,
  CSV as a table (first 1,000 rows), text/JSON (first 1 MiB), images, PDF (with "open in a new tab"), others download
  only. Share appears only where the device can share files (Web Share API).
- Artifact share links (KIN-133): the Owner or a project admin or member creates an external link to one artifact
  (`POST /api/tasks/{id}/artifacts/{art}/shares` `{"ttl":<seconds>,"oneTime":true}`; one-time and 24 hours by
  default, at most 7 days), lists and revokes them (`GET`, `DELETE …/shares/{share}`; the creator or the Owner
  revokes). The link `<public-url>/s/<token>` needs no account: it opens a small page with a Download button (link
  previews cannot use up a one-time link); `curl -X POST -OJ <link>` downloads directly. Only the token's SHA-256 is
  stored; expired, used, revoked or deleted links answer a neutral 410. Links need an HTTPS `--public-url` and are
  turned off with `--artifact-shares=false` / `KINDEV_ARTIFACT_SHARES=false`. A one-time link is used up when its
  download starts (an interrupted download needs a new link). `/s/` allows 30 requests a minute per client address:
  behind a reverse proxy set `--trusted-proxies`, or every visitor shares the proxy's budget.
- Mock execution (no AI yet): `POST /api/tasks` creates a manual task, `POST /api/tasks/{id}/mock-run`
  `{"scenario":"success|fail|flaky|crash|hang|gate"}` plans it with a fixed one-step plan on the project's first
  repository (L1, so it starts without an approval unless the risk policy raises it), and `GET /api/tasks[/{id}]` shows
  the task with its steps and attempts; `POST /api/tasks/{id}/cancel` `{"reason":"…"}` stops it. The scheduler assigns
  READY steps only to APPROVED, connected, reachable runners granted the project, with the step's capabilities (a tool the
  runner has, found beside its `PATH` or, for Go and Node.js, would install itself: [step tools](network.md)) and
  no critical volume; without one the task is `BLOCKED` (reason `runner`) until one appears. Among those it prefers a
  runner without 2+ failed or lost attempts in the last hour, then the emptier disk (ok, warning, high), then the
  fewest held steps; a runner gets 6 workflow steps at once by default; `ai-runner run --max-parallel-steps N` or the Owner's per-runner
  limit (runner page, Parallel steps) lowers it, and the platform ceiling (`--runner-slot-ceiling` /
  `KINDEV_RUNNER_SLOT_CEILING`, default 6, max 64) caps every value (planning runs are not counted; a step only such full runners could take waits as `WAITING(runner)`). The runner checks every
  assignment again (`ai-runner run --projects <id,…>` / `KINDEV_RUNNER_PROJECTS` limits the projects it accepts) and
  runs the mock agent as a child process in its own process group; a cancel sends SIGTERM to the group, SIGKILL
  after 5 s. A lost runner's attempt becomes `UNKNOWN` when its 60 s lease (renewed by heartbeats) runs out and
  nothing is started again until the runner reconciles: a live process continues (a restarted runner adopts it from
  its journal under `attempts/`), a gone one fails and is retried once.
- Tasks & Executions (`/tasks`, KIN-25): the task list filtered by project and state (the active
  tasks unless asked otherwise). The list and the badges show five states in plain words (Preparing, Waiting for you,
  In progress, Done, Failed; a cancelled task is Closed). A task page has what is needed from you, the pull requests,
  the **Steps** (what the agent reported, tests, the second agent's review; attempts and output folded) and **About the
  task**, with the **Task chat** beside it (Ask, Discuss the plan, Instruct, Interrupt). The Owner and project admins create tasks, plan them with the mock planner, cancel them and retry a failed
  one (`POST /api/tasks/{id}/retry`: the current plan becomes a new version, checked by the risk policy again).
  **Agent time** is the time the agents' CLI processes ran (from the runner's `execution.started` to its
  completed/failed event, on the runner's clock, recorded once per attempt); it is shown per attempt, step, task and
  for the list's filter, apart from the task's calendar duration. A period without an end (a lost process) or a usable
  time is shown as "accounting incomplete", never as a complete record.
- Agents (`/agents` for the Owner, the "AI agents" panel of a project for the Owner and its admins, KIN-33): enable or
  disable each AI program (Claude Code, Codex) globally and per project — a project cannot enable a CLI the Owner disabled —
  and bind the planner, implementer and reviewer roles to a CLI and model with an ordered fallback (the reviewer
  prefers a CLI other than the author's). The scheduler runs a step on the first permitted CLI that an eligible runner
  has installed and is not cooling down on after a usage limit; otherwise the task is `BLOCKED` with the reason
  (`agent`, `cli_limit` or `runner`). Disabling lets running sessions finish; **Emergency stop** cancels them too.
- AI planner (KIN-34): "Make a plan" on the task page (`POST /api/tasks/{id}/plan`, Owner, project admin or the member who created the task) runs
  the CLI bound to the planner role on a runner, read-only in a worktree of the project's first repository (no scope,
  never the permission bypass). Its context package holds the task, the YouTrack issue text and up to 3 linked
  Knowledge Base articles (read through the outbox, bounded, fenced as untrusted text that cannot change the rules,
  scope or permissions) and the plan JSON Schema (`internal/workflow/domain/plan.schema.json`, v1: steps DAG, repos,
  scope, risk, contracts, migrations, tests, docs). The answer is parsed strictly; a valid plan becomes the next plan
  version through the risk policy (READY; the plan waits only for "Ask me" or a member's task), an invalid one gets one repeat told why, then the
  task FAILS with the reason. The planner's native session is kept: a repeat or replan on the same runner and the plan
  chat continue it. `KINDEV_REAL_CLI_SMOKE=1 go test -run TestRealCLIPlannerSmoke ./cmd/ai-platform/` asks the
  installed Claude CLI for a real plan.
- Readable plan (KIN-406): the task page and the approval screen show the plan as a summary with its risk (words and
  icon) and how many steps run at once, then the steps as numbered cards in the order they can run (repository, role,
  "after step 1, 2", files as chips folded after three, tools as chips), then the impact as labelled lists (empty ones
  hidden). Every text the agent writes there, and its plan chat answers, is rendered as Markdown (headings, lists,
  emphasis, code, tables, links) by one atom (`web/src/ui/Markdown.tsx`, react-markdown + remark-gfm): raw HTML stays
  text, links are http(s)/mailto only and open without opener or referrer, images are never fetched.
  Once the task runs, each step shows its state (waiting with the reason, running, done, failed); a step waiting for a
  machine names the tools no machine of the project has (KIN-405), and those tool chips are marked with an icon and words.
- Implementation and independent review (KIN-35): a plan step routed to an AI program runs a loop on its work branch
  `feature/<task>--<step>`. The implementer gets the approved step (task title and plan text fenced as untrusted, the
  scope, the plan's tests, the repository's test command) and ends with a handoff (summary, documentation impact, open
  questions). After its CLI, `agent-exec` runs the repository's **test command** (Project → Repositories, e.g.
  `make test`) with `/bin/sh` in the worktree, inside the attempt's confinement and with an allowlisted environment
  (no CLI credentials); the runner reports exit code, duration and the output's tail (`execution.tests`) — the
  model's claim is never evidence. A failing or missing result fails the attempt (one retry with the output), no
  test command is shown as "not configured". A reviewer then runs on the same runner (it holds the branch) with a CLI
  other than the author's when routing allows, read-only (Claude `--permission-mode default` without write/shell
  tools, Codex `--sandbox read-only`), with the bounded diff base..head fenced in its prompt; it answers a JSON verdict
  `approve | changes_requested` with findings. Changes requested start a fix round with the findings (at most 2), after
  which the step FAILS with the reason; a reviewer that changes the branch fails its attempt. The task page shows the
  phase, the handoff (base/head, changed files, test evidence) and the verdict. Pushing and the PR are KIN-36.
- CI fix loop and merge into dev (KIN-37): the Control Plane follows CI on each pull request it opened (completed
  check suites from the GitHub webhook plus a reconciliation every minute; the status combines all latest check runs
  of the head — none yet or one running is pending). Such CI never raises an Alert Center alert. Red CI reopens the
  execution: the step implements again on the runner that holds its branch, told which checks failed, is reviewed and
  pushed again (fast-forward) — at most 3 CI fix rounds per step, then the task is BLOCKED (reason `ci`) with an
  alert; a later green re-run resumes it. Green CI goes through the merge gate: integrate_dev granted by policy
  (L0/L1) or approved by the Owner (L2/L3) — without it nothing is merged, the PR shows "merge waiting". The merge is a
  merge commit with the expected head SHA (a moved head, a conflict or a protected base is never merged: the task is
  BLOCKED with the reason); a multi-repository change set merges in order and stops at the first failure. When every
  PR is merged the task is COMPLETED. `main`/`master` are never a merge target.
- CI-blocked tasks and repositories without CI (KIN-105, KIN-436): a head with no check run at all shows "No CI
  checks". A repository without any CI is merged like after green CI once the merge is allowed (see agent autonomy
  below); with **Require CI** on, after 30 minutes without a check the task is BLOCKED (reason `ci`). On a task blocked on CI the Owner or a project admin can **Resume** (`POST /api/tasks/{id}/resume`: CI is
  checked at once, red CI blocks again, a repository without CI gets another 30 minutes) or **Retry merge**
  (`POST /api/tasks/{id}/retry-merge`, after a refused merge). Neither skips the merge gate. A head without check
  runs is judged by its commit statuses (KIN-436, with the App's *Commit statuses: read*): any status means CI is there.
- Agent autonomy (KIN-291): the project's **Autonomy** tab says how far agents go without asking — two levels, "With review" (the default: the agent plans, codes and opens the pull request into dev, you review and merge)
  and "Full" (it also merges into dev and keeps a pull request into main open; only you merge main), plus **Require CI** (KIN-511); a repository may differ and the strictest one decides for a task
  that touches several. Only the Owner changes it, with a step-up and an audit entry (old → new); project admins read it.
  The setting is read at the moment of each start and merge, so a tighter one reaches running tasks, while a question
  the Owner was already asked stays theirs. Automatic merges still need green CI and an approving independent review.
  A repository with no CI checks configured (KIN-436) is merged without CI by default, as an allowed merge would be after
  green CI: 3 minutes after the push without a check run or commit status, no check runs or workflow files on the base
  branch, no required check on GitHub and a pull request GitHub calls clean; a check that appears first is waited for, a
  new push starts the 3 minutes again. The merge is audited with the reason "no CI checks configured". **Require CI**
  (off by default; settings saved before without "merge without CI" were migrated to it) never merges such a repository. **Pause now** stops automatic starts and merges at once, "Ask me about this task" does it for one
  task. The task page and the Telegram message list what ran without approval. API:
  `GET|PUT /api/projects/{id}/autonomy`, `PUT …/autonomy/pause`, `GET|PUT /api/tasks/{id}/autonomy`.
- No permission prompts for the AI program (KIN-479): the **Autonomy** dialog has a separate box under **Additional**, "No
  permission prompts" (`bypassPermissions`, off by default, project or repository, the strictest decides). On, an
  implementer's CLI runs with `--dangerously-skip-permissions` / `--dangerously-bypass-approvals-and-sandbox` — with or without
  the strict network sandbox (KIN-513: the sandbox is an optional extra; without one the CLI has the runner user's
  rights on the host, so enable it only for repositories you trust). Where the Owner did assign a strict network profile
  the sandbox must still verify, otherwise the attempt is refused (fail-closed). Reviewers, planners and chats still only read, the repository's deny rules
  still hold, and a pause, "ask me" or a member's task the Owner decides keep it off; every repository the attempt works on
  or reads must allow it. Switching it off (or pausing, or "ask me") takes it back at once: attempts given it are cancelled
  (`bypass_revoked`, no retry used) and run again without it. Switching it on is the Owner's, with its own warning
  (`cli_permission_bypass`) besides the project's, a step-up and an audit entry; nothing in a task, a repository or an
  agent's output can turn it on.
- Decisions the agent asks for (KIN-482): the **Autonomy** dialog asks "When the agent asks you to decide" — **Wait for my
  answer** (default) or **Take the option the agent recommends** (`autoDecide`, project or repository, the strictest
  decides). Waiting, those who may answer (the Owners, the project's admins and the member who started the task while they may
  start agents) get a Telegram message with the agent's question (plain text, links and mentions defanged, at most 500
  characters) and a button that opens the task. Taking applies only to a choice with a recommendation on an L0/L1 plan,
  at most 3 times in one step: a confirmation, an L2/L3 plan (whose answer needs a step-up), a question without a
  recommendation, a pause, "ask me" or a member's task the Owner decides always wait. A taken option is listed on the task
  ("Done without your approval"), marked `auto` in `GET /api/tasks/{id}/decisions` and audited
  (`workflow.decision_auto_answered`, `autonomy.decided`); the agent's next attempt is told the owner did not answer.
  Switching it on is the Owner's, with the project's warnings, a step-up and an audit entry.
- Answering from Telegram (KIN-498): when the waiting request is a choice on an L0/L1 plan, its Telegram message also
  carries the options as buttons, one per row. Each button is signed (HMAC-SHA256 with the installation's sealed key
  `telegram_decision_key`) for the request, the option, the Telegram account it was sent to and the user it was meant for; a press comes back through
  the bot's update poller into the durable inbox and answers as the linked user only if they may still work on the task,
  the request is still open and not expired — exactly like an answer in the app (one answer wins, a repeat changes nothing),
  audited as `workflow.decision_answered` with `channel: telegram` (`web` for the app). Confirmations and L2/L3 plans (whose
  answer needs a step-up) only get the button that opens the task. Once the request is answered anywhere, expires or is
  cancelled, each of its messages is edited through the outbox: the options disappear and a line says who answered what,
  where and when (or that it expired or was cancelled).
- Members start agents (KIN-384): where the Owner allows it (on for new projects, undecided for older ones), members create tasks,
  start the agent on them, write in their plan chat, cancel, retry and resume them, up to 20 starts a day per project. Such a
  task asks the Owner before work begins and before the merge whatever its risk and the project's autonomy, unless the Owner
  lets members' tasks follow the setting; both decisions need a step-up and are audited. API: `GET|PUT
  /api/projects/{id}/member-starts`, `GET|POST /api/member-starts/notice`, `memberTasks` in `…/autonomy`.
- Reading a project's other repositories (KIN-329): off by default; the Owner turns it on per project with a step-up (audited,
  off works at once). Planner and chat attempts then get read-only copies of the project's other repositories (up to 20), a
  step those its plan names in `reads` or changes elsewhere, so the agent and the AI provider see their code. The server checks
  switch and registry whenever it issues a key (`contents: read`, one repository). The copies hold plain files only: no `.git`,
  links, submodules, executable bits or files that instruct AI programs. The strict sandbox mounts them read-only and noexec;
  without it they are only write-protected. The runner keeps the downloaded packs per project (KIN-345, `workspaces/.reads-cache`,
  up to 2 GB, 14 days unused) and fetches only what changed: GitHub names the tip for the attempt's own key each time, and the
  objects are verified against it. `reads.forget` deletes them when the switch goes off or a repository leaves. Runners that predate it work as before. API: `GET|PUT /api/projects/{id}/read-access`.
- Pull request into main (KIN-292): where the Owner turned it on, a merge into the integration branch opens one pull
  request from it into `main` or `master` (whichever the repository has), or brings the text of the open one up to date:
  the tasks it carries and the number of commits. A description a person wrote is left alone. Creating this pull request
  is the only write towards main/master the platform can make: the GitHub transport refuses every merge, push and other
  change there whatever the settings say. A person reviews and merges it.
- CI fix rounds in practice (KIN-106): the implementer of a CI fix round is told the failed checks' output title and
  summary (bounded, as untrusted text), not only their names; audit entries, block reasons and the PR card keep the
  names only (a summary may echo log lines). If the runner holding the step's branch is disabled or revoked, the round
  continues on another runner from the published head of the remote branch (fetched into its cache), so the push
  stays a fast-forward; a branch that someone else moved is never overwritten. A runner that only went offline keeps
  the step until it returns — disable it to move the work. When a task reaches VERIFYING with a pending integrate_dev approval (L2/L3), the Owners get a Telegram
  notification that the verified work waits for the merge into dev.
- Merge conflicts (KIN-389): when `dev` changed the same files as a task's open pull request (GitHub reports the pull
  request "dirty" after a push to `dev`, or refuses the merge with 405), the agent resolves it itself: the step is
  reopened for a conflict resolution round on a runner that merges (it advertises `execution.assign.merge`). The runner
  merges the head of `dev` into the step's branch (a merge commit, never a rebase or a force push) and gives the CLI both
  sides of the conflicted files as untrusted data; the project's tests, the independent review and a fast-forward push
  follow, then CI and the normal merge gate. GitHub's lazily computed `mergeable: null` is asked again with the outbox's
  bounded backoff, never polled. At most 3 rounds per step; more than 10 conflicted files or 400 conflicting lines, a
  binary, protected or generated file (CI config, instruction files, lockfiles, vendored or built code, migrations), or a
  resolution still unresolved after the attempts stops the round: the pull request is untouched and the task is BLOCKED
  (`ci`) with both options — **Retry merge** lets the agent try beyond its limits, whose merge then waits for the Owner's
  approval, or resolve it by hand. A resolution leaving the step's scope is held by the scope check; it merges within the
  task's autonomy, otherwise the Owner approves it (members' tasks always, KIN-384), shown in plain words. The task's
  conversation and Telegram say what clashed, how it was resolved and what was tested; file names only as a folded list.
- A pull request merged on GitHub by a person (KIN-611): the task notices it from the webhook, or without one within
  about five minutes, also while it is BLOCKED or an agent works on the pull request (that round is stopped and pushes
  nothing more). It counts when GitHub reports it as merged with a merge commit; closed is not merged. The history says who merged
  it and that it was neither the platform nor an approval, and tells a merge at another commit than the checked one
  apart; pending approvals about it are closed. The task completes when all its pull requests are merged, the others go
  through the merge gate as before. A merge into another branch than the task's does not count: the task is BLOCKED.
  Commits that Kindevai did not check are named in the notification, on the pull request's row and in the release pull
  request. A merge that is reverted on GitHub later still counts as merged. After the update to this version, tasks whose
  pull requests were merged by hand earlier finish within minutes, each with its own notification.
- One chat per task (KIN-435): questions to the agent, instructions to it, the plan discussion, the agent's own questions
  and what happened to the steps, the plan and the merge are one feed with one field. What a message does the server
  decides from the task's state and the writer's rights: `GET /api/tasks/{id}/talk` says it before the message is sent
  (`kind`: `plan` may change the plan, `note` is read by the agent at its next attempt, `question` only gets an answer)
  with the limits in use, and `POST /api/tasks/{id}/talk/messages` (`{"as":"note","text":"…","requestKey":"…"}`, 202)
  stores it as that kind, or refuses it with 409 `talk_moved` when the task has moved on. The person may choose another
  kind for one message (KIN-422): `modes` lists what is open now, with `because` for what is not. So whoever steers the
  task can simply ask while a plan waits or an agent works; `interrupt` stops the running attempts at a safe point (`stops`
  names them: the step and its attempt) and hands the message over. The confirmed `stops` go with it: when it would stop
  anything else by then, nothing is stopped and the answer is `talk_moved` with the new ones. Without a network an
  interrupt does not wait in the queue: the text stays in the field. A question never continues a CLI session the work is in, and waits while every
  machine is busy. No message approves, merges or starts anything. The histories stay where they were; `?before=<message id>` reads the page before.
- Plan discussion API (KIN-43; the chat UI is KIN-44): the Owner, project admins and the member who created the task write about the current plan
  version of a task awaiting approval or ready (`POST /api/tasks/{id}/discussion/messages`, 202; members and viewers
  read `GET /api/tasks/{id}/discussion`). Each message is one turn run by the planner role's CLI like a planner
  attempt (durable runner command log, read-only, no scope), resuming the planner's native session on its runner or
  starting a fresh one with the plan, the context package and the last 20 messages, all fenced as untrusted text. The
  answer is stored with its usage and CLI time (agent time); a ```json plan in it becomes the next revision through
  the plan validation and the risk policy (the AI cannot lower risk; approvals of the old revision go stale), an
  invalid one is noted and ignored. Status PENDING → DELIVERED → ANSWERED | FAILED; a turn without an answer after the
  timeout FAILS and may be sent again (`…/messages/{msg}/retry`). Limits (Owner: `PUT /api/plan-discussion/limits`):
  4000 characters, one answer in flight, 20 messages per task, 30 per user per hour, 10 min timeout; exceeding one is
  429 with its code. Messages, answers, revisions and limit hits are audited.
- AI CLIs (runner, KIN-79): an assignment for `claude` or `codex` (chosen by routing) runs the CLI found on the
  runner's PATH with the runner user's HOME (its local login) and a clean environment, as `ai-runner agent-exec` in the
  attempt's process group: the prompt/context package is a file in the attempt's state directory (outside the
  worktree) read on stdin, the CLI's output goes to files there (read on after a runner restart, nothing is sent
  twice) and the timeout (default 2 h) holds without the runner. The permission bypass is the Owner's switch (implementers only); a strict egress
  sandbox (KIN-31) is optional and, when assigned, must verify. The CLI's typed events (session, text, tool use, result,
  failure) appear in the attempt's log; its usage (tokens, cost, turns), native session id and CLI version are stored
  per attempt and shown next to the agent time. A usage limit or logout (`cli_limit`) parks the step and BLOCKs the task
  (reason `cli_limit`, an alert) until the limit resets (30 min when the CLI names no time) — or at once on another permitted CLI or runner,
  while this runner's CLI cools down. A logged-out or billing-refused CLI is retried after 30 min, 2 h and 6 h, then
  waits for the Owner's **ready again** on the Agents page; its alert names the runner and CLI and turns critical at
  the 3rd hold in a row.
- Workspaces (runner): when the step's repository is registered for the project, the attempt runs in its own git
  worktree under `workspaces/` on the branch `feature/<task>--<step>` (never main/master), started from the
  repository's integration branch fetched into a bare cache under `repos/`; the base commit is recorded. The Control
  Plane adds the branch and a short-lived installation token for that repository to the assignment only when it is
  sent; the runner hands the token to git only through its credential helper (`ai-runner git-credential`, a unix
  socket the runner serves during the fetch) and only for the host of `--git-base-url` (default
  `https://github.com`, `KINDEV_RUNNER_GIT_BASE_URL`): never in arguments, environment, files or the remote URL.
  Instruction files (`AGENTS.md`, `CLAUDE.md`, `.claude/{agents,skills,rules,commands,settings*}`, `.codex/`,
  `.mcp.json`) are reported with their SHA-256 as untrusted data (symlinks are not followed, nothing is parsed).
  When the attempt ends, uncommitted work is committed to the branch, the changed files against the base and any
  changed instruction file are reported, and the worktree is removed; the branch stays. One writer per workspace;
  a workspace needs `--workspace-min-free-mib` (default 2048) free on the data dir's filesystem.
- Local seed repositories (runner, optional): by default the runner clones every repository itself (zero
  configuration). `ai-runner run --repo-seed owner/name=/abs/path` (repeatable; or `KINDEV_RUNNER_REPO_SEEDS`,
  comma-separated) names a checkout of that repository already on the runner machine: when the repository's mirror is
  created, its objects are copied from the checkout first (its `origin/*` remote-tracking branches only, never its
  local branches; all branches of a bare repository), then the base is fetched from GitHub as usual, so a large
  repository starts fast. The checkout is only read (no hooks, no config executed, nothing written), must have
  `origin` pointing at the same repository, and is never referenced by the mirror, so the sandbox gets no access to
  it; an unusable seed is logged and the repository is cloned normally. Seeds are set only on the runner: the
  Control Plane never sends a path, and the machine page lists only the seeded repository names.
- Overview (KIN-158, KIN-273): what waits for the user (approvals, blocked tasks and open alerts, each task once), what
  the agents work on now, and for the Owner the capacity: machines online, CLI limits, disks, GitHub runners and what
  needs attention there. Then what the agents delivered in the last 7 or 30 days against the period before
  (`GET /api/overview?period=7d|30d`): tasks completed, pull requests merged, agent hours, median time from task to
  merge; agent hours per day (with a data table), tasks by state, the state of each integration (Owner) and recent
  activity. Read-only and scoped to the projects the user belongs to.
- Storage (Owner): the Overview shows the fullest disk and names every machine that runs short; **Settings → Storage** (`/infrastructure/storage`)
  adds the hourly fill history for 7 or 30 days with the 75/85/95% levels, every volume with both forecasts and the
  space consumers. A runner measures its consumers (repos, workspaces and worktrees, CLI sessions, the event spool,
  `docker system df`) only when started with `ai-runner run --measure-space`: every 6 h, metadata only, paced to
  2 000 entries/s, at most 1 000 000 entries and 10 min, no symlinks, one filesystem. Nothing is deleted automatically.
- Repository mirrors (Owner, KIN-168): the same measurement breaks the repos category down per mirror (`owner/name`
  and size, names only), shown on the machine page and the Storage page. **Prune unused mirrors** on the machine page
  (online, approved runner; confirmation and step-up) sends the runner only the repositories to keep — those of its
  projects and of running tasks on it. The runner itself deletes mirrors under its own `repos/` outside that set,
  never one with a worktree, workspace record, running preparation or push, and never a `--repo-seed` checkout; it
  reports what it freed (audited: `runner.mirrors_prune_requested`, `runner.mirrors_pruned`).
- Runner terminal (runner side, KIN-138): **off by default**. Only the runner host's own `ai-runner run --allow-terminal`
  enables it (`--terminal-shell` picks the shell, default `$SHELL`; `--terminal-sessions` 1–3, default 1); the Control
  Plane cannot switch it on and only shows `terminal` read-only on the machine page. The shell runs as the runner's
  OS user **outside any task sandbox** on a PTY carried over the existing outbound WSS (no inbound port). Every
  message carries an Ed25519 grant signed by the Control Plane for this runner, session, user and expiry; session ids
  are single use. Limits on the runner: idle 15 min without input, 60 min maximum, then SIGHUP → 5 s → SIGKILL to
  the whole session; output is flow-controlled (≤ 64 KiB unacknowledged, 1 MiB/s) so task events keep flowing. The
  shell's environment is an allowlist (HOME, USER, LOGNAME, PATH, LANG/LC_*, TZ, SHELL, TERM): no `KINDEV_*`,
  proxy credentials or API keys — but the shell can read whatever the runner user can, including its data dir.
  Each session is logged locally (open/close, user, duration, bytes). The xterm.js UI follows in KIN-140.
- Runner terminal (Control Plane broker, KIN-139): `GET /api/runners/{id}/terminal` (WebSocket) opens a session for an
  **Owner only**, from the same origin, after a fresh step-up for `terminal:<runner>` (password or Telegram, single
  use), on an approved, online runner that advertises `terminal`. Limits: 1 session per runner, 2 per Owner, idle
  15 min / max 60 min (a warning frame one minute before). Grants are signed with the Control Plane's terminal key
  (generated once, stored encrypted) and bound to the runner's current connection, so a recorded open cannot be
  replayed after a reconnect. Every session is audited (`runner.terminal_opened` / `runner.terminal_closed`: user,
  IP, duration, bytes, reason) and raises an info alert with a Telegram notice to the Owners. Open sessions are
  listed on the machine page, where the Owner can end them. Optional recording `--terminal-recording`
  (`KINDEV_TERMINAL_RECORDING`, off): asciicast v2 of the **output only** (typed input is never stored) under
  `<data>/artifacts/terminal/<runner>/<session>.cast` (0600, ≤ 32 MiB per session), kept
  `--terminal-recording-retention-days` (30), part of `ai-platform export`, downloadable by the Owner only.
  The origin check accepts the request's own Host or any `--public-url` origin, so a reverse proxy that rewrites Host
  still works (KIN-140).
- Runner terminal in the browser (KIN-140): the machine page's **Machine terminal** card opens an xterm.js terminal
  (loaded only on demand) after the step-up dialog; a runner without `--allow-terminal` shows why it is off. The card
  always warns that the shell runs **outside the task sandbox as the runner OS user** and is audited, counts down the
  idle and maximum time, shows the one-minute warning, and never reconnects on its own (a new session needs a new
  confirmation). Copy/Paste buttons (Ctrl+Shift+C copies too), End session, resize follows the page, a screen-reader
  mode, Esc twice leaves the terminal. Phones and the Telegram Mini App get an extra keys row: Esc, Tab, sticky Ctrl
  and Alt, arrows, `|`, `~`, `/`, `-`.
- CLI usage limits: a runner reads the AI CLIs' subscription limit windows (Claude Code's 5-hour and weekly windows,
  Codex's primary/secondary) from every attempt's output and reports them on its heartbeat, numbers and reset times
  only. Quota is never spent to poll: a refresh reads Codex's newest local session file, and Claude Code's
  zero-token `claude -p /usage` only on a runner started with `ai-runner run --usage-probe` (off by default).
  The Control Plane keeps the latest snapshot per runner and CLI (`GET /api/runners/{id}/usage`, also in the runner
  list; Owner only) and marks it stale after 30 minutes. The Owner can ask for a refresh
  (`POST /api/runners/{id}/usage/refresh`, once per 5 minutes per CLI). A runner whose CLI is at 90% or more of a
  window ranks below the others for that CLI; a used-up window (100% or `rejected` with a known reset) holds the CLI
  there until the reset with the usual usage-limit hold, and raises a `cli_usage_limit_hit` alert (Telegram to the
  Owner) that resolves itself after the reset. Stale data never holds anything. `--cli-usage-high-notice` /
  `KINDEV_CLI_USAGE_HIGH_NOTICE=true` also sends an info notice at 90% (off by default).
