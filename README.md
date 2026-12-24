<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
    <img src="docs/brand/lockup-light.svg" alt="Kindevai" width="320">
  </picture>
</p>

# Kindevai

**Collective intelligence. Individual care.** Autonomous AI development platform.

[Русская версия](README.ru.md)

> **Documentation: [tr1gl1de.github.io/kindevai](https://tr1gl1de.github.io/kindevai/)** — quick start, installation,
> runners, how it works, security model, configuration reference, upgrades and troubleshooting (EN/RU). Sources in
> [`docs/site/`](docs/site/); this README keeps the full reference.

Kindevai is a self-hosted platform that turns tasks from its own board or YouTrack into code changes executed by AI programs (Codex, Claude
Code, ZCode) on external runners, under the owner's approval rules. The project is under active development; the
specification lives in the YouTrack Knowledge Base (project `KIN`, root article `KIN-A-1`).

## Demo

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/demo/overview-dark-en.png">
  <img src="docs/demo/overview-light-en.png" alt="Kindevai Overview: tasks completed, pull requests merged, agent hours, machines and what waits for a decision">
</picture>

The presentation kit in [`docs/demo/`](docs/demo/README.md) has the key screens in light and dark, English and
Russian, a recording of the core flow (task → plan → approval → merged pull request → Telegram), a demo script,
feature highlights and a demo-day checklist. `make demo` serves the same fake dataset to click through;
`make demo-capture` regenerates the kit (on GitHub: Actions → Demo capture).

Words: the screens call a computer with the agents a **machine**, `ai-runner` on it the **Kindevai program**, and Claude
Code or Codex an **AI program**. In commands and in the technical notes below, "runner" means that machine or program;
"GitHub runner" is a GitHub Actions runner.

## Architecture at a glance

- **Control Plane** — one Go process (modular monolith), SQLite in WAL mode, React Dashboard embedded with `go:embed`.
  Targets a 1 vCPU / 1 GB RAM VPS. No PostgreSQL, Redis, Temporal or RabbitMQ.
- **Runner** — Go daemon on Linux/WSL2/macOS; connects to the Control Plane over outbound WSS and runs AI programs
  in isolated git worktrees.
- **Web UI** — React + TypeScript, also served as a Telegram Mini App.

## Repository layout

| Path | Contents |
|---|---|
| `cmd/ai-platform` | Control Plane binary (`serve`, `version`) |
| `cmd/ai-runner` | Runner daemon (`enroll`, `fingerprint`, `run`, `version`) |
| `internal/` | Go packages of the Control Plane (`internal/runner/...`: the runner, `internal/protocol`: shared wire messages) |
| `web/` | React + TypeScript Dashboard (Vite); `web/embed.go` embeds the build |
| `docs/brand/` | Brand assets: Kindevai lockup, mark and wordmark (SVG; light, dark, mono); Telegram bot avatar, Mini App photo and bot texts in `telegram/` |
| `docs/site/` | Documentation site (MkDocs Material, EN + RU), published to GitHub Pages by `.github/workflows/docs.yml`; `make docs` builds it, `make docs-screenshots` makes all its pictures from the demo again (after a UI change), `make test-docs-shots` checks that the buttons and fields they point at still exist |
| `scripts/` | Developer helpers (task worktrees, time tracking, `measure-cp.sh` and `measure-tracker.sh` load measurements) |
| `.claude/` | Claude Code rules, agents and skills used to develop this repo |

## Requirements

Go (version in `go.mod`), Node.js 24+ and npm (only to build the web UI), `make`.

## Quick start

One command, on Linux, WSL2 or macOS (amd64, arm64). It installs the latest release after checking its SHA256 (and
its build provenance when `gh` is logged in) and sets up a systemd service (on macOS a launchd agent for the runner; the Control Plane there is started by hand). No root needed; as root it installs
system-wide. To upgrade, run it again with `--upgrade` (see [Upgrading with one command](#upgrading-with-one-command)).

```bash
# Control Plane on http://127.0.0.1:8080
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane

# Runner: open Machines -> Add machine and copy the command (your address is filled in); it asks for the one-time
# token shown there (input hidden, never an argument)
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
```

Or the Control Plane in Docker:

```bash
docker run -d --name kindevai --restart unless-stopped -p 127.0.0.1:8080:8080 -v kindevai-data:/data ghcr.io/tr1gl1de/kindevai:latest
docker exec kindevai ai-platform setup-token
```

Options (`--version`, `--no-service`, `--token-file`, …): `… | sh -s -- --help`. The runner install also checks the
host (git, nft, user namespaces, kernel) and prints the fixes. Without a published release the script says so and
changes nothing.

From source:

```bash
make build            # builds web/dist/app, then bin/ai-platform with the UI embedded
./bin/ai-platform serve   # http://127.0.0.1:8080
```

`ai-platform serve --addr 127.0.0.1:9000` changes the listen address. A binary built without the web UI
still starts and serves a placeholder page.

To deploy on a server, follow [Installation](#installation).

### Data directory and encryption key

On first start `serve` creates `./data` (`--data-dir` to change it) with the SQLite database in WAL mode
(`data/db/platform.db`), applies schema migrations and generates the encryption key `data/secrets/master.key`
(mode 0600; `--key-file` keeps it elsewhere). Later starts reuse them. **Keep the key safe — backups need it (see Backup, restore and moving):**
if the database exists but the key is missing or different, the Control Plane refuses to start and never generates
a replacement. Only one process can use a data directory at a time.

### First-run setup

A new installation starts in setup mode. Creating the first Owner requires a one-time **setup token**, which is
never shown in logs or over HTTP: it is written to `data/secrets/setup-token` (mode 0600; the log only prints the
path). Read it on the host (`ai-platform setup-token`, or `docker compose exec cp ai-platform setup-token`),
then enter it in the Dashboard wizard together with the Owner login, password (12+ characters) and platform name.
The token expires after an hour and is renewed automatically; after setup it is deleted and setup can never be
run again, including after a restart.

Right after the Owner is created, the **step-by-step setup** (`/setup`, Owner only) leads to the first finished task in six
steps: the Owner, the GitHub App (one click, or by hand), a repository from the App's list with a project named after it,
a machine (the `install.sh runner` command and approval), the sign-in of Claude Code or Codex there, and a
sample task. Each step is done when the real state says so, and "Not working?" lists the usual causes. The setup checks
that the integration branch exists on GitHub. If it does not, the Owner creates it with one button
(`POST /api/projects/{id}/repositories/{repo}/branch`, KIN-308) or by hand: the platform makes it through the outbox from
the head of the default branch, only once per press and only if it is not there (an existing branch is never moved,
`main`/`master` are refused), and audits the request and its outcome. The sample task adds a short overview to the
README; `POST /api/setup/sample-task` creates it with "Ask me about this task" on, so it neither starts nor merges without
the Owner, whatever the risk level or the project's autonomy. The setup is finished once any task has a pull request.
Until then the menu shows "Setup: N of 6" and the Overview a checklist; "Hide the step-by-step setup" removes both, and the setup
stays in Settings. Telegram, YouTrack and invitations are optional and linked from there.

### Signing in

After setup, sign in with the Owner login and password. Sessions are server-side: the browser keeps an HttpOnly,
SameSite=Strict cookie (Secure over HTTPS), and the session ends after 12 hours of inactivity or 7 days at most,
or on sign-out. Every API endpoint except health, setup, login, invitation acceptance and runner enrollment requires a session; cross-origin state-changing
requests are rejected, and login attempts are rate-limited per address and per account.

#### Signing in and the Security page

The sign-in page offers, in this order, a passkey, Telegram (when the bot and an HTTPS `--public-url` are set up)
and login + password; ways the server cannot offer are hidden. **User menu → Security** lists your passkeys (add,
rename, remove), links or unlinks Telegram, and changes, sets or removes your password. A password is optional:
you can remove it once a passkey or a linked Telegram account remains (`DELETE /api/auth/password` with the
current password). Notifications moved to **User menu → Notifications**.

#### Lost access to the Owner account

Whoever can run commands on the host (or in the container) is trusted to recover the Owner. Run, while the
Control Plane keeps running:

```bash
ai-platform recover-owner --data-dir ./data --public-url https://kindevai.example.com
# Docker: docker compose exec cp ai-platform recover-owner --public-url https://kindevai.example.com
```

It prints a one-time link `<origin>/recover#token=…` and nothing else secret. The link works once, for 15 minutes;
running the command again cancels the previous link. Opening it lets you set a new Owner password and signs you
in; every other session of the Owner ends and step-up confirmations are cancelled. The page lists the Owner's
passkeys and linked Telegram account: recovery revokes the passkeys and unlinks Telegram unless you choose to keep
them, since whoever took over the account may have added their own. Telegram messages still queued for an unlinked
chat are dropped. The recovery is recorded in the
audit log (`auth.owner_recovered`) and raises a critical alert, sent over Telegram to the Owners who still have it
linked after the recovery — if you did not do it, treat the host as compromised. With several
Owners, add `--login <owner>`.

Instead of a new password you can add a new passkey on the recovery page; any current password is then removed in
the same step, so a leaked password never survives recovery. Passkey-only sign-in is opt-in: **Security → Use
passkeys only** removes the password once the account has at least two passkeys, and the server refuses removing
a passkey that would leave fewer than two. A password can be set again at any time after a step-up confirmation.

After recovery, open **Review what changed** (Settings → Audit log → *Review recent security changes*, `/audit/review`). It lists
the accounts, invitations, runner enrollment tokens, runners and artifact share links created since a time you choose
(the last 7 days by default; pick the last moment you are sure the account was yours), each with who created it and
whether it still grants access, plus other security changes (password resets, sign-in methods, roles, policies,
integrations) to check by hand. Revoke items one by one, or all at once after a step-up (`review:revoke_all`);
revoking one item asks for that item's own step-up, the same as on its own page (`user_disable`, `invitation_revoke`,
`enrollment_token_revoke` or `runner_revoke`; a share link needs none), so the review is no way around it. Every revocation goes
through the same action as on its own page and is recorded in the audit log (`audit.review_revoked` for the bulk
one). API: `GET /api/audit/review?since=<RFC 3339>`, `POST /api/audit/review/revoke`. A user can never remove their last way to sign in (password, passkey or linked
Telegram): the API answers `409 last_sign_in_method`.

**Step-up confirmation.** Dangerous and sensitive actions ask the Owner to confirm first, with a passkey, the
password or Telegram. The server enforces this (`403 step_up_required` with `scope`, `tier` and the available
`methods`), so no client can skip it. The request is checked before the prompt: a malformed or invalid request, an
unknown target or a caller without the right is refused without one, and the confirmation is kept for the next try.

Besides the actions named in their own sections, KIN-441 covers these:
- Runners: creating and revoking enrolment tokens, approving a runner, changing its projects and revoking it.
- Repositories: adding repositories to a project (one or a batch), changing one and removing one.
- Integrations: the YouTrack token and webhook secret, the GitHub App credentials, disconnecting YouTrack or GitHub, a
  new Telegram bot token.
- Accounts and members: creating, disabling and enabling an account, resetting its password, and adding, changing or
  removing a project member.
- Plans and merges: changing a project's risk policy, merging a task without CI, and approving an L2/L3 plan or merge.

These actions are *dangerous* (one confirmation allows one action), with three exceptions. L2 approvals, risk
policies and merging without CI are *sensitive*: one confirmation covers further actions of the same kind in that
session for 5 minutes. An L3 approval is dangerous and bound to that approval and plan hash, so a replanned or another
L3 plan always asks again. Rejecting a plan, and approving one at L0/L1, needs no confirmation.

KIN-452 adds the remaining security settings, asking only when a change loosens something:
- *Dangerous:* creating, changing or deleting a network profile and changing which profile applies; creating and
  revoking an invitation; linking a project to a YouTrack project, linking or unlinking a YouTrack login, showing a
  YouTrack board to all project members; clearing a machine's "critical applications" mark; switching maintenance
  mode off; unlinking Telegram from your account; turning an AI program on again for all projects (this is how an
  emergency stop is lifted).
- *Sensitive* (the autonomy family, so one confirmation also covers the risk policy and autonomy): turning an AI program
  on in a project, changing or resetting a role's CLI binding, a machine's resource policy that weakens its
  protection (a suspend or critical threshold raised or turned off), and a project's YouTrack trigger tag, automatic
  planning (when turned on) and state map.
- *Never asked:* the emergency stop (a safety brake), turning a CLI off, switching maintenance mode on, closing a
  board, turning automatic planning off, unlinking a project from YouTrack, a stricter resource policy, and capacity
  settings (the YouTrack poll interval, a runner's parallel steps).

`cmd/ai-platform/stepup_routes_test.go` lists every state-changing route as guarded or not. A new route fails the
tests until it is classified.

In the web panel (KIN-442) every such answer opens one confirmation window: a passkey first, then the password, then
Telegram, whichever the account has. After the confirmation the panel sends the original request again, once. Cancel
changes nothing and says so; it is not shown as an error.

**Passkeys, Telegram and the Telegram Mini App.** A confirmation is tied to the session that asked for it, works once
(*dangerous*) or for 5 minutes without sliding (*sensitive*), and a passkey assertion made for sign-in is never
accepted as a step-up. Passkeys do not work inside Telegram's built-in browser (the RP ID of your panel address is
refused there), so the Mini App never offers one: it confirms with Telegram first, then the password, and the sign-in
page offers **Open Kindevai in a browser**. Passkeys are added from a normal browser. The Mini App's own sign-in (its
signed launch data) is not a step-up, and removing a passkey from a Mini App session asks for one (`passkey:revoke`).

**Behind a proxy or Cloudflare.** `--public-url https://panel.example.com` is the only source of the passkey RP ID;
`Host` and `X-Forwarded-*` headers never change it. The proxy must pass the `Origin` header through untouched (and the
`Host` the browser used, or an origin listed in `--public-url`), otherwise sign-in and step-up are refused as
cross-origin. Set `--trusted-proxies` so rate limits see the real client address.

### On the phone's home screen

The Dashboard can be added to the home screen of an iPhone (Safari: Share, then **Add to Home Screen**) or an Android
phone (Chrome: menu, then **Install app** or **Add to Home screen**); it opens in its own window. This needs HTTPS. The app
needs the Control Plane. When the network goes while it is open, it says so and keeps what was loaded; a chat message waits
in its chat and goes when the network is back, unless you cancel it or things have changed there meanwhile. Decisions
(approve, merge, stop, deploy) never wait: repeat them yourself. Each browser tab is named after what is on screen.

### Projects and access

The Owner creates projects and grants memberships (`project_admin` or `member`); in the MVP only the Owner
manages memberships. Users see only projects they belong to — any other project answers `404`, exactly like a
missing one. API: `GET/POST /api/projects`, `GET /api/projects/{id}`, `GET /api/projects/{id}/members`,
`PUT/DELETE /api/projects/{id}/members/{login}`.

### Local tracker (kanban)

Every project has its own board of cards (`<KEY>-<n>`, key from the project slug) with columns, priorities,
assignees (a member or the agent), labels, estimates, Markdown descriptions, comments, `blocks`/`relates` links
(cycles are refused) and a per-card history. Members create, edit, move and comment on cards; the Owner and the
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
estimate, tags as labels, comments (author and date as text), links between imported issues and a reference to the
source. It runs in small steps through the outbox, survives a restart, can be cancelled or continued, and only reads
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

### Runners

The Owner adds a machine on the **Machines** page: **Add machine** opens a dialog with the ready
`install.sh … runner --server <URL>` command (the first `--public-url` origin, else the browser's address; a release
build pins its own `--version`) and, apart from it, a one-time enrollment token (256 bits, valid 10 minutes, only its
SHA-256 is stored). The installer asks for the token on the terminal, so it never appears in argv or shell history.
The dialog follows the machine (registered → approve → online), replaces an expired token in place and warns when the
address is loopback or plain HTTP (KIN-266). With the binary already there, `ai-runner enroll --server <URL>` does the same. The runner generates an Ed25519 key pair and
registers its public key at the public, rate-limited `POST /api/runners/enroll`; it becomes **pending** and cannot
connect or receive work. The Owner compares the OpenSSH-style fingerprint (`SHA256:…`, the same as `ssh-keygen -lf`)
with `ai-runner fingerprint` on the machine and approves it for an explicit list of projects; later they can change the
projects, disable/enable or revoke it (revocation is final; re-enroll with a new key). Remote runners need HTTPS
(the Caddy profile); plain HTTP is for a runner on the same host only. Owner API: `POST/GET /api/runners/enrollment-tokens`,
`POST /api/runners/enrollment-tokens/{id}/revoke`, `GET /api/runners`, `GET /api/runners/{id}`,
`POST /api/runners/{id}/{approve|disable|enable|revoke}`, `PUT /api/runners/{id}/projects`.

**Runner version and command gating** (KIN-231). On every connect a runner reports its agent release and the command
kinds it implements. `GET /api/runners` returns `agentVersion`, `agentStatus` (`current`, `outdated` — older than the
Control Plane's release, or from before version reporting — `newer`, `unknown` for dev builds or a runner that never
connected) and `controlPlaneVersion`; **Machines** marks an outdated agent. The Control Plane never queues a command the
agent did not advertise (an older agent would silently ignore it): the action fails with `409 agent_update_required`
instead. Runners from before this release implement the commands that existed then.

**Update the program** (KIN-232). On **Machines**, an outdated agent that can update itself gets an **Update the program** action on
its page, and the list offers **Update the Kindevai program on N machines**. Owner only, after a confirmation and a step-up;
`runners.agent_update_requested` and `runners.agent_update_result` are audited. The Control Plane sends only its own
release version (`agent.update`), never a URL or a checksum. The runner opts in with `ai-runner run --self-update=system`
(or `user`; `install.sh` sets it, Linux with systemd only; `--self-update=` turns it off) and then may only start `kindevai-runner-update.service`
(for a system install a polkit rule allows the `kindevai-runner` user exactly that). The update unit downloads the
release only from `https://github.com/tr1gl1de/kindevai/releases`, over HTTPS, derives the asset name itself and checks
its SHA-256 against the release's `SHA256SUMS`; it refuses a version that is not newer than the installed one. It
keeps the previous binary as `ai-runner.prev`, swaps in the new one with a rename and restarts the runner; if the new
agent does not connect to the Control Plane within 2 minutes, the previous binary comes back and runs again. The
outcome (`updated`, `rolled_back`, `failed`) shows on the machine page. Build provenance is not checked here (that needs
`gh`): use `install.sh --verify-attestation` when you require it. An agent without the opt-in shows the `install.sh`
command instead (API: `POST /api/runners/{id}/agent-update`, `POST /api/runners/agent-update` with `runnerIds`; `409`
`agent_update_required`, `agent_current`, `agent_update_running`, or `no_release_version` for a development build of
the Control Plane). While a requested update has no outcome yet (at most 45 minutes), the server shows it as running and
a second request is refused with `409 agent_update_running` (KIN-257); a failure before anything is replaced (download,
checksum, missing release) is reported within seconds, without restarting the runner.
Hardening (KIN-259): redirects of a download are followed only to `github.com` and GitHub's release asset hosts
(`release-assets.githubusercontent.com`, `objects.githubusercontent.com`); leftovers of a killed download are removed;
`--timeout` is at most 10 minutes and the update unit has 45 minutes to finish and 5 minutes to roll back when it is
stopped. If the update unit is killed while it waits for the new agent (a reboot, the OOM killer), a marker in its state
directory survives and the runner starts the unit again when it comes up: the new agent is confirmed or rolled back.
Attempts are at least a minute apart. The runner's own user can ask its update unit for an update and write the files
the outcome is reported from, but it can only reach a newer official release; the Control Plane records every request
it sends and audits an outcome it never asked for, or one that contradicts the request or the reported agent version,
with `integrity` = `unsolicited`, `target_mismatch` or `agent_version_mismatch`. When `install.sh` adds
`--self-update` to an existing runner unit it says so.

#### Provisioning a server over SSH

Instead of logging in yourself, the Owner can let the Control Plane prepare an **Ubuntu or Debian** server (x86_64 or
aarch64, systemd, apt, github.com reachable): **Machines → Add machine → Connect over SSH** walks through the steps
below, which are also available over the API. It needs `--public-url`, because the new runner connects back to it.

1. **Host key.** `POST /api/provisioning/hostkey {host, port}` connects without logging in and returns the server's key
   type and `SHA256:` fingerprint. Compare it with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server,
   then confirm it: `POST /api/provisioning/known-hosts {host, port, keyType, fingerprint}`. Every later connection
   accepts only that key; a different key fails the job and is never replaced silently (after a reinstall,
   `POST /api/provisioning/known-hosts/forget` and confirm again).
2. **Job.** `POST /api/provisioning/jobs` with the address (IPv4, IPv6 or a name), the port, the user and the login:
   `auth: "password"` with `password`, or `auth: "key"` with `privateKey` (and `passphrase`). Root, a user with
   passwordless sudo, or a user whose sudo asks for a password (`sudoPassword`, else the login password) all work.
   The credentials stay **only in the memory** of that job: they are never stored, logged, sent through the outbox or
   put on a command line (the sudo password and the enrollment token go over the encrypted session's stdin), and they
   are wiped when the job ends, after 15 minutes without a confirmation, or when the Control Plane restarts (the job then
   fails as `interrupted`; start it again). At most two jobs run at once.
3. **Preflight and plan.** The job runs a read-only check as root: OS and version, kernel, CPU, memory, swap, disk, load,
   disk and network throughput, Docker and Compose, cgroup v2, an existing Kindevai runner, GitHub and ghcr.io
   reachability, running and Kindevai-managed containers. It changes nothing on the server. The job then waits in
   `awaiting_confirmation` with the preflight and the plan: missing tools (`curl`, `git`, `tar`, `ca-certificates`),
   `docker.io` from the distribution's repository if Docker is missing, the runner, and its registration. Steps that
   change the system (packages, Docker) are marked dangerous.
4. **Install.** `POST /api/provisioning/jobs/{id}/confirm {confirmDangerous, confirmDockerAccess}` needs a
   step-up (scope `provision:<job id>`) and, when there are dangerous steps, `confirmDangerous: true`. When the runner
   gets access to Docker, new or already installed without it, the plan's `runner` step has `dockerAccess` and the
   server refuses without `confirmDockerAccess: true` (409 `confirm_docker_access`, KIN-317): that access is
   root-equivalent. If the service changed since the check, the install stops before it grants anything. The Control Plane issues a
   one-time enrollment token and runs its own `install.sh runner --ci-workloads --token-file <0600 file>`; the runner
   then appears on the Machines page for the usual fingerprint check and approval. Progress: `GET
   /api/provisioning/jobs/{id}` or the server-sent events of `GET /api/provisioning/jobs/{id}/events`; `POST
   /api/provisioning/jobs/{id}/cancel` stops a job before the install.

Running it again is safe: Docker is installed only if missing, an enrolled runner is upgraded but not registered again,
keeping the settings in its service file; a runner installed without CI workloads gets `--ci-workloads` merged into that
file (the plan says so, KIN-255). Provisioning never restarts or reconfigures an existing Docker daemon, never touches
other containers, volumes, networks or Compose projects, the firewall, routing, the SSH configuration, never upgrades
the OS and never reboots. With `--ci-workloads` the runner's service also joins the `docker` group, which is
root-equivalent on that server, and a polkit rule (`/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules`) lets it
set limits on, start and stop only its own `kindevai-ghr*.slice` units.

**CI workloads (`ai-runner run --ci-workloads`).** The runner then runs GitHub Actions runners the Control Plane
describes, each in its own containers (restart policy `no`: the agent decides what runs) and systemd slice. It keeps
the last desired state in `<data dir>/workloads/state.json` and goes on without the Control Plane; registration
tokens are requested just in time and passed to `config.sh` only in its environment; the registration itself lives
in the runner's own Docker volume. Stopping a runner first removes its labels on GitHub and waits for the running
job (the drain timeout then kills it, logged as `job_force_terminated`). AI attempts on such a runner run only in the
strict egress sandbox; a host without Docker, manageable slices or the strict sandbox reports why and runs nothing.

**Docker modes of a CI runner and their risks.** Treat every workflow as code with high access to the server.
- `dind` (default, recommended): a per-runner privileged `docker:dind` sidecar in the runner's slice. The slice
  limits CPU and memory of everything the job starts (containers, `docker build` steps) — verified by integration
  tests. Privileged: it is not a security boundary against malicious workflows, which can become root on the server
  and escape the limits; use it for trusted private repositories only. **Persistent self-hosted runners are not safe
  for public repositories** (a pull request from a fork runs its workflow on your server): use `isolated` there, or
  keep the repository private. A `dind` deploy or start for a public repository answers `409 public_repository_dind`
  unless the Owner confirms the risk (`confirmPublicDind: true`, with a step-up); the deploy form offers private
  repositories only. When a `dind` runner's repository turns public it keeps running, but the Owner gets a
  `public_repository_dind` alert and an audit entry. Rootless dind and sysbox were considered and not adopted: rootless
  dind still needs a privileged container, and sysbox means installing a runtime into the host's Docker daemon, which
  the platform never changes. When the disk runs low the agent prunes only that sidecar's own daemon between jobs; removing the
  runner deletes its volumes. The host's Docker and other containers are never touched.
- `isolated`: no Docker in the job (no `container:`, `services:` or `docker build`); the safest mode.
- `host-socket` (trusted opt-in only): the host's Docker socket in the runner. The job is root on the node and
  containers it starts run outside the runner's limits — **no resource guarantee**. Needs the trusted flag and a
  step-up, is never allowed for a public repository, and on a server flagged as hosting critical applications or
  running other containers it needs an explicit confirmation. The server's owner must also allow it locally: the
  runner offers `host-socket` only when started with `ai-runner run --ci-workloads --allow-host-socket` (off by
  default; add the flag to `ExecStart` of the service file). Without it the agent refuses such runners and stops
  running ones (fail closed). Containers a job started on the host's daemon are not stopped with the runner. Files
  they leave as root in `<data dir>/ghr/<id>` are removed with the runner by a short-lived helper container from the
  runner's own pinned image (no network, only that directory mounted). The agent never follows a symlink there.

The agent checks the privileged `dind` sidecar image itself, whatever the Control Plane sends: only
`docker:<version>-dind@sha256:…`, from `docker.io/library/docker` by default. A mirror is allowed with
`--dind-image-repos registry.example.com/library/docker` (comma-separated; the list replaces the default). Any other
image fails the runner before anything is pulled.

**Resource Governor.** On such a runner the agent also watches the whole OS (CPU, MemAvailable, PSI, free disk on
Docker's filesystem) every check interval of the node's resource policy, without the Control Plane. Sustained load
over the policy's thresholds suspends managed runners one at a time — idle before busy, lower priority first; a busy
one finishes its job first and is killed only in a critical memory state when the policy allows `forceStop`. Once
the recovery thresholds have held for their window, suspended runners start again one at a time, `startupIntervalSec`
apart. On small nodes absolute memory minimums apply on top of the percentages. A runner stopped by hand, or held
for any other reason, is never started by the governor, and nothing starts without fresh metrics. Third-party
applications, AI sessions and the agent itself are never touched. Each decision is written to
`<data dir>/workloads/governor-decisions.jsonl` (reason, metrics, threshold, policy, outcome; 1000 lines, one rotated
file) and reported to the Control Plane.

**Schedules and reboots.** A node's schedule (`GET/PUT /api/runners/{id}/schedule`: IANA time zone, weekly windows
of days + start/stop, a window may cross midnight) or a runner's own (`PUT /api/ghrunners/{id}/schedule`) runs on the
node without the Control Plane. Outside its windows a runner is stopped (a busy one after its job); when a window
opens it starts only through the governor (fresh metrics, no overload, budget, one at a time). A manual stop and the
governor's protection always win over the schedule. After a host reboot the agent restores the last desired state
from disk, waits 120 s for the node to settle and starts the allowed runners one by one; `onBoot` chooses
`respect_policy` (default: what was running comes back), `resume` (every runner not stopped by hand) or `stay_off`
(until started by hand). A runner stopped by hand stays stopped. With `--ci-workloads` the service is
`Restart=always` with `TimeoutStopSec=90s`; on a host shutdown the agent stops its runners within 60 s.

**Deploying runners and using them in a workflow.** Infrastructure → GitHub runners → **Deploy runners** opens one
form: the server, a private repository the GitHub App reaches (the App needs the Repository permission
"Administration: Read and write"), the number of runners and the CPU (fractions allowed) and memory of each; labels,
Docker mode, swap, priority, drain timeout and an own schedule are folded under Advanced settings, with safe defaults
and a line that says what is chosen there. Beside the form (above the button on a phone) it says what the runners take
of the server's CI capacity and what is left, what to reduce when they do not fit, and what will happen on the server
and on GitHub. A plan over the capacity asks for an explicit confirmation (`409 oversubscribed` →
`confirmOversubscription`). After a lost answer the page reads the runners again before it offers another try, so
that what was created is shown instead of being started again (this is the browser's memory: after a reload or on
another device, check the runner list first). After the start the same page follows each runner until it runs on the server and is
registered on GitHub. A server's CI budget, its pause under load,
schedule and `onBoot` are edited at Machines → the machine → Limits and policy → **Edit policy, budget and schedule**; a runner's own
limits, priority and schedule on its page. The governor's thresholds have no fields: the page lists the ones that differ from
the standard values and can restore them. A minimal workflow that runs on the managed runners picks them by their
labels (the defaults are `self-hosted` and `kindevai`):

```yaml
# .github/workflows/ci.yml in the repository the runners were deployed for
name: CI
on: [push, pull_request]
jobs:
  test:
    runs-on: [self-hosted, kindevai]   # every label must match a runner's labels
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@v4
      - run: make test
```

The official runner image (`ghcr.io/actions/actions-runner`, pinned by digest) has the Docker CLI and buildx but no
`docker compose` plugin: install it in a step if a job needs it. `container:`, `services:` and `docker build` need the
`dind` (or `host-socket`) mode. Runners register without GitHub's default labels, so a workflow matches only the
labels the runner was deployed with; `runs-on: self-hosted` alone matches the default set.

#### Operating GitHub runners

**Required permissions.** Only the Owner manages servers and GitHub runners. Removing a runner, force-stopping one,
bulk remove/force-stop, a deploy in `host-socket` mode, a confirmed `dind` deploy or start for a public repository and confirming a provisioning job ask for a fresh step-up. The
GitHub App needs the Repository permission **Administration: Read and write** on top of the ones in
[GitHub App](#github-app); after adding it to an existing App, the owner of each installation must **approve the new
permission** (GitHub → Settings → Applications → Installed GitHub Apps, or the organisation's
Settings → GitHub Apps → the App → review and accept the request), otherwise GitHub refuses runner
registration (`permission_missing`). The platform uses it in a separate token limited to `{administration: write,
metadata: read}` and to one repository, only for registration and remove tokens, runner labels and deleting a runner
registration; AI agents never get it. On the server, a CI-enabled runner service is in the `docker` group, which is
root-equivalent there.

**Manual control.** GitHub runners → a runner: **Start**, **Stop** (gives the running job up to the wait on stop to finish, then ends it and stops; the runner
stays registered and stays stopped across reboots until started by hand), **Drain** (takes no new jobs; the current one gets
the wait on stop, then is ended; the runner stays on and takes nothing, and **Restart** puts it back to work), **Restart**, **Update image**, **Re-register**, **Force stop** (kills a running job) and
**Remove**. One operation runs per runner at a time (`409 operation_in_progress` otherwise; the lock is released by
the agent's answer or after 15 minutes). The list has bulk Start/Stop and, with a step-up, bulk Force stop/Remove.
**Fetch latest log** asks the server for the last 500 lines of the runner's log (the server must be online). A
manual Start or Stop always wins over the governor and the schedule.

**Limits of graceful shutdown.** GitHub's runner has no "finish the job, then exit" mode: SIGTERM cancels a running
job. So Stop, Drain, a governor suspension, a schedule window closing and Update first remove the runner's labels on
GitHub (new and queued jobs then wait for another runner), wait until no job process is left in the container, and only
then stop it; after the drain timeout (the runner's `drainTimeoutSec`, default 1 h, at least 1 min; **Force stop** ends a job at once) the job is killed and the runner
shows `job_force_terminated`. A residual race remains: a job GitHub assigned just before the labels were removed, or
between the last check and the stop, is cancelled and must be re-run. Without the Control Plane the labels cannot be
removed, so the window is larger. On a host shutdown or reboot the agent stops its runners within 60 s (25 s with a
service file written before this release) and **running jobs are cancelled**; the shutdown is not delayed further.

**Updating.** Upgrade the Control Plane and the servers together (see
[Upgrading an existing installation](#upgrading-an-existing-installation)). A runner's image is pinned as
`repo:tag@sha256:…` (`latest` is refused) and GitHub's self-update is off. **Update image** drains the runner, pulls the
pinned image, recreates its containers and keeps its registration. To move a runner to a newer actions-runner release,
change its image over the API (`PATCH /api/ghrunners/{id} {"image": "ghcr.io/actions/actions-runner:<version>@sha256:<digest>"}`):
changing the image or the limits recreates the containers the same way. GitHub refuses runners that are too old, which
shows as a failed runner with its log.

**Removing.** **Remove** (step-up) drains the runner, unregisters it from GitHub and deletes its containers, volumes,
network and slice; the host's Docker and other containers are not touched. If the server is offline or the agent could
not unregister, the Control Plane deletes the registration through the GitHub API — only the id GitHub lists under that
runner's own name. To stop using a server for CI, remove its runners, then drop `--ci-workloads` from the service's
`ExecStart` and restart it.

**Error recovery.**
- The agent keeps working without the Control Plane (last desired state on disk, governor and schedules local); a
  status report sent when the connection returns brings the pages up to date.
- Every action carries an `expiresAt` 10 minutes after it was sent; an agent that receives it later than that (plus
  5 minutes of clock tolerance, so about 15 minutes) refuses it with code `expired` and does nothing — an old Stop or
  Remove never fires hours later. Repeat the action. An agent
  restarted in the middle of an action reports it as `interrupted`.
- `registration_lost` (deleted on GitHub, or removed by GitHub after 14 days offline, or a registration id that GitHub
  does not list under the runner's name): the Control Plane sends a re-register by itself (at most every 15 minutes);
  **Re-register** does it at once.
- `repo_unavailable`: the repository was deleted or the App lost access; its runners are disabled without deleting
  anything and come back when the repository is reachable again. `public_repository`: a `host-socket` runner's
  repository became public; it is disabled and is not turned back on automatically. `public_repository_dind` (an
  alert, the runner keeps running): a `dind` runner's repository became public — stop it and redeploy as `isolated`,
  or make the repository private (the alert then clears).
- `image_pull_failed`, `offline` (the runner exited) and `failed`: the agent retries with a backoff from 30 s to
  30 min; check the log and the server's network profile/proxy, then **Restart**.
- A corrupt `<data dir>/workloads/state.json` is moved aside as `state.json.corrupt`; the next desired state from the
  Control Plane takes over the runner's existing containers.

**Troubleshooting.**

| Symptom | Cause and fix |
|---|---|
| Deploy answers `409 workloads_unsupported` | The server's runner does not run with `--ci-workloads`, or the chosen Docker mode is not available there. See the audit entry "Machine refused CI workloads" and the runner's journal (`journalctl -u kindevai-runner`): `docker_unavailable` (no Docker socket), `cgroup_unsupported` (no root and no polkit rule for the `kindevai-ghr*.slice` units, or cgroups it cannot manage), `strict_sandbox_required` (the strict egress sandbox does not work on this host — see [Add a runner](#7-add-a-runner)). The agent checks Docker and slices again every minute. |
| The SSH wizard fails with "its service starts without --ci-workloads" | The installer merges the flag into the runner's service file, but a drop-in in `/etc/systemd/system/kindevai-runner.service.d/` sets its own `ExecStart` without it. Add the flag there (or remove the override) and run the wizard again. |
| `host_key_mismatch` | The server's SSH key changed. Verify it on the server; after a reinstall forget the stored key and confirm the new one. |
| `permission_missing` / no repositories in the deploy form | Add "Administration: Read and write" to the App and approve it on the installation; install the App on the repository. |
| `409 oversubscribed` | The runners' limits exceed the server's CI budget or hardware; lower them or confirm the oversubscription. |
| `host-socket` is "Not available on this machine", or a runner shows "host-socket runners are not allowed on this node" | The server's runner was not started with `--allow-host-socket`. Add the flag to `ExecStart` (next to `--ci-workloads`) and restart the service, or use `dind`. |
| A `dind` runner fails with "dind sidecar image not allowed" | The sidecar image is not `docker:<version>-dind@sha256:…` from an allowed repository; list a mirror with `--dind-image-repos`. |
| `409 public_repository` / `409 critical_apps` | `host-socket` is never allowed for a public repository; on a server with other containers or marked as hosting critical apps it needs an explicit confirmation. |
| `409 public_repository_dind` | `dind` for a public repository needs the Owner's explicit confirmation and a step-up (the runner page asks for both on **Start**; a bulk start never confirms). Prefer `isolated`. |
| Runner `suspended` with a pressure reason | The governor protects the server; the runner page names the threshold and what brings it back. Decisions: `<data dir>/workloads/governor-decisions.jsonl` and the runner page. |
| Runner `suspended` / `schedule` or `host_shutdown` | Outside its schedule window, or the server is shutting down or has just booted (120 s settle). No alert is raised. |
| A job waits in GitHub's queue | No online runner has **all** the `runs-on` labels; compare them with the runner's labels. A drained or stopped runner has no labels. |
| A labels change or drain answers `runner_not_found` | GitHub does not list the runner's registration under its own name (deleted on GitHub, or a tampered registration file); the runner is registered again. Each labels request costs one extra runner listing on GitHub. |
| Action failed with `expired` | It reached the server about 15 minutes or more after it was sent (server offline); repeat it. |
| `docker compose: command not found` in a job | The official image has no compose plugin; install it in a step. |

### Runner daemon (`ai-runner`)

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
  READY steps only to APPROVED, connected, reachable runners granted the project, with the step's capabilities and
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

### Integrations and external calls

Calls to YouTrack, GitHub, Telegram and runners never happen inside an API request. Outgoing changes are stored
in a durable outbox in the same SQLite transaction as the change that caused them and delivered in the background
with retries (exponential backoff with jitter, then `dead` after 10 attempts); incoming webhooks are stored in an
inbox, deduplicated by delivery id and processed asynchronously. A slow or unavailable service therefore never
blocks the dashboard. The Owner sees each adapter's state (`ok`, `degraded`, `circuit_open`) and the queue sizes
at `GET /api/integrations/status`, and dead messages at `GET /api/messaging/{outbox|inbox}/dead`
(`POST …/dead/{id}/retry` queues one again). Delivered messages are deleted after 7 days, dead ones after 30.

#### Credentials and integration settings

The Owner manages integrations on the **Integrations** page. The YouTrack connection (one per installation) is a
base URL and a permanent token; each project is linked to a YouTrack project by short name and has a registry of
GitHub repositories (`owner/name`, integration branch `dev` by default; `main` and `master` are protected and can
never be an integration branch). Credentials are encrypted one by one with the installation key (AES-256-GCM, the
credential's name bound as associated data) and are write-only: the API only says whether a token is set and when it
changed, and leaving the token field empty keeps the stored one. **Test connection** queues the check in the outbox;
the page shows the result when the background delivery finishes. A new address or token does not replace a working
one unseen: it is stored apart, tested the same way and taken into use only when YouTrack accepts it; a refused or
unanswered one is deleted and the page says why. Writes still queued for the old address are delivered to the new one. Every change is audited without the secret. A project's YouTrack
(the link, the trigger tag, the states, the import) is set on one tab, **Project → Tracker**. Owner
API: `GET /api/integrations`, `PUT|DELETE /api/integrations/youtrack`, `POST /api/integrations/youtrack/check`,
`GET /api/projects/{id}/integrations`, `PUT /api/projects/{id}/integrations/youtrack`,
`POST /api/projects/{id}/repositories`, `PUT|DELETE /api/projects/{id}/repositories/{repoId}`.

#### YouTrack intake

Issues of a linked YouTrack project become platform tasks when they carry the project's trigger tag (`kindevai` by
default, changeable per project). **Polling is the primary channel**: every 60 s (15–3600 s, set on the Integrations
page) the Control Plane asks YouTrack for the tagged issues updated since the project's cursor, hands each one to the
durable inbox (deduplicated by issue and `updated`) and then moves the cursor; duplicate or out-of-order deliveries
are harmless, and failures back off up to 15 minutes (honouring `Retry-After`) and show up as the integration status.
The **webhook is optional**: once the Owner sets a secret, a YouTrack workflow may `POST /api/webhooks/youtrack` with
the header `X-Kindevai-Webhook-Secret` and `{"issueId":"KIN-12","updated":<ms>}`; the platform keeps only the issue
ID and re-reads the issue through the REST API, so a webhook body never decides anything. An issue runs for the
platform account the Owner linked to the YouTrack login of **whoever applied the trigger tag** (read from the issue's
tag history, not the reporter), and only if that account may start AI in the project (the Owner or a project
member) — creating or tagging an issue in YouTrack grants nothing. If the history does not show clearly who applied
the tag, no task is created either (`tag_not_allowed`); members see the reason on the project page. Members can also **run by issue ID** (no tag needed; the member is
the initiator). API: `GET|PUT /api/integrations/youtrack/intake`, `PUT|DELETE /api/integrations/youtrack/webhook`,
`POST /api/integrations/youtrack/users`, `DELETE /api/integrations/youtrack/users/{userId}`,
`PUT /api/projects/{id}/integrations/youtrack/trigger` (Owner); `GET /api/projects/{id}/youtrack`,
`POST /api/projects/{id}/youtrack/runs` (members).

#### YouTrack write-back

A task of a YouTrack issue reports back to the issue, as the integration user (the connection's token): a comment
with the accepted plan (summary, risk, steps) and the link to approve it on the task page (`--public-url`), every
state change if the project maps task states to YouTrack states, and a final comment with the pull requests, the
agent time (CLI process time) and the documentation decision. By default the map is empty, so only comments are
written; the Owner or the project's admin sets it under **YouTrack states** on the project page (one field per task
state; empty keeps the issue's state) or with `PUT /api/projects/{id}/integrations/youtrack/states`
(`{"states":{"RUNNING":"In Progress","COMPLETED":"Fixed"}}`). A task's writes reach YouTrack one at a time in the order
they were made, so the final comment never lands before the state change. Every write is an outbox message keyed by the change
(its correlation id): a comment carries a `kindev-…` marker, so a retry after a lost response never posts twice, and
the platform's own writes coming back through the webhook or the poller never create new tasks. While YouTrack is
unavailable the writes are retried and the task page shows **Awaiting publication to YouTrack**; writes given up
show as not published with the reason and raise a **YouTrack write-back failed** alert in the Alert Center, which
closes when the task's next write is published. The implementer may update Knowledge Base sections — only of articles the
approved plan names in its documentation impact — or state `docsNotApplicable` with a reason (`DOCS_NOT_APPLICABLE`);
the decision is stored and shown on the task page. A section is recomputed on the article as it is right before the
write, and a concurrent edit makes it re-read and recompute (after three conflicts the write fails visibly).

#### GitHub App

The platform talks to GitHub only as a **GitHub App** (fine-grained PATs are post-MVP).

**One click:** **Settings → Integrations → Connect GitHub** (Owner, with a step-up) opens GitHub's "create a GitHub App" page with
the manifest filled in, for a personal account or an organisation. GitHub sends the Owner back with a one-time code, which
the platform exchanges through the outbox; the App ID, private key and webhook secret go straight into the encrypted
vault. The way back is accepted once, within 30 minutes, only in the session that started it. Without a public HTTPS
address (`--public-url`) the App is created without a webhook, because GitHub refuses one it cannot reach: CI is then
checked once a minute. A connected App is replaced only after a confirmation. GitHub Enterprise Server uses the manual way.

**Changing a working App:** a new App ID or key does not replace a working one unseen (KIN-613). It is stored apart, tested
through the outbox and taken into use only when GitHub accepts it; a refused or unanswered one is deleted and the page says
why. If repositories in use would lose access (not installed, suspended, a permission missing), the new App waits up to 24
hours: the page names them, and it takes over by itself once nothing is lost, or when the
Owner uses it anyway. The platform tests it again every hour, and once more before it is used anyway: if more would be lost
than the Owner agreed to, it goes on waiting. An App
created in one click waits the same way. A webhook secret alone applies at once, because GitHub offers no test for it.

**By hand:** on the **Integrations** page the Owner enters the App ID, the App's private key (`.pem`) and the webhook secret (16+ characters); both credentials
go into the encrypted vault and are write-only. Minimal App permissions — grant only these:

| Repository permission | Access |
|---|---|
| Contents | read and write |
| Pull requests | read and write |
| Checks | read |
| Commit statuses | read — tells a CI that reports commit statuses only from no CI (KIN-436); an App without it still works |
| Metadata | read |
| Administration | read and write — **only** if the platform deploys GitHub Actions runners ([Operating GitHub runners](#operating-github-runners)) |

Do **not** grant Workflows: agents must not change `.github/workflows`. Administration is used only by the Control
Plane, in a separate token for runner registration and labels; agents never receive it. Adding it to an existing App
takes effect only after it is approved on each installation.
Subscribe the App to the events Push, Pull request, Check suite and Check run, set the webhook URL to
`https://<your host>/api/webhooks/github`, and install it only on the repositories the platform works in.

- **Installation tokens** are minted on demand from the App's JWT, restricted to the one repository being worked on
  and to the minimal permissions above,
  cached in memory only (at most 50 minutes and never within 5 minutes of expiry) and never stored or logged.
  A project can only obtain a token for a repository registered to that project.
- **Repository state:** after the App is configured, a repository is registered, or **Refresh** is pressed, the
  platform reads (in the background, via the outbox) whether the App is installed, the default branch and whether
  `main`/`master` are protected by a ruleset or branch protection. Unprotected `main`/`master` show a warning — add a
  ruleset that only you can bypass (GitHub has none for a private repository on a Free plan, and the warning says so).
- **main/master guard:** independently of GitHub settings, every GitHub request passes a guard in code: only the
  platform's known writes are allowed (default deny — no GraphQL, settings or branch protection changes), and a write
  is refused when it targets `main` or `master` (ref update, pull request base, merge, file commit, including commits
  without an explicit branch). Only the Owner, by hand, promotes to `main`/`master`.
- **Webhooks** (`POST /api/webhooks/github`, no session) are verified with `X-Hub-Signature-256` (HMAC-SHA256,
  constant-time compare) before anything else — unsigned or forged deliveries get 401 —, scoped to registered
  repositories of the right installation (others are acknowledged and dropped), reduced to a small event and stored in
  the durable inbox, deduplicated by `X-GitHub-Delivery`. Bodies are limited to 5 MB, at most 4 are read at once.
- The GitHub API URL is `--github-api-url` / `KINDEV_GITHUB_API_URL` (default `https://api.github.com`; GitHub
  Enterprise Server: `https://<host>/api/v3`).

Owner API: `PUT|DELETE /api/integrations/github`, `POST /api/integrations/github/check`,
`GET|POST|DELETE /api/integrations/github/manifest`, `POST /api/integrations/github/manifest/return`,
`POST /api/projects/{id}/repositories/{repoId}/sync`.

### Network profiles and the network test

**Settings → Network** (Owner) manages network profiles: an upstream proxy (`http://`, `https://` or `socks5://`,
entered as a URL — credentials in it are taken out — or as fields over the API), the expected public egress IPv4/IPv6,
the enforcement mode (`off`, `monitor`, `strict`), DNS policy (runner resolver or remote DNS through the proxy),
fail-closed and an allowlist of destinations (host, `*.suffix` or CIDR with ports). The proxy password is stored
encrypted in the credentials vault and never returned; audit entries record only that it changed.

DNS, fail-closed and the allowlist act only in `strict`; in the other modes they are stored, but AI CLIs do not follow them.

Profiles are assigned along **System → Runner → Project → CLI**. A lower level may switch the proxy but never relaxes
security: enforcement, DNS and fail-closed only tighten and an allowlist only narrows, so strict egress set for the
whole installation cannot be lifted below. Allowlists refuse `*`, top-level wildcards, `0.0.0.0/0`, `::/0`, overly
wide prefixes and loopback/link-local/multicast ranges. Every change re-delivers each runner's resolved profiles with
the `runner.config.update` command (the password sealed in the command log and opened only on the authenticated
session; the runner keeps it in a `0600` file and never logs it).

The **network test** (button "Test the network") runs a preflight on a runner — proxy reachability and authentication, the observed egress IP from the
diagnostic endpoint (default `https://api64.ipify.org`, configurable per profile) compared with the expected one, and
reachability of the AI providers, GitHub and YouTrack — and shows the result, failure reason and time. On the runner
machine itself: `ai-runner test-network` (it also says whether strict egress is available there and why not).

**Public IPv4 for AI programs** (KIN-289). For now you set up the VPN or proxy on the machine yourself, and Kindevai makes sure
that AI CLIs leave from the right address. This works in every profile mode, not only `strict`.

- **Optional, per runner**: off by default, so a new runner gets AI steps without it. On the machine's page the Owner turns it on by confirming the current IPv4 (or typing addresses). Where the check is on (and on machines from before it, or already skipped) the Owner can tick "Skip the IPv4 check on this machine". Only the Owner can set or clear the skip,
  after confirming their identity, and the change is audited.
- **Where the address lives.** The confirmed address is the `expected IPv4` of the runner's network profile. It takes up
  to 8 addresses or ranges up to `/24` (IPv6: `/48`), for example for a dynamic address. The runner's profile replaces
  the system one; project and CLI profiles only add conditions and cannot weaken the runner's check.
- **When it is checked.** Before every start of Claude Code or Codex (planning, implementation, review, plan chat) the
  runner measures the address the same way the CLI connects. If the address is wrong or cannot be determined, the CLI
  does not start; the step waits (WAITING, reason `network`) and retries at the usual network interval (2 to 30 minutes).
  Only the Owner sees the addresses, on the machine page; the step's reason and the alert do not name them.
- **While a CLI works** the address is measured every minute, and within 5 seconds after the machine's network address
  changes (which is what a dropped VPN on the machine itself looks like). On a wrong address the CLI is stopped. **The
  remaining window:** seconds when a VPN on the machine drops; a little over a minute when it drops on a router, on the
  Windows host of WSL2 or at the proxy; about three minutes when the address cannot be measured. Only `strict` rules a
  leak out.
- **Proxy.** The runner passes `HTTPS_PROXY`, `ALL_PROXY`, `HTTP_PROXY` and `NO_PROXY` of its service to the CLI and
  measures through the same proxy (`http://` and `https://` are supported). A proxy in `env` of
  `~/.claude/settings.json` is taken into account for Claude Code. The proxy of a network profile does not apply to the
  CLI outside `strict`. A password in the proxy URL is then visible to the agent, like everything else of the runner's user
  outside `strict`; prefer a proxy that needs none.
- **IPv6** is measured apart. If the machine also reaches the internet over IPv6, no CLI starts until that address is
  confirmed: the confirm button stores its `/64` as well. Otherwise turn IPv6 off on the machine.
- **Not checked:** GitHub Actions runners, the runner's own `git`, a CLI you start by hand in the terminal, and VPN split
  tunnelling that sends the check address and the AI provider different ways.

**Upgrade.** Runners that are already approved keep working without the check, and the Machines page asks you to choose.
You can confirm an address once the agent is updated; an older agent cannot check. If the runner's service already has
proxy variables, the CLIs start using them once the agent is updated. On the machine, `ai-runner test-network` shows the
same.

**Strict egress** (Linux and WSL2): a step whose effective profile is `strict` runs only in a per-attempt sandbox —
new user, network and mount namespaces created by the runner without root. Inside, the only interface is the
sandbox's own loopback; nftables rejects everything else (IPv4, IPv6, DNS, UDP). The filesystem is a minimal view
(KIN-80): system directories (`/usr`, `/etc`, `/lib`, …) read-only, the attempt's worktree and state directory
writable, the repository mirror read-only (only the worktree's own index/HEAD writable), a private `/tmp`, and a
private per-attempt `HOME` holding copies of the CLI's login files only (`~/.claude/.credentials.json`,
`~/.claude.json`, `~/.claude/settings.json`, `~/.codex/auth.json`, `~/.codex/config.toml`) and of the operator's own
rules (`~/.claude/CLAUDE.md`, `~/.claude/rules`, `~/.claude/skills`, `~/.codex/AGENTS.md`, `~/.codex/skills`; bounded);
nothing is copied back, so an agent cannot change the login or settings of later runs. Of `/etc` only what programs need (users, name
resolution, TLS roots, time zone, linker) is shown. The runner's real `HOME` (SSH keys, other repositories), its data
directory (Ed25519 key, other attempts), `/opt`, `/run` (Docker, D-Bus, WSL interop), `/mnt` (Windows drives) and
everything else are absent; a CLI installed outside the system directories is exposed read-only. The only way out is the
runner's local proxy adapter, which applies the profile's allowlist and connects through the upstream proxy (HTTP
CONNECT, HTTPS proxy or SOCKS5 with remote DNS; the credentials never enter the sandbox). Before the CLI starts, a
preflight inside the sandbox must pass: proxy reachable, egress IP as expected, and direct TCP (IPv4/IPv6), DNS, a
client ignoring `HTTP_PROXY` and host sockets all blocked, the runner's `HOME` and data directory invisible, and `/`
and the system directories unwritable. Otherwise the CLI never starts and the step waits
(WAITING, reason `network`) and is retried after two minutes, doubling with every further hold in a row on the
same runner (up to 30 minutes; from the third one the Owner gets an egress alert for that runner); there is no direct
fallback. While the CLI runs, the runner checks the egress IP again every 5 minutes: a wrong IP (or two failed checks
in a row) makes the adapter cut every connection and the step waits for the network the same way. Connections the
allowlist denied are counted and reported at the end of the attempt's output. After a runner restart an adopted
strict attempt gets its proxy adapter back on the same socket, or is stopped and waits for the network. The runner reports
`strictEgress` only after a self-test sandbox verified, and the scheduler gives strict steps only to such runners
(macOS: unsupported). CLI permission bypass (`--dangerously-skip-permissions` and the like) is allowed only inside this
sandbox; even there Claude does not load the repository's own `.claude/settings*.json` (only the runner user's settings).
A repository's settings are read from the base branch and may only narrow permissions.

**Agent settings** (KIN-510): the repository's own `.claude/settings.json` and `.codex/config.toml` are the source of truth. The Control Plane keeps no copy of them and has no approval of settings lines; to change what an agent may do, change the repository's settings (or the runner's).

**Rules the agent follows** (KIN-437, every mode, Claude Code and Codex): the repository's and the runner machine's.
Claude gets copies of the repository's `CLAUDE.md`, `.claude/CLAUDE.md` and `.claude/rules/*.md` in the attempt's state
directory (an added directory; the worktree itself never is, so its settings, plugins and skills are not picked up
that way): regular files only — a symlink is never read — bounded, and an `@path` import no longer imports. Its
`.claude/skills` come as a plugin of copies: `SKILL.md` without `hooks`, `allowed-tools`, `model` and `!`command``
injections, plus text files beside it (no `scripts/`, nothing executable, no symlink). Its `.claude/agents/*.md` come
in the same plugin as subagents `repo:<name>` (KIN-449): only `name`, `description` (at most 1 KiB, a longer one is
cut and reported) and `color` are kept, and `model` is always `inherit` (the run's model, never one the repository picks) —
`tools`, `permissionMode`, `mcpServers`, `hooks` and every other key are dropped, so a subagent works under the
session's rules and never more; regular files only, at most 32, each bounded; not in read-only runs (reviewer, chat),
where subagents are off anyway. The attempt lists each agent file with its hash among the rule files. The machine's
`~/.claude/CLAUDE.md`, rules and skills load as usual. Codex loads `AGENTS.md` and skills of both by itself (a
repository `AGENTS.md` that links out of the worktree refuses the run). Codex runs with a `CODEX_HOME` of the attempt's
own: the machine's `config.toml` without its `projects` table, plus links to the login and the operator's own
`AGENTS.md`, skills, rules and prompts. Its `sessions` folder is its own too: it holds only the session the run
continues, copied in when an earlier attempt of the same task ran it on this runner, so other tasks' and the
operator's own Codex sessions are not in it. When an attempt ends, its session is copied into the task's session store
in the runner's data directory, with or without the strict sandbox; agents never write to `~/.codex/sessions`, so you
cannot `codex resume` an agent's session from your own CLI. A session the runner does not keep for the task (for
example one from before this version) is not continued: the run starts a fresh session with the task's context. The
`config.toml` is still yours, so paths it names (`model_instructions_file`, `notify`, …) lead to your files. No project is trusted, so Codex does not load the repository's
`.codex/config.toml`, MCP servers or `.codex/rules`, whichever path, parent or main clone the operator trusted. The repository's hooks, MCP servers (`.mcp.json`) and plugins never run, nor do its agents' own settings. The copies go
with the attempt.

**Commits and pull requests** are the agent's: it commits in the repository's own style and proposes the pull
request's title and description from the repository's template; the platform adds no branding, trailer or co-author.
Work it leaves uncommitted is committed as `<issue key>: <step title>`. Every commit of a task is by the runner's
**commit identity**: `--commit-identity "Name <email>"` (`KINDEV_RUNNER_COMMIT_IDENTITY`), else your global git
identity (`user.name`, `user.email` in the CLI home), else the GitHub App's bot (`<app>[bot]`, named after the App you
created; rename the App on GitHub to change it), else `Agent <agent@noreply.invalid>`. The agent's commits are put in
that name at the end of each attempt (only its own, never a published one), and attribution trailers that name anyone
else (`Co-authored-by`, `Signed-off-by`, `Reviewed-by`, `Acked-by`) are dropped; the AI vendor's own no-reply credit
stays.

**Git credentials of the agent's tools** (KIN-495): a dependency installer you allow in Claude's safe mode (`npm ci`,
`go mod download`) gets your git credential helpers and ssh only for the project's repositories and the URL prefixes in
`--agent-git-allow` (`KINDEV_RUNNER_AGENT_GIT_ALLOW`, comma-separated, e.g. `https://git.corp.example/`); any other git
URL gets none of them (no `~/.netrc` either, for git found on `PATH`), and nothing else of your `~/.gitconfig`
applies. It does not cover code the installer runs itself (install scripts) or a tool's own `git -c` (details in
the security page). `--agent-git-credentials operator`
(`KINDEV_RUNNER_AGENT_GIT_CREDENTIALS=operator`) turns the scope off.

The machine's own **hooks and MCP servers are off by default**; the machine's memory, rules and skills already apply.
To turn them on for one runner, add the flags to its `ai-runner run` command line (the `ExecStart=` of its systemd
unit, then `systemctl daemon-reload` and a restart) or set the variables in its environment:
`--agent-hooks` (`KINDEV_RUNNER_AGENT_HOOKS=1`) runs the hooks of `~/.claude/settings.json` and Codex's hooks;
`--agent-mcp` (`KINDEV_RUNNER_AGENT_MCP=1`) starts Claude's user-scope servers (`~/.claude.json`, passed with
`--mcp-config`) and those of Codex's `config.toml`. They apply to tasks that may edit, **the permission bypass inside the
strict sandbox included** (a hook then runs in the sandbox with the agent), never to reviews or chat (read-only). Without
`--agent-mcp` every Codex server is switched off with `-c mcp_servers.<name>.enabled=false` (the start-up log names
each), and a Codex `config.toml` the runner cannot parse fails Codex tasks. Each attempt lists the rule files under
**Rule files** when it is opened: repository files with their path and SHA-256 (or why one did not apply: a link, too
large, past the bounds), never the content; the runner machine's only for the Owner and the project's managers. Requirements: `nft` installed and unprivileged user namespaces enabled (Ubuntu 24.04:
`sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0`). Known limits: inside the sandbox `git add`/`git commit` by the agent fail (the mirror's
objects are read-only; the runner commits after the run); a CLI login refreshed inside the sandbox is not kept;
Linux 5.12+ is required. **Without the sandbox** (macOS, no user namespaces, or a profile
that is not `strict`) the CLI runs on the host with the runner's uid and its real `HOME`: it can read everything the
runner user can (SSH keys, the runner's key and data directory, other repositories). That is why the permission bypass
stays off there and the CLI keeps asking before acting; use strict egress for untrusted tasks.

**CLI logins and sessions on a runner** (KIN-86). The CLIs run with a CLI home: the runner user's `HOME` by default,
or a dedicated directory with `ai-runner run --cli-home <dir>` (or `KINDEV_RUNNER_CLI_HOME`; outside the data
directory, created 0700), so the runner's logins stay apart from yours. Log the CLIs in there explicitly:

```bash
claude setup-token                          # on any machine with a browser: prints a token valid for one year
ai-runner cli-login claude --cli-home <dir> # paste it (hidden prompt; or stdin, or --token-file <0600 file>)
printenv OPENAI_API_KEY | ai-runner cli-login codex --cli-home <dir> -- --with-api-key  # `codex login` with HOME=<dir>
ai-runner cli-login status --cli-home <dir>                    # what each CLI is logged in with, token expiry
```

The runner also tells the panel whether each CLI is installed, its version and whether it is signed in
(`claude auth status` / `codex login status`, the exit code only; never a token, an account or a path): on connect,
every 5 minutes and within about 15 seconds of a change to a login file (a macOS keychain login: up to 5 minutes). `GET /api/runners` carries it as `clis`, with the commands to
sign in on that machine. It is informational: routing and permissions ignore it (KIN-281).

A CLI installed, updated or removed while the runner runs needs no restart (KIN-285): every attempt looks the CLI up on
the service's `PATH` when it starts, and within about a minute the runner reports its capabilities again, so routing
follows. Running attempts are not touched. An attempt whose CLI has just gone is held for 2 minutes without using the
retry budget, then goes to another CLI or runner, or waits for one. A CLI found only outside the service's `PATH`
(`~/.local/bin`, nvm, npm's prefix) is never run: the runner logs where it is and the API says `outsidePath`.

The machine page shows this per CLI with the next step, and **Install Claude Code** / **Install Codex** when one is missing
(KIN-290; Owner, step-up, audited, one at a time). Nothing is installed by itself. The Control Plane sends only the CLI's id
(`cli.install`); the runner takes the vendor's official npm package, checks the registry's ECDSA signature with a pinned key
and the signed SHA-512, runs no package script, needs neither Node.js nor root, and installs into
`<dir>/.local/share/kindevai-clis`, which it searches after its `PATH` and only while nobody else can write there. The download
uses the proxy of the default network profile. An installation you made is never changed. The same by hand:
`ai-runner cli-install claude|codex`. On by default; `ai-runner run --cli-install=off` (or
`KINDEV_RUNNER_CLI_INSTALL=off`) turns the panel's button off. Linux, WSL2 and macOS on x64 and arm64.

The Claude token stays on the host (`<dir>/.kindev/claude-oauth-token`, 0600) and reaches Claude Code as
`CLAUDE_CODE_OAUTH_TOKEN`; it needs no refresh, so nothing is lost in the sandbox, and it is masked in attempt
output. Inside the sandbox an agent can read the login it runs with but never write the host's: login files remain
copies. A short-lived interactive login (`claude` → `/login`, Codex's ChatGPT login) also works but its refresh inside
the sandbox is lost — prefer the token (Codex: an API key). A sandboxed attempt whose CLI has no login (or an expired
token) fails before the CLI starts as a logged-out CLI: the step is held and the Owner alerted (`cli_limit`, cause
`auth`); the runner also warns at start-up and a month before the token expires. For `--resume` between attempts,
each task gets its own session store in the data directory (`cli-sessions/<project>/<task>/<cli>`), bound at
`~/.claude/projects` / `~/.codex/sessions` in the sandbox: an attempt sees its own task's sessions only, never another
task's or yours. A transcript may hold what the agent read from an attachment, so it goes when the task's chat files
do: after `--attachments-terminal-grace` for a COMPLETED or CANCELLED task, after `--attachments-failed-grace` for a
FAILED one (a retry before that resumes its session, a later one starts a new session). The Control Plane tells the
runners (`sessions.purge`, KIN-239), an offline one when it connects again; runners older than this, and stores unused
for 30 days in any case, follow the 30-day expiry. Only this store is ever removed, never `~/.claude` or `~/.codex`
of the user the runner works as. A task's store is limited to 256 MiB and 20,000 entries
(files, directories, symlinks): before each attempt the oldest session files go until it is within 3/4 of both (the
attempt's output says so), and while the attempt runs the runner measures the store every 2 seconds and stops an
attempt that goes over either limit, or whose store it cannot measure (it fails with the reason; it may overshoot
by what it writes in those seconds).
On macOS there is no strict sandbox, so no session store and no such limit: the CLI keeps its sessions in its own
home directory. A strict profile needs `api.anthropic.com` in its allowlist
for Claude Code (telemetry to `*.datadoghq.com` is optional).

### Project chat and orchestrator

Each project has a chat where the Owner and the project's managers say what they want in plain words. A read-only AI CLI
on one of the project's runners answers and may ask for actions on the project's tasks. On a computer the chat is the right
pane of the workbench; on a phone and in the Telegram Mini App it is a full-screen page (**Chat**). It is the same
conversation everywhere, with a live line showing the steps of the running turn. Other roles do not see the chat.

- **Closed list of actions:** create a task, cancel, interrupt, revise the plan of a running task, a note to the agent,
  reorder, pause, resume, answer. Anything else, or a task of another project, is refused and audited. The model cannot
  grant itself rights: each action runs as the person whose message it answers.
- **Automatic or a card.** Answers, pause, resume, reorder and notes run at once. Cancel, interrupt and plan revision run at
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

**Limits.** The assistant's CLI can read the repository checkout and may echo it into a reply; replies get only line-level
redaction (`redact.Lines`). "Named" means the task id or key appears in the text of the person who wrote the message. `create_task`
runs without a card only for an imperative at the start of a sentence or clause ("create a task ...", "please add a ticket ...";
a question, a negated clause, "issue" or "file" does not count): one automatic create per request. An auto-created task's title
and description come from your own words, taken by the server from your message, never from the model; if the model proposes
a different title or body, or anything else, it is a card to tap (KIN-556, KIN-562). At most one task is created without a tap per message; fenced and quoted lines are not read as requests.

User guide: [docs/site/content/orchestrator.md](docs/site/content/orchestrator.md).

### Approvals and risk policy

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
### Audit log

Security-relevant actions are recorded in an append-only audit log in the same transaction as the action itself:
first-run setup completed; sign-in, failed sign-in (address and reason; the login only if that account exists,
never the password; attempts refused by the rate limiter are not recorded) and sign-out; account created, disabled,
enabled, password reset or changed; invitations created, revoked or accepted; project created and member role set or
removed; runner enrollment tokens created or revoked, runners enrolled (or rejected attempts with a known token), approved, given projects, disabled, enabled or revoked (later contexts — approvals, integrations — add theirs). Records cannot be changed or deleted (database triggers
refuse it, and there is no API for it); values that look like passwords or tokens are stored as `[redacted]`. The
Owner reads the log on the **Audit log** page or at `GET /api/audit?actor=&project=&kind=&from=&to=&before=&limit=`
(newest first, `next` is the cursor for the following page); other users get `403`. No automatic retention in the MVP.

### Backup, restore and moving the installation

Besides the automatic copy taken before migrations (see [Backups and upgrades](#9-backups-and-upgrades)),
`export`/`import` back up and move an installation by hand. The Control Plane is a
single instance: besides the lock file `data/ai-platform.lock` it keeps an instance record (host, pid, heartbeat) in
the database, so a second process on the same data refuses to start — even over a network file system. A restart on the same
host takes the record over at once; from another host it expires 30 seconds after the last heartbeat, and an instance
that loses its record stops.

1. **Maintenance mode** (Owner, *Settings → Maintenance*): no new steps are handed out, running ones finish, runners
   keep reconciling, and changes in the UI/API are paused for everyone (signing in, webhooks and safety actions still work:
   cancelling a task, revoking/disabling a runner, disabling a user, rejecting an approval). A banner shows the reason and how many steps are still running. Wait until none are.
2. **Export** (works while serving; an online, consistent SQLite snapshot):
   ```bash
   ai-platform export --data-dir ./data --out backup.tar.gz --key-out backup.key
   # Docker: docker compose exec cp ai-platform export --data-dir /data --out /data/backup.tar.gz --key-out /data/backup.key
   #         docker compose cp cp:/data/backup.tar.gz . && docker compose cp cp:/data/backup.key .
   ```
   The archive holds a manifest (format, version, schema, installation id, SHA-256 of every file), the database and
   `data/artifacts/`. **The encryption key is never inside it.** You choose explicitly: `--key-out` writes it to a
   separate 0600 file, `--without-key` leaves it out and you copy the key file yourself. Whoever has both the archive
   and the key can read every stored secret — move them over different channels and delete leftover copies.
3. **Stop the old Control Plane** (`docker compose down`) so that two instances never run at once.
4. **Import** into an empty data directory on the new host:
   ```bash
   ai-platform import --data-dir ./data --archive backup.tar.gz --key backup.key
   # Docker (files readable by uid 65532):
   # docker compose run --rm --no-deps -v "$PWD:/backup:ro" cp import --data-dir /data --archive /backup/backup.tar.gz --key /backup/backup.key
   ```
   Import checks the manifest, every checksum, the database integrity, the schema version (a database from a newer
   binary is refused before anything is written), and that the key matches the database. Without the key it stops
   with an error — a new key is never generated. Then it applies pending migrations.
5. **Start** the new Control Plane, point DNS/`--public-url` at it and switch maintenance mode off. Runners reconnect
   by themselves; every Control Plane start uses a new command-channel epoch, so a restored (older) database never makes
   a runner skip new commands.

## Installation

A step-by-step deployment. The sections above describe each part in detail.

### 1. Choose the delivery profile

| Profile | Command | Use |
|---|---|---|
| Compose + HTTPS (Caddy) | `DOMAIN=ai.example.com docker compose --profile https up -d` | **A server.** The only public profile in the MVP. |
| Compose, plain HTTP | `docker compose up -d` | This machine only: `http://127.0.0.1:8080`. |
| Standalone, plain HTTP | `ai-platform serve` | This machine only, without Docker. |
| Standalone HTTPS (built-in TLS/ACME) | — | Not in the MVP. Use the Compose HTTPS profile. |

Public access, the Telegram Mini App and **remote runners need HTTPS**. Plain HTTP (and `ws://` for runners) is only
for a browser and a runner on the same host. Never publish the plain-HTTP port: Compose binds it to `127.0.0.1`.

**Control Plane host:** a Linux VPS with 1 vCPU and 1 GB RAM is enough. It needs Docker with Compose v2, a DNS
name pointing to it, and ports 80/443 open for the ACME certificate. Do not run runners, AI CLIs or other heavy
services there: agents work on the runners. Measured under `--cpus=1 --memory=1g` (KIN-42), with 8 runners running
1000 mock tasks in 33 s, the Control Plane used at most 50 MiB of RAM and 67% of the vCPU (about 11 MiB at idle).
The mock tasks skipped the pull request, CI and merge path and the YouTrack writes (no GitHub App), which add a few
outbox calls per task. Real AI tasks take minutes each, so the load is far lower. Repeat the measurement with `scripts/measure-cp.sh`.

### 2. Start the Control Plane

```bash
git clone --branch vX.Y.Z https://github.com/tr1gl1de/kindevai.git && cd kindevai   # a release: compose.yml matches it
export KINDEV_IMAGE_TAG=X.Y.Z                       # the same release
export DOMAIN=ai.example.com KINDEV_PUBLIC_URL=https://ai.example.com
docker compose --profile https pull && docker compose --profile https up -d
docker compose exec cp ai-platform setup-token     # one-time setup token, valid 1 h
```

Open `https://ai.example.com`, enter the token, and create the Owner (password: 12+ characters). `KINDEV_PUBLIC_URL`
pins the origin runners may dial, and it is the link the YouTrack comments use. Keep both variables in your shell
profile or in a systemd unit, because every later `docker compose` command needs the same values. Back up the
encryption key right away. It is generated on first start, and nothing can be decrypted without it (step 9).

#### Behind a reverse proxy (Caddy/nginx)

Already running a web server on that host? Bind the Control Plane to loopback and let the proxy serve HTTPS:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --with-caddy kindevai.example.com
# another proxy on the same host (nginx, Traefik, HAProxy):
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --listen 127.0.0.1:8080 --public-url https://kindevai.example.com --trusted-proxies 127.0.0.1/32,::1/128
```

`--with-caddy` adds `conf.d/kindevai.caddy` when your Caddyfile imports `conf.d/*`, otherwise it prints the site; it
never changes an existing file and never reloads Caddy. Ready configurations: `deploy/caddy/kindevai.caddy`,
`deploy/nginx/kindevai.conf`, and `compose.yml --profile https` with `deploy/Caddyfile` (Docker Compose with Caddy).
Any other proxy must pass the WebSocket upgrade of `/runner/connect` with a read timeout well over 30 s, keep `Host`,
allow 64 MiB request bodies (attachments: 20 MiB per file, 50 MiB per message) and set `X-Forwarded-For`/`-Proto`.

**Forwarded headers are ignored by default.** Only peers in `--trusted-proxies` (`KINDEV_TRUSTED_PROXIES`) may set the
client address (rate limits, audit) and `https` (runner connections, cookies); without it remote runners are refused.
List only the proxy: everything in those ranges can claim any address. A proxy on the host in front of the Docker
container appears as the bridge gateway: check it with `docker network inspect bridge` (usually `172.17.0.1/32`).
Session cookies are `Secure` behind a trusted proxy or when `--public-url` is that https origin.
**Upgrading:** a proxy setup that set neither must now set them, or its cookies lose `Secure` and the Mini App login
inside Telegram Web stops working.

### 3. Protect `main`/`master` on GitHub (required)

> **Required in every deployment.** For each repository the platform works in, a GitHub ruleset or branch protection
> must block direct pushes to `main`/`master` and merges into them. Only you may bypass it.

Why the platform cannot do this alone:

- A runner gets a short-lived GitHub App installation token with **Contents: write** for the repository it works
  on. GitHub scopes that token to the repository, not to a branch, so a runner or agent that leaks it can push to any
  branch, `main` included.
- GitHub's merge API (`PUT /repos/{owner}/{repo}/pulls/{n}/merge`) takes only the pull request number and does not
  pin the base branch. If someone retargets the pull request at `main` between the platform's check and the merge,
  the merge lands on `main`.
- The platform refuses every write to `main`/`master` in code (the main/master guard, the integration branch is
  never `main`/`master`), and the runner refuses to push there. Those checks protect the platform's own requests,
  but only GitHub can stop a leaked token.

Settings for each repository (**Settings → Rules → Rulesets → New branch ruleset**):

1. Target branches: `main` and `master` (add "Include default branch" if your default branch is one of them).
   Enforcement status: **Active**.
2. Rules: **Restrict updates**, **Restrict deletions**, **Block force pushes**, and **Require a pull request before
   merging**.
3. Bypass list: only you (or the repository admin role). **Never add the GitHub App.** With "Restrict updates"
   every change of the branch, a pull request merge included, is yours alone.
4. If you release from your fork of this repository, set up the `production` environment as in
   [CI and releases](#ci-and-releases).

**A private repository on a Free plan has neither rulesets nor branch protection**: GitHub offers them there only on a
paid plan (Pro, Team). Then nothing on GitHub stops a push to `main`/`master`, whoever sends it. Kindevai works as usual,
still never writes there itself, and shows the repository as not protected. Your options: a paid GitHub plan, a public
repository, or accepting the risk.

Instead of a ruleset, classic branch protection on `main`/`master` (require a pull request, restrict who can push to
you, do not allow bypassing) also works where the plan has it. After **Refresh** on the Integrations page, the repository
must no longer show the "main/master not protected" warning.

### 4. Connect GitHub (GitHub App)

The short way: Dashboard → **Settings → Integrations → Connect GitHub**, confirm on GitHub, **Install App**, then go on with step 10
([GitHub App](#github-app)). By hand:

1. In the account or organisation that owns the repositories: **Settings → Developer settings → GitHub Apps → New
   GitHub App**. Fill in **GitHub App name** (any free name) and **Homepage URL** (your dashboard's address).
2. Webhook: **Active**, URL `https://ai.example.com/api/webhooks/github` and a random webhook secret of 16+ characters.
   Keep the secret: you enter it again in step 9.
3. Repository permissions: only those listed in [GitHub App](#github-app) (Contents and Pull requests read and write,
   Checks, Commit statuses and Metadata read; Administration read and write only for GitHub Actions runners; **no** Workflows).
4. Subscribe to the events **Push**, **Pull request**, **Check suite** and **Check run**.
5. Leave **Only on this account** selected and click **Create GitHub App**.
6. Create the **private key**: in the App's settings ([github.com/settings/apps](https://github.com/settings/apps) →
   **Edit**; for an organisation: its **Settings → Developer settings → GitHub Apps**) open **Credentials → Key pairs** —
   not **Client secrets**, the tab that opens first — and click **New key**. GitHub downloads a `.pem` file; a client
   secret does not work instead of it. In the older menu (and older GitHub Enterprise Server) the button is **Generate a
   private key** at the bottom of **General**.
7. Copy the **App ID** from the App's **General** page (not the Client ID).
8. Install the App (**Install App** in the App's menu) **only on the repositories** the platform works in.
9. Dashboard → **Settings → Integrations**: enter the App ID, the private key and the webhook secret and click **Save GitHub
   App**. The connection is tested at once: it must answer "Authenticated as …" (**Test App** tests it again). Both secrets go to the encrypted vault and are write-only.
10. Per project: register each repository as `owner/name`. The integration branch is `dev` and must exist, never
    `main`/`master`. Add the test command (e.g. `make test`). CI reports **check runs** on pull requests
    (GitHub Actions does) or commit statuses (read only where there is no check run, KIN-436). A repository without any CI is
    merged after 3 minutes unless the project's autonomy requires CI; then the task is BLOCKED (reason `ci`) after 30 minutes.
    Click **Refresh**: the App must show as installed.

### 5. Connect YouTrack

1. Create a dedicated YouTrack user for the platform and a permanent token for it. The user needs to read issues
   and Knowledge Base articles, comment, apply commands (state changes), and update articles if you want KB
   write-back.
2. **Settings → Integrations** → **YouTrack** → **Set up**: enter the base URL and the token, then **Test connection**.
3. Per project, on its **Tracker** tab: link the YouTrack project by short name and choose the trigger tag (`kindevai`). Map platform users
   to their YouTrack logins: only the account of whoever applied the tag can start a task. Optionally map task
   states to YouTrack states (`PUT /api/projects/{id}/integrations/youtrack/states`) and set up the webhook. Polling
   works without it.

### 6. Telegram (optional)

1. Create a bot with [@BotFather](https://t.me/BotFather) (`/newbot`) and note its token.
2. Create the Mini App with `/newapp` and the site's HTTPS address, `https://ai.example.com/`. Telegram accepts
   only HTTPS.
3. **Settings → Telegram** (`/settings/telegram`, Owner): enter the bot username, the Mini App short name and the
   bot token. The token is stored encrypted.
4. Each user links their own Telegram account on the **Account** page (a one-time link plus a 6-digit code). Alerts
   reach linked users in Telegram.
   **Sign in with Telegram on the website:** run `/setdomain` in BotFather → your bot → the public domain of the
   first `--public-url` origin (e.g. `ai.example.com`). The login page shows the button only when a bot token is set
   and `--public-url` is HTTPS. Only accounts that already have Telegram linked can sign in this way; on the
   **Account** page a signed-in user can also link Telegram through this sign-in plus their password.
5. Optionally give the bot the Kindevai look. BotFather keeps these settings, so the platform never changes them;
   the files are in `docs/brand/telegram/`:
   - `/setuserpic` → your bot → send `docs/brand/telegram/bot-avatar-640.png` as a photo (Telegram crops it to a
     circle; the mark stays inside).
   - `/setname` → `en.name` (`Kindevai`); `/setabouttext` → `en.short_description` and `/setdescription` → `en.description` from
     `docs/brand/telegram/bot-profile.json`.
   - Mini App photo: `/newapp` (step 2) asks for a 640×360 image, later `/myapps` → your Mini App → **Edit Photo** (in some BotFather versions under **Edit App**);
     send `docs/brand/telegram/miniapp-photo-640x360.png`.
   - BotFather sets the default texts, shown in every language without its own. To show the Russian ones to users
     with Russian Telegram, run the Bot API yourself from the repository root (needs `curl` and `jq`; the token goes
     to curl through stdin, so it stays out of the shell history and the process list; each call prints `true`):

     ```bash
     read -rs BOT_TOKEN; P=docs/brand/telegram/bot-profile.json
     for f in Name:name ShortDescription:short_description Description:description; do
       printf 'url = "https://api.telegram.org/bot%s/setMy%s"\n' "$BOT_TOKEN" "${f%%:*}" |
         curl -sS -K - --data-urlencode language_code=ru \
           --data-urlencode "${f#*:}=$(jq -er ".ru.${f#*:}" "$P")" | jq -e .ok
     done
     ```

### 7. Add a runner

**Runner host:** Linux x86_64/aarch64, WSL2 with systemd, or macOS arm64/x86_64. It needs `git` and the AI CLIs
(`claude`, `codex`) on the PATH, and at least 2 GiB free per workspace. **Strict egress** (the sandbox that the CLI
permission bypass requires) is Linux/WSL2 only and needs kernel 5.12+, `nft` and unprivileged user namespaces.
Ubuntu 24.04 restricts those, so allow them persistently:

```bash
echo 'kernel.apparmor_restrict_unprivileged_userns=0' | sudo tee /etc/sysctl.d/60-kindevai-userns.conf
sudo sysctl --system
```

1. Download `kindevai-runner_<version>_<os>_<arch>.tar.gz` and `SHA256SUMS` from the same GitHub Release, verify,
   and install:
   ```bash
   sha256sum --check --ignore-missing SHA256SUMS
   tar -xzf kindevai-runner_*_linux_amd64.tar.gz ai-runner && sudo install -m 0755 ai-runner /usr/local/bin/
   ```
2. **Machines → Add machine** shows a one-time token (valid 10 minutes). Enroll with the commands at the top of
   `deploy/runner/kindevai-runner.service` (systemd, its own user), `kindevai-runner-user.service` (WSL2 or your own
   user) or `io.kindevai.runner.plist` (macOS). The token is read from a hidden prompt or a 0600 file, never from
   the command line.
3. Compare `ai-runner fingerprint` with the runner's card, then approve it for its projects. To let it start AI CLIs only from a confirmed public IPv4, turn that check on there (optional).
4. Log the CLIs in where the runner runs, as the runner's user. The credentials stay on that host:
   ```bash
   claude setup-token                               # on any machine with a browser
   ai-runner cli-login claude                       # paste the token (hidden prompt)
   printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key  # Codex: an API key
   ai-runner cli-login status
   ```
5. `ai-runner test-network` checks the egress and whether strict egress is available. Start the service with
   `ai-runner run --measure-space` if the Storage page should show the runner's space consumers.

Remote runners connect only over `wss://` (the HTTPS profile). A WSL2 machine or a laptop that sleeps is fine: its
attempts become `UNKNOWN` and are reconciled when it returns. Upgrade the Control Plane and the runners together,
to the same release.

### 8. Network profiles and proxy (optional)

**Network** page (Owner): create a profile with the upstream proxy, the expected egress IP and the allowlist, and
assign it to the installation, a runner, a project or a CLI. A `strict` profile runs the CLI in the sandbox, which
can reach only the allowlist through the proxy. It needs `api.anthropic.com` for Claude Code, plus your GitHub and
YouTrack hosts. The **network test** checks the profile from a runner before you rely on it.

### 9. Backups and upgrades

The only automatic backup is the pre-migration copy described below. Copy the encryption key once and keep it apart
from the archives (it never changes), then export regularly. Export works while the Control Plane is serving:

```bash
docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key  # once
f=backup-$(date +%F).tar.gz
docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
docker compose cp cp:/data/$f .
docker run --rm -v kindevai_data:/data busybox rm /data/$f   # the image has no shell: remove the copy from the volume
```

To move or restore, follow [Backup, restore and moving the installation](#backup-restore-and-moving-the-installation),
and never run two Control Planes on the same data. To upgrade, export first, then set the new `KINDEV_IMAGE_TAG`,
`docker compose --profile https pull && docker compose --profile https up -d`. Migrations run on start. Then
upgrade the runners.

#### Upgrading with one command

The same `install.sh` upgrades an existing installation in place. It detects the installation (binary, service file,
and the data directory named in it) even without `--upgrade`. With `--upgrade` it refuses to run when nothing is
installed:

```bash
# Control Plane (binary install), then each runner machine; add --version X.Y.Z to pin a release
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# as root for system services: ... | sudo sh -s -- runner --upgrade
# see what would change first, or run without a question (automation):
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --dry-run
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --yes
```

What happens:

1. It shows `current -> target` (the latest release, or `--version`). If they are the same, the binary stays; the
   runner's service file is still brought up to date (and the runner restarted and checked only if it changed). A service
   that is not running (set up without `--server` or `--no-service` earlier, enrolled only now, or stopped) is started,
   for both components; "Nothing to do" means it is already up.
2. It downloads the release over HTTPS and checks the SHA-256 against the release's `SHA256SUMS`. When `gh` is logged
   in and knows `gh attestation verify` (Ubuntu's package is too old; update it from https://cli.github.com) it also
   checks the build provenance (`--verify-attestation` makes that check mandatory). The new binary must run
   (`version`) before it replaces anything.
3. On a terminal it asks before upgrading; `--yes` skips the question, and without a terminal none is asked. It then
   keeps the old binary as `<binary>.prev` and swaps in the new one with a rename.
4. **Runner**: it merges the service file instead of keeping it as it is. Kindevai's own settings come from the new
   release (`Restart`, `TimeoutStopSec`, `KillMode`, the hardening options, the CI settings; your own
   `SupplementaryGroups` stay next to `docker`). Everything that is yours
   stays: every flag on the `ExecStart` line (`--max-parallel-steps`, `--allow-terminal`, `--ci-workloads`, …),
   `Environment=` variables (proxy, CLI home), `User=` and any other setting or section. Comments come from the
   template. The previous file is kept as `<unit>.bak`. When nothing changes, the file is not touched.
5. It restarts the service and checks it. **Control Plane**: `/api/health` must answer within 30 s; before migrating,
   the Control Plane itself writes the [pre-migration backup](#automatic-backup-before-migrations). **Runner**: the
   service must stay active, with no automatic restart, for 15 s.
6. **On failure it rolls back on its own** (systemd services; a macOS launchd runner is only replaced and restarted,
   and an install without a service just gets the new binary): the previous binary (and the runner's previous service file) come back and
   the service restarts. If the previous Control Plane then refuses a database the new one already migrated, the
   installer prints the newest pre-migration backup and the commands to restore it.

**From the Dashboard.** Once the Control Plane is upgraded, runners installed by this `install.sh` can be updated from
**Machines** with **Update the program** (see [Runner version and command gating](#runners)): the same SHA-256 check and
rollback, run on the server by `kindevai-runner-update.service`. The installer adds that unit, the
`--self-update` flag to the runner's service and, for a system install, a polkit rule that lets the runner start only
that unit. To opt out, set `--self-update=` (empty) on the runner's `ExecStart` line; the merge keeps it (a removed flag
would come back from the template). Both polkit rules (this one and the CI slices one) need **polkit 0.106 or newer**:
on Ubuntu 22.04 or Debian 11 (polkit 0.105) the installer warns, writes no rule and does not add `--self-update` to a
system service, so update those runners with `install.sh runner --upgrade`; CI workloads under the `kindevai-runner`
user need a newer system (for example Ubuntu 24.04 or Debian 12).

**Docker Compose.** Upgrading is a tag change. The Control Plane backs the database up by itself before it migrates;
an export as well is still a good idea:

```bash
docker compose exec cp ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # optional
sed -i 's/^KINDEV_IMAGE_TAG=.*/KINDEV_IMAGE_TAG=X.Y.Z/' .env       # or export KINDEV_IMAGE_TAG=X.Y.Z
docker compose --profile https pull && docker compose --profile https up -d
docker compose logs cp | grep -E 'backed up before applying migrations|control plane listening'
```

To roll back, set the previous tag again. If the new release migrated the database, restore the pre-migration backup
first (below). Then upgrade the runners with `install.sh runner --upgrade`.

#### Automatic backup before migrations

Migrations are forward-only and run when a new Control Plane starts. Before it applies pending migrations to an
existing database it writes a consistent copy (SQLite `VACUUM INTO`) to `<data-dir>/backups/`, named
`pre-migration-<UTC time>-v<from>-to-v<to>.db` (mode 0600), and logs `database backed up before applying migrations
path=…`. Nothing is written when the schema is already current. The newest 3 copies are kept
(`ai-platform serve --pre-migration-backups N` or `KINDEV_PRE_MIGRATION_BACKUPS=N`; `0` turns them off and logs a
warning); other files in that directory are never touched. **If the backup fails, nothing is migrated and the
Control Plane does not start** — free disk space or fix the directory's permissions and start it again. The copy
holds secrets encrypted with the installation key, which it does not contain: restore it on the same installation.

To roll back an upgrade with it (Docker paths shown; for a binary install use the data directory, e.g.
`/var/lib/kindevai`):

1. Stop the Control Plane: `docker compose stop cp` (or `systemctl stop kindevai`).
2. Replace the database with the copy and drop the old WAL files (the image has no shell):
   ```bash
   b=pre-migration-20261211T170405Z-v0061-to-v0062.db   # ls the backups directory to pick one
   docker run --rm -v kindevai_data:/data busybox sh -c \
     "cp -p /data/backups/$b /data/db/platform.db && rm -f /data/db/platform.db-wal /data/db/platform.db-shm"
   ```
3. Start **the previous release** (its `KINDEV_IMAGE_TAG` or binary). Starting the new release again instead would
   back the restored database up and migrate it once more.

#### Upgrading an existing installation

Release with GitHub Actions runner management (KIN-206). Nothing changes for installations that do not use it: the
new tables stay empty and runners without `--ci-workloads` behave as before.

1. **Back up**: `ai-platform export` as above. The migrations are additive only:

   | Migration | Adds |
   |---|---|
   | `0057_node_metrics` | `node_metrics_latest` — the last metrics sample per runner |
   | `0058_provisioning` | `ssh_known_hosts`, `provisioning_jobs` (no credentials or tokens) |
   | `0059_ghrunners` | `ghrunner_nodes`, `ghrunner_repos`, `ghrunners`, `ghrunner_decisions` (30 days) |
   | `0060_ghrunner_critical_apps` | columns `critical_apps*`, `foreign_containers`, `foreign_at` on `ghrunner_nodes` |
   | `0061_ghrunner_schedules` | columns `schedule`, `on_boot` on `ghrunner_nodes`, `schedule` on `ghrunners` |

   No existing table or column changes; they run when the new Control Plane starts.
2. **Upgrade the Control Plane** (new `KINDEV_IMAGE_TAG`, `pull`, `up -d`), then **the runners** to the same release:
   run `install.sh runner --upgrade` on each machine (it upgrades the binary, keeps the enrollment and merges the service file).
   Older runners keep working with a newer Control Plane; they just get no metrics or CI workloads.
3. **GitHub App** (only to use GitHub runners): add the Repository permission **Administration: Read and write**
   (**Permissions & events**) and approve it on each installation. Until then the existing integration works as before; only runner registration is
   refused.
4. **Enable CI workloads on a server**: new servers added with **Add machine via SSH** get it automatically. On an
   existing runner, run as root `install.sh runner --ci-workloads` — it writes the polkit rule
   `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules` (the `kindevai-runner` user may only `set-property`, `start`
   and `stop` the `kindevai-ghr*.slice` units) and merges these settings into the existing service file, keeping your
   own flags (releases before KIN-234 kept the file as it was; add them by hand there: `systemctl edit --full kindevai-runner`):
   ```ini
   [Unit]
   After=network-online.target docker.service
   [Service]
   ExecStart=/usr/local/bin/ai-runner run --data-dir /var/lib/kindevai-runner --ci-workloads
   SupplementaryGroups=docker
   Restart=always
   TimeoutStopSec=90s
   Environment=KINDEV_RUNNER_SHUTDOWN_GRACE=60s
   ```
   The installer reloads and restarts the service itself. Without the last two lines the agent stops
   its runners within 25 s on a shutdown. Requirements: Linux with Docker and the `docker` group, systemd, and a
   working strict egress sandbox — on such a server AI attempts run only in the strict sandbox (an attempt with a
   non-strict network profile is refused), because the runner's user can reach Docker.
5. **Check**: Machines shows live metrics for the server, and the GitHub runners deploy form offers it.

**Rollback.** An older `ai-platform` refuses a database migrated by a newer one (`database schema is newer`), so
roll back by restoring the export taken in step 1 with the older image (managed runners created since then are lost
from the Control Plane: remove them on GitHub and their `kindevai-ghr-*` containers and volumes on the server first).
To turn CI workloads off on a server, remove its runners, take `--ci-workloads` out of `ExecStart` and restart the
service; the polkit rule can stay or be deleted.

### 10. Connect the first GitHub runner (optional)

1. GitHub App: Administration: Read and write, approved on the installation of a **private** repository
   ([GitHub App](#github-app)).
2. **Machines → Add machine → Connect over SSH**: address, compare and trust the host key, sign in (root, or a
   user with sudo; password or key), review the checks and the plan, confirm with a step-up. Then compare the new
   runner's fingerprint on the Machines page and approve it.
3. Optionally Machines → the machine → Limits and policy: CI budget, pause under load, schedule.
4. Infrastructure → GitHub runners → **Deploy runners**: the server, the repository, count, CPU and memory (Docker mode
   `dind` by default). Wait until the progress shows the runner registered on GitHub (Settings → Actions → Runners).
5. Add the workflow from [Runners](#runners) with `runs-on: [self-hosted, kindevai]` and push.

### Checklist

- [ ] Compose HTTPS profile with a real `DOMAIN`, `KINDEV_PUBLIC_URL` set, plain-HTTP port not public.
- [ ] Encryption key exported and stored apart from the backups.
- [ ] **Rulesets or branch protection on `main`/`master` in every repository**, bypass only you, the App not
      listed. The Integrations page shows no protection warning.
- [ ] GitHub App with the minimal permissions, installed on the platform's repositories only. `dev` exists, and CI
      runs on pull requests.
- [ ] YouTrack integration user with a permanent token, projects linked, users mapped.
- [ ] Runners verified by fingerprint, approved for explicit projects, CLIs logged in, `ai-runner test-network` passes.
- [ ] GitHub runners (if used): App permission Administration approved on the installation, CI servers with
      `--ci-workloads` and the strict sandbox, runners only for trusted private repositories in `dind` or `isolated`.
- [ ] Regular `ai-platform export`.

## Docker Compose

```bash
docker compose up -d                                        # one container, http://127.0.0.1:8080
DOMAIN=ai.example.com docker compose --profile https up -d  # + Caddy with automatic HTTPS on 80/443
docker compose exec cp ai-platform setup-token        # first-run setup token
```

No `.env` is needed. The plain-HTTP port is published on the host's loopback only; public access goes through
the `https` profile (DNS for `DOMAIN` must point to the host). Data and the encryption key live in the `data`
volume — back it up as a whole. The image is distroless, runs as a non-root user with a read-only root
filesystem, and has a built-in health check (`ai-platform health`).
Behind Caddy, per-client rate limits use `X-Forwarded-For` only from the compose network
(`KINDEV_TRUSTED_PROXIES`, default `172.29.240.0/24`; change `KINDEV_SUBNET` if it collides). Base images are
pinned by digest. Without `DOMAIN` the https profile serves `https://localhost` with Caddy's internal CA.

## Development

```bash
make help             # list targets
make dev              # run the Control Plane on this worktree's port
make demo             # fake demo dataset on this worktree's port (see "Demo mode")
npm --prefix web run dev   # Vite dev server, proxies /api to the Control Plane
make test             # Go tests (-race -shuffle=on) + web unit tests + hook/script tests
make test-visual      # screenshots of key screens (themes, widths, EN/RU, Mini App) + axe; same container as CI, needs Docker
make test-visual-quick SCREENS="overview board"   # only these screens
make test-visual-pull # copy the screenshot baselines the last Visual run on dev re-recorded (.claude/rules/testing.md)
make test-demo-flow   # Playwright: the investor demo path (sign in → create task → Make a plan → merged → approve)
make demo-capture     # presentation kit: framed screenshots + core-flow recording into docs/demo/
make lint             # go vet + TypeScript typecheck
make clean            # remove build and test leftovers
```

The runner's real-CLI tests check what the installed Claude Code and Codex load and run (repository settings, MCP
servers, hooks, skills, trusted projects) against a local fake API; CI has neither CLI and skips them. Run them
locally with `claude` (verified with 2.1.348) or `codex` (0.178.0, the npm package) and `node` on `PATH`:

```bash
go test -tags=integration -count=1 -run 'TestReal(Codex|Claude)' ./internal/runner/session/adapters/cliagent/
```

Branches start from `dev` as `feature/KIN-<n>-<slug>`; pull requests target `dev`. `main` is owner-only.

### Demo mode (`make demo`)

`make demo` builds the binary and serves a reproducible fake dataset, without GitHub, YouTrack or Telegram
credentials and without any outbound call: three projects (Acme Payments, Atlas Mobile, Nimbus Data) with members
and repositories, 25 tasks in every state with plans, review rounds, pull requests, CI and merges, agent time over
30 days, a plan discussion with an attachment, two online runners, an offline one and one waiting for approval,
pending approvals, open and resolved alerts and the audit log. It prints the URL — `http://localhost:<port>` (this
worktree's port), where passkeys work (WebAuthn refuses an IP address) — and the sign-in: `demo` / `kindevai-demo`.

- The data lives in `data/demo`, recreated on every run; `make demo-clean` removes it. The seed refuses any data
  directory that is not empty, and `--reset`/`--remove` delete only a directory with the demo marker
  (`demo.json`) naming the installation inside, so a real installation can never be seeded, switched to demo mode
  or deleted by it (a copied marker is refused). The demo listens on a loopback address only: its sign-in is public.
- The header shows a **Demo data** badge. Demo mode comes from the data directory only (no flag turns it on).
- The dataset covers the 30 days before the moment `make demo` starts, so it always reads as recent; IDs are fixed.
  `make demo DEMO_NOW=2026-12-01T09:00:00Z` pins the clock instead (the visual suite does, so its screenshots are
  stable).
- It looks set up: the step-by-step setup is done, the Overview lists the integrations as **Demo** (the demo answers for
  them itself), recent completed tasks carry sample files, the online runners report their repository mirrors, and
  `build-01` offers the runner terminal — a simulated shell inside the Control Plane that starts no process and reads
  no file (the Owner's step-up still applies).
- The dataset stays as seeded: the scheduler is off and an in-process fake answers pull requests, CI and merges.
  **Make a plan** on any created task (seeded or new) plays a simulated run to the end — plan, implement (with test
  evidence and two sample files in the **Files** panel), review, publish, then the pull request's CI and the merge —
  a few seconds per phase (`--demo-pace`, default 3s); live pull request numbers continue after the seeded ones. The
  secondary **Demo** action picks how the run goes (happy path, failing step, flaky step then a retry, …). These
  controls show only in demo mode and in developer builds; outside demo mode none of it is wired.

## CI and releases

| Trigger | What runs |
|---|---|
| PR or push to `dev` / `main` | `make lint` (go vet, golangci-lint, oxlint, tsc), tests with coverage, `make vuln` (govulncheck, npm audit), `make build`, GoReleaser config check, actionlint, Docker image build + smoke test. The tests run in parts on several machines and the check `test` waits for all of them. A PR into `dev` skips what its files cannot affect (documentation only, web only: `scripts/ci-changes.sh`); pushes and PRs into `main` check everything |
| Pull request `dev` → `main` | Nothing twice: the push to `dev` has already run these checks on the same commit, and the pull request shows them. The release itself runs lint, `make vuln` and the tests again before the tag |
| Push to `dev` that touches the UI, the demo data or Go code; label `visual` on a PR; manual run of **Visual** | **Visual**: screenshots against the baselines, accessibility checks, the investor demo path. Not a merge condition; red on `dev` means the screens changed (`make test-visual-pull` takes the re-recorded baselines) |
| Green push to `dev` | **Dev build**: Control Plane and runner binaries for linux/darwin × amd64/arm64 + `SHA256SUMS` as the artifact `ai-platform-dev-<sha>` of the **Dev build** run (kept 14 days); image `ghcr.io/tr1gl1de/kindevai-dev:latest` (separate dev package) |
| Push to `main` (the owner merges `dev` into `main`) | **Production release**, automatic: computes the next version, runs the checks, passes the `production` environment, creates the tag `vX.Y.Z`, publishes the GitHub Release (archives for linux/darwin × amd64/arm64 with the web UI embedded, `SHA256SUMS`, changelog, provenance) and image `ghcr.io/tr1gl1de/kindevai:X.Y.Z`, `:X.Y`, `:latest` |
| Manual run of **Release** (Actions → Release → Run workflow), or a PR that changes the release files | **Release dry run**: the same GoReleaser snapshot and multi-arch image build, assets checked against `SHA256SUMS`, archives as the run's artifact `release-dry-run-<sha>`. Publishes nothing. On `main`, ticking **release** (optionally with a bump) publishes a release instead |

Automation never pushes to `main` or opens PRs against it. Dependabot proposes weekly updates to `dev`.
All third-party actions and images are pinned by commit SHA / digest.

**Release notes.** Each GitHub Release lists the pull requests merged since the previous tag, one line per issue
(summary, `KIN-n`, PR links), in sections: New features, Fixes, Improvements, Security, Upgrade notes and a collapsed
Maintenance list (Dependabot, CI, tests). `scripts/release-notes.sh` sorts a PR by its label if it has one
(`feature`, `fix`, `improvement`, `security`, `maintenance`, `breaking`; created by the **Labels** workflow), else by
a Conventional prefix (`feat:`, `fix:`, `docs:`…) or the first verb of its title. Upgrade notes list new database
migrations, `BREAKING CHANGE:` lines, `[major]` titles and `Upgrade note: …` lines from PR descriptions. The release
dry run shows the notes in its job summary.

For a release people should understand at a glance, write `docs/releases/vX.Y.Z.md` (Russian, then English: what is
new, what to do when updating, known limitations) and merge it before the release. The workflow puts that text on top
as written and folds the generated list under it. Without the file the notes are the generated list alone.

**Required repository settings (owner, one-time)** — workflows cannot enforce these themselves:
1. Ruleset on `main`: only you may push or merge (every push to `main` is a release).
2. Environment `production` (Settings → Environments): deployment branches **`main` only**. Add yourself as a
   required reviewer if every release should wait for your click; leave reviewers empty for fully automatic releases.
3. Package `ghcr.io/tr1gl1de/kindevai`: grant Actions write access only to this repository (dev images go to
   `kindevai-dev`). After the first release, set its visibility to **Public** so `docker pull` works without a login.
4. Tags `v*` are created by the release workflow with the Actions token. If you add a tag ruleset for `v*`, the
   Actions token can no longer create them: add a repository secret `RELEASE_TOKEN` (a fine-grained token for this
   repository with *Contents: read and write*, owned by an account on the ruleset's bypass list). The workflow uses it
   only to push the tag.

Locally: `make lint vuln build`, `make release-snapshot` (needs GoReleaser).

### How a release happens

You only merge `dev` into `main`: a pull request from `dev`, or from a `release/vX.Y.Z` branch cut from a green
`dev` so that `dev` can move on. The **Release** workflow then:

1. computes the version from the highest `vX.Y.Z` tag on `main` (`scripts/next-version.sh`): the first release is
   `v0.1.0`; afterwards a patch bump, a minor bump if a commit since the last release has `[minor]` in its title,
   a major bump for `[major]` or a `BREAKING CHANGE:` footer line. A title is a commit's first line or the title
   of the merged pull request, so the easiest place for a marker is the title of the `dev` → `main` pull request;
2. runs lint, `make vuln` and the tests on that commit, then waits for the `production` environment;
3. creates the tag and publishes the GitHub Release and the image, all in the same run.

A commit of `main` that already has a tag is not released again. Releases run one at a time, so two quick merges
never get the same version; if several pushes queue up, the newest one is released. If a run fails after creating
the tag, use **Re-run failed jobs**: a tag without a GitHub Release is published again under the same version. To choose the bump yourself, run
**Actions → Release → Run workflow** on `main` with **release** ticked and a bump. Without **release** the run is a
dry run that publishes nothing; use it on `dev` to rehearse a release.

## Brand

Kindevai Brand System v1.0: write the name as **Kindevai** in text (the lowercase *kindevai* exists only inside the
logo artwork; identifiers such as `kindevai-runner` keep their spelling). Palette: Honey `#FFB928` (main action),
Charcoal `#242420` (text), Cream `#F9F6EC` (background), Sage `#899680` (supporting graphics). Use
`docs/brand/lockup-light.svg` on light backgrounds and `lockup-dark.svg` on dark ones; do not stretch, recolour or
set the wordmark in a font. The web UI uses Nunito Sans and JetBrains Mono, bundled from Fontsource (SIL Open Font
License 1.1) — the browser never loads fonts from a third-party CDN. Icons are
[Lucide](https://lucide.dev) (ISC); its notice ships with the app as `/third-party-licenses.txt`.

## License

See [LICENSE](LICENSE).
