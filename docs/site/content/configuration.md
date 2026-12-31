# All settings and flags

Every Control Plane setting is a flag of `ai-platform serve`; most have an environment variable of the same name
(`KINDEV_*`). A flag on the command line wins over the variable. Run `ai-platform serve -h` or `ai-runner run -h` for
the authoritative list of your version.

## Control Plane (`ai-platform`) { #control-plane }

### Commands

| Command | Purpose |
|---|---|
| `serve` | run the Control Plane |
| `setup-token` | print the one-time first-run setup token (`--data-dir`) |
| `health` | exit non-zero unless `/api/health` answers 200 (`--url`, `--timeout`); the Docker health check |
| `recover-owner` | print a one-time Owner recovery link (`--data-dir`, `--public-url`, `--login`) |
| `export` | online backup archive (`--data-dir`, `--out`, `--key-out` or `--without-key`, `--key-file`) |
| `import` | restore into an empty data directory (`--data-dir`, `--archive`, `--key`, `--key-file`) |
| `demo` | serve the fake demo dataset on loopback (used by `make demo`) |
| `version` | print the version |

### `serve` flags

| Flag | Variable | Default | Meaning |
|---|---|---|---|
| `--addr` | — | `127.0.0.1:8080` | listen address |
| `--data-dir` | `KINDEV_DATA_DIR` | `./data` (`/data` in the image) | SQLite, keys, artifacts; created if missing |
| `--key-file` | — | `<data-dir>/secrets/master.key` | encryption key file |
| `--public-url` | `KINDEV_PUBLIC_URL` | — | comma-separated public origins (e.g. `https://kindevai.example.com`); runner connections for any other host are refused; used in links (YouTrack, Telegram, shares) and as the address your machines use for the panel's tools in [chats](orchestrator.md#tools) and for your own [MCP](mcp.md) clients |
| `--trusted-proxies` | `KINDEV_TRUSTED_PROXIES` | none | CIDRs of reverse proxies whose `X-Forwarded-*` headers are trusted (same host: `127.0.0.1/32,::1/128`) |
| `--runner-plain-ws-peers` | `KINDEV_RUNNER_PLAIN_WS_PEERS` | — | CIDRs treated as this host for plain `ws://` runners besides loopback (the Compose gateway) |
| `--github-api-url` | `KINDEV_GITHUB_API_URL` | `https://api.github.com` | GitHub Enterprise Server: `https://<host>/api/v3` |
| `--runner-output-retention-days` | `KINDEV_RUNNER_OUTPUT_RETENTION_DAYS` | `14` | days runner output is kept after its execution finished |
| `--runner-event-retention-days` | `KINDEV_RUNNER_EVENT_RETENTION_DAYS` | `30` | days other runner events are kept |
| `--runner-output-limit-mb` | `KINDEV_RUNNER_OUTPUT_LIMIT_MB` | `1024` | total stored runner output; oldest finished output is evicted first |
| `--attachments-quota-mb` | `KINDEV_ATTACHMENTS_QUOTA_MB` | `2048` | total files of plan chats, [cards](card.md#limits) and [chats with the orchestrator](orchestrator.md#files); `0` turns uploads off |
| `--attachments-terminal-grace` | `KINDEV_ATTACHMENTS_TERMINAL_GRACE` | `1h` | remove the files of a COMPLETED or CANCELLED task, or of a card in Done, and the task's CLI sessions on the runners after this; `0` = with the next sweep |
| `--attachments-failed-grace` | `KINDEV_ATTACHMENTS_FAILED_GRACE` | `168h` | remove a FAILED task's attachment files and its CLI sessions on the runners after this (a retry cancels it); `0` = the terminal grace |
| `--attachments-max-age-days` | `KINDEV_ATTACHMENTS_MAX_AGE_DAYS` | `30` | remove sent attachment files of a task still open after this many days; `0` = off |
| `--artifacts-quota-mb` | `KINDEV_ARTIFACTS_QUOTA_MB` | `2048` | total agent artifacts; `0` = no quota |
| `--artifacts-retention-days` | `KINDEV_ARTIFACTS_RETENTION_DAYS` | `0` | delete artifacts older than N days (`0` = keep with their task or project) |
| `--artifact-shares` | `KINDEV_ARTIFACT_SHARES` | `true` | allow one-time/TTL share links at `<public-url>/s/<token>` |
| `--cli-usage-high-notice` | `KINDEV_CLI_USAGE_HIGH_NOTICE` | `false` | also notify at 90% of a CLI usage window |
| `--live-thinking` | `KINDEV_LIVE_THINKING` | `true` | show live what the agent of a running attempt thinks; it is never stored. `false`: runners neither send it nor ask the CLI for it |
| `--runner-slot-ceiling` | `KINDEV_RUNNER_SLOT_CEILING` | `6` | the most workflow steps a runner runs at once (1..64). A runner with no limit gets 6; `ai-runner run --max-parallel-steps` and the Owner's per-runner limit can lower it, never raise it above this ceiling. A set but non-numeric value stops the start |
| `--live-answer` | `KINDEV_LIVE_ANSWER` | `true` | show a task chat answer while the AI program writes it, separately from the thinking; it is never stored, only the finished answer is. `false`: the answer appears when it is complete |
| `--pre-migration-backups` | `KINDEV_PRE_MIGRATION_BACKUPS` | `3` | copies of the database kept in `<data-dir>/backups`, taken [before an update changes it](upgrading-reference.md#pre-migration-backup) (1..100); `0` takes none |
| `--terminal-recording` | `KINDEV_TERMINAL_RECORDING` | `false` | record runner terminal output (never input) as asciicast |
| `--terminal-recording-retention-days` | `KINDEV_TERMINAL_RECORDING_RETENTION_DAYS` | `30` | days recordings are kept |

### Docker Compose variables

| Variable | Default | Meaning |
|---|---|---|
| `KINDEV_IMAGE_TAG` | `local` (builds from source) | image tag to run, e.g. `X.Y.Z` or `latest` |
| `DOMAIN` | — | public name for Caddy's certificate (`--profile https`); without it Caddy serves `https://localhost` |
| `KINDEV_PUBLIC_URL` | — | passed to `--public-url` |
| `KINDEV_PORT` | `8080` | loopback port published on the host |
| `KINDEV_SUBNET` | `172.29.240.0/24` | Compose network; also the trusted proxy range |
| `KINDEV_RUNNER_PLAIN_WS_PEERS` | `172.29.240.1/32` | the Compose gateway, so a runner on this host can use `ws://` |

## Runner (`ai-runner`) { #runner }

### Commands

| Command | Purpose |
|---|---|
| `enroll --server URL` | register with a one-time token (hidden prompt, stdin or `--token-file <0600 file>`; `--token` is refused) |
| `fingerprint` | print the key's `SHA256:` fingerprint to compare before approving |
| `run` | the daemon |
| `test-network` | egress check and whether strict egress is available here |
| `cli-login claude\|codex\|status` | log the AI programs in for the runner (`--cli-home`, `--token-file`) |
| `cli-install claude\|codex` | install Claude Code or Codex for the runner, or update the copy installed this way (`--cli-home`, `--data-dir`) |
| `version` | print the version |

All commands take `--data-dir` (default `/var/lib/kindevai-runner` as root, otherwise
`$XDG_DATA_HOME/kindevai-runner` or `~/.local/share/kindevai-runner`).

### `run` flags

| Flag | Variable | Default | Meaning |
|---|---|---|---|
| `--projects` | `KINDEV_RUNNER_PROJECTS` | all granted | comma-separated project ids this runner accepts |
| `--git-base-url` | `KINDEV_RUNNER_GIT_BASE_URL` | `https://github.com` | where repositories are fetched from; tokens go only to this host |
| `--workspace-min-free-mib` | — | `2048` | free space needed before a workspace is prepared |
| `--cli-home` | `KINDEV_RUNNER_CLI_HOME` | the user's `HOME` | dedicated home for CLI logins |
| `--cli-install` | `KINDEV_RUNNER_CLI_INSTALL` | `on` | [install of Claude Code / Codex from the panel](runners-reference.md#cli-install): `on` or `off` |
| `--sdk-install` | `KINDEV_RUNNER_SDK_INSTALL` | `on` | [install a missing Go or Node.js for a step](runners-reference.md#sdk-install) by itself: `on` or `off`. Never as root, whatever is set. A project's Owner has [a switch too](autonomy.md#sdk) |
| `--max-parallel-steps` | — | `0` (no own limit) | most workflow steps assigned at once; the panel's `--runner-slot-ceiling` still applies |
| `--commit-identity` | `KINDEV_RUNNER_COMMIT_IDENTITY` | your git identity | `Name <email>`: author and committer of every commit of a task on this machine. Without it: `user.name` and `user.email` of the CLI home, else the GitHub App's bot, else a neutral name |
| `--agent-hooks` | `KINDEV_RUNNER_AGENT_HOOKS` | off | let the AI programs run this machine's own hooks in tasks that may edit; never in read-only runs, and the repository's hooks never run. [They are not limited by the agent's permissions](security.md#machine-extensions) |
| `--agent-mcp` | `KINDEV_RUNNER_AGENT_MCP` | off | let the AI programs start this machine's own MCP servers, under the same rules. [Same warning](security.md#machine-extensions) |
| `--agent-git-credentials` | `KINDEV_RUNNER_AGENT_GIT_CREDENTIALS` | `scoped` | which [git credentials](security.md#sandbox) the programs an agent runs get: `scoped` (the project's repositories and `--agent-git-allow`) or `operator` (your own for every address) |
| `--agent-git-allow` | `KINDEV_RUNNER_AGENT_GIT_ALLOW` | — | comma-separated address prefixes whose git dependencies may use your credentials too |
| `--self-update` | `KINDEV_RUNNER_SELF_UPDATE` | empty (off); `install.sh` sets it with systemd | `system` or `user`: allow [updates from the panel](upgrading-reference.md#update-agent) |
| `--update-state-dir` | `KINDEV_RUNNER_UPDATE_STATE_DIR` | `/var/lib/kindevai-runner-update` or `~/.local/state/kindevai-runner-update` | with `--self-update`: where the update unit leaves its result |
| `--measure-space` | — | off | measure space consumers every 6 h (Storage page) |
| `--usage-probe` | — | off | refresh Claude Code limits with a zero-token `claude -p /usage` |
| `--repo-seed owner/name=/abs/path` | `KINDEV_RUNNER_REPO_SEEDS` | — | fill a mirror from a local checkout (repeatable) |
| `--allow-terminal` | — | off | allow the Owner's terminal on this host (outside the sandbox) |
| `--terminal-shell` | — | `$SHELL`, else `/bin/sh` | the terminal's shell (absolute path) |
| `--terminal-sessions` | — | `1` | concurrent terminal sessions (1–3) |
| `--ci-workloads` | — | off | run GitHub Actions runners in Docker (root-equivalent) |
| `--allow-host-socket` | — | off | with `--ci-workloads`: allow `host-socket` runners |
| `--dind-image-repos` | — | `docker.io/library/docker` | with `--ci-workloads`: allowed dind image repositories |
| — | `KINDEV_RUNNER_SHUTDOWN_GRACE` | `25s` (the CI service file sets `60s`) | time to stop CI runners on a host shutdown (Go duration, 5s–10m) |

## Installer (`install.sh`)

See [Installation → Installer options](installation-reference.md#variants). `… | sh -s -- --help` prints them for the current
version.

## Settings in the panel

Most behaviour is configured in the UI, stored in the database and audited:

| Where | What |
|---|---|
| **Integrations** | GitHub App, YouTrack connection, polling interval, webhook secrets, user mapping |
| **Project** | [task source and board](tracker.md), repositories, integration branch, test command, YouTrack project, trigger tag, state mapping, risk policy, AI agents |
| **Agents** | CLIs enabled, role routing (planner / implementer / reviewer), emergency stop |
| **Network** | proxy, expected egress IP, enforcement mode, DNS policy, allowlist |
| **Settings → Telegram** | bot, Mini App |
| **Machines** → the machine → **Limits and policy** | CI budget, pause under load, schedule, `onBoot` (governor thresholds: API) |
