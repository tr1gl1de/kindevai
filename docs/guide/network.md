# Network profiles and the network test

[Русская версия](network.ru.md) · [← README](../../README.md)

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
(KIN-290; Owner, step-up, audited, one at a time). An AI CLI is never installed by itself. The Control Plane sends only the CLI's id
(`cli.install`); the runner takes the vendor's official npm package, checks the registry's ECDSA signature with a pinned key
and the signed SHA-512, runs no package script, needs neither Node.js nor root, and installs into
`<dir>/.local/share/kindevai-clis`, which it searches after its `PATH` and only while nobody else can write there. The download
uses the proxy of the default network profile. An installation you made is never changed. The same by hand:
`ai-runner cli-install claude|codex`. On by default; `ai-runner run --cli-install=off` (or
`KINDEV_RUNNER_CLI_INSTALL=off`) turns the panel's button off. Linux, WSL2 and macOS on x64 and arm64.

**Step tools (SDKs).** A step's capabilities name tools: `go`, `node`, `npm`, `python3`, `git`, `make`, `docker`. The
runner no longer reports only what is on its service's `PATH` (a Go in `/usr/local/go/bin` or a Node under nvm made the
task wait with `no runner of this project has go`):

- **Found.** After the `PATH` the runner looks in a closed list of places (context `internal/runner/sdkfind`):
  `/usr/local/go/bin`, `~/sdk/go*`, `~/go/bin`, `~/.local/bin`, Homebrew (`/opt/homebrew`, `/home/linuxbrew/.linuxbrew`,
  `~/.linuxbrew`), nvm, fnm, Volta, mise, asdf, pyenv, `~/.docker/bin`, then `/usr/local/bin` and `/usr/bin`; of a
  version manager the highest version. A candidate must be an executable regular file whose symbolic links, each one of
  the chain, stay inside its installation, and the file and its directories up to the installation's root must belong
  to root or the runner's user with no write access for anyone else (a group only when the runner's user is in it).
  Capabilities carry it with `origin: "found"` (`path` on the `PATH`, `installed` for the runner's own). Found
  directories go on the AI CLI's `PATH` after the service's; a tool in a place the runner's user can write is never run
  for its version (the version comes from the directory's name or Go's `VERSION` file). In the strict sandbox only
  tools in the system directories count.
- **Installed.** Go and Node.js (with npm) the runner installs itself when a step needs them and the attempt would not
  have them (context `internal/runner/sdkinstall`, modelled on the CLI install). Pinned hosts over `https` only:
  `go.dev` and `dl.google.com`, `nodejs.org`; a redirect off the list is refused (`source`). SHA-256 from the official
  index is mandatory; for Node the signature of `SHASUMS256.txt` is checked with the pinned release keys. The download
  uses the proxy of the default network profile; a strict profile without a proxy is `network_profile`. The archive is
  bounded (400 MB, 1 GB and 60 000 entries unpacked; no path out of it, no hard links, only Node's own `npm`, `npx` and
  `corepack` links), unpacked beside its final place and moved there atomically: `<data dir>/sdks/<sdk>/<version>`,
  private to the runner's user, read-only afterwards, tried once (`go version`, `node --version`). No root; as root
  nothing is installed. 1 GB must be free, one install takes at most 20 minutes.
- **Version.** The checkout picks it, as data: `go.mod` `toolchain`, `.go-version`, `go.mod` `go` (a lower bound);
  `.nvmrc`, `.node-version`, `package.json` `engines.node`. A strict `X.Y.Z` is that version, a plain range (`22`,
  `>=20 <23`, `^22.3.0`) the newest published one in it; anything else (an alias, a pre-release, a URL, a command) asks
  nothing and the default is installed (Go: newest stable; Node: newest LTS). Allowed: Go 1.21 ≤ v < 2, Node 20 ≤ v < 40;
  outside it the install is refused with `version`. Untrusted input never names a URL, a command or a path, and the
  Control Plane sends only capability names and the project's on/off.
- **Reuse and cleanup.** A release is shared by all tasks; parallel requests for one release cause one download. The 3
  most recently used versions of an SDK stay, an older one goes after 24 h without use, never while an attempt holds
  it. A default version is checked against the index again after 30 days.
- **Journal.** `<data dir>/sdk-installs.jsonl`, one line per install or reuse: time, SDK, tools, version, source, file,
  SHA-256, task/step#fence. The Control Plane audits `runner.sdk_installed` / `runner.sdk_install_failed` and tells the
  task's chat.
- **Routing.** A missing tool the runner would install is advertised as `installable`; the scheduler counts it as
  present, so the step is placed instead of waiting. The install runs before the CLI starts (preparation phase `sdk`);
  `execution.started` reports the SDKs, and the capabilities are sent again at once, so waiting tasks are placed
  without a restart. A failed install ends the attempt with code `sdk_install` and a fixed reason (`disabled`,
  `platform`, `version`, `source`, `network_profile`, `proxy`, `download`, `verification`, `package`, `no_space`,
  `directory`, `does_not_run`, `interrupted`, `timeout`, `internal`); the CLI never starts and no retry budget is used.
  That runner's installable tools do not count for the step again until it reports its capabilities after the failure
  and 10 minutes have passed; if no other runner can take the step, the task is `BLOCKED` (`runner`) with the code and
  what the Owner does.
- **Switches.** `ai-runner run --sdk-install=off` (`KINDEV_RUNNER_SDK_INSTALL=off`) for a machine; the project's
  setting **Missing SDKs** (Autonomy tab, Owner only, on by default) for a project. Either one, or running as root,
  stops installs and the `installable` list; what was found or already installed is still used. `python3`, `git`,
  `make` and `docker` are only looked for. New protocol fields are optional, so a runner and a Control Plane of
  different releases work together. User-facing page: `docs/site/content/runners-reference.md#sdk`.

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
