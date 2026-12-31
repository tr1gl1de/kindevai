# Security model

Kindevai lets AI agents change your code. Its design assumes that **task text, repository files and CLI output are
untrusted** and must never widen anyone's permissions.

## Trust boundaries

```mermaid
flowchart LR
  subgraph trusted["Trusted"]
    O["Owner<br/>(passkey / password / Telegram,<br/>step-up for dangerous actions)"]
    CP["Control Plane<br/>policy, approvals, guards, vault"]
    GHR["GitHub rulesets<br/>on main/master"]
  end
  subgraph semi["Your machines"]
    R["ai-runner daemon<br/>Ed25519 identity, approved per project"]
  end
  subgraph untrusted["Untrusted"]
    T["Task text, YouTrack issue,<br/>KB articles"]
    REPO["Repository files<br/>(AGENTS.md, CLAUDE.md, …)"]
    AI["AI CLI process<br/>and its output"]
  end
  O --> CP
  CP -- "signed commands over WSS" --> R
  R -- "sandbox: worktree, no HOME,<br/>egress via allowlist proxy" --> AI
  T -. "fenced as data" .-> AI
  REPO -. "reported with SHA-256" .-> CP
  AI -. "masked, size-capped output" .-> CP
```

## Layers of protection

| Layer | What it does |
|---|---|
| **Approvals and risk policy** | A deterministic evaluator applies the project's rules (paths, migrations, auth/security, schema); it can only raise the AI's proposed risk. Work starts without asking; a merge into `dev` waits for the Owner with review, and at L2/L3 also with **Full** [agent autonomy](autonomy.md) (changing it needs a step-up, is audited, and is read again at every merge; nothing in a task or repository can change it). Approvals are bound to a plan version and its hash. |
| **Scope check** | Files changed outside the plan's list are shown to you when a merge waits for your review, but do not stop the step; the merge gate rates every changed file against the risk policy. Only an attempt that ends without a changes report is stopped. |
| **Independent review and real tests** | The runner runs the repository's test command itself; a separate reviewer (another CLI when possible, read-only) must approve. |
| **CI and merge gate** | Failing or running CI is never merged; a merge is a merge commit pinned to the expected head SHA. A repository without any CI is merged after a wait, unless **Require CI** is on. |
| **`main`/`master` guard** | Every GitHub request passes a default-deny guard in code: only the platform's known writes are allowed and any write targeting `main`/`master` is refused. Plus the required [rulesets](installation.md#protect-main). |
| **Least-privilege GitHub tokens** | Installation tokens are minted per repository with minimal permissions, cached in memory only, and handed to git through a credential helper — never in arguments, environment, files or remote URLs. Agents never get *Administration*. |
| **Encrypted vault** | Credentials (GitHub App key, YouTrack and Telegram tokens, proxy passwords) are encrypted with AES-256-GCM under `master.key` and are write-only in the API. |
| **YouTrack issues** | The panel keeps a copy of titles, states, assignees and tags, not of descriptions, comments or files, and [says who sees them](youtrack-issues.md#who-sees): it shows what the token's user sees, which may be more than a member sees in YouTrack. |
| **Audit log** | Append-only (database triggers refuse changes), values that look like secrets stored as `[redacted]`. |

## The runner sandbox { #sandbox }

On Linux and WSL2, a step whose network profile is `strict` runs in a **per-attempt sandbox** built by the runner
without root:

- **Network**: new user, network and mount namespaces; nftables rejects everything except the runner's local proxy
  adapter, which applies the allowlist and goes through your upstream proxy. Direct TCP, DNS and UDP are blocked.
- **Filesystem**: system directories read-only; only the attempt's worktree and state directory writable; the
  repository mirror read-only; a private `/tmp`; a private `HOME` with **copies** of the CLI login files only. The
  runner's real `HOME` (SSH keys), its data directory and key, `/run` (Docker socket), `/mnt` (Windows drives) are
  absent.
- **Preflight**: before the CLI starts, a check inside the sandbox must prove the proxy works, the egress IP is as
  expected and direct connections, DNS and host sockets are blocked. Otherwise the CLI never starts — there is no
  direct fallback.
- **Permission bypass** (`--dangerously-skip-permissions` and the like) is the Owner's switch and works with or without the optional sandbox; a strict profile you assigned must still verify (fail-closed). Without a sandbox the CLI has the runner user's rights on the host.
- **Your own hooks and MCP servers** <span id="machine-extensions"></span> are off unless you start the runner with
  `--agent-hooks` or `--agent-mcp`, and never run in read-only runs (reviews, chats). They are programs of their own: the
  agent's permission rules do not limit what they do, and text in a task can steer the agent into using an MCP tool.
  Without the sandbox they run with everything the runner's user can reach: files, network, keys. Inside the strict
  sandbox they are confined like the AI program itself, so a script or server from your home folder may be missing there;
  they can still read the copies of the CLI login and settings files. Turn them on only for what you would let any task use.
- **Repository settings narrow only.** A repository's `.claude/settings.json` and `.codex/config.toml` are read from the
  base branch, never from the agent's working copy; only permission rules are taken, and hooks, env, MCP servers and
  bypass switches are ignored. The runner machine's own `~/.claude` and `~/.codex` belong to its operator and apply as is.
  What the agent gets is the platform's limits ∩ the machine's settings ∩ the repository's narrowing: its `deny` and
  `ask` rules apply in every mode (the sandboxed bypass included), an `allow` rule only when the machine already allows
  the same rule or the whole tool. For Codex only `sandbox_mode = "read-only"` and `network_access = false` are taken,
  and only in the safe mode: the Codex permission bypass turns Codex's own sandbox off, so they have nothing to narrow
  there (the runner logs a warning; the strict sandbox confines the run).
- **Read-only git in the safe mode.** Claude's safe mode refuses shell commands, so the platform allows only
  `git log`, `git show`, `git diff`, `git status`, `git rev-parse` and the listing forms of `git branch`. Its deny rules
  refuse, in any git command, `--output`, `--ext-diff`, `--textconv`, `--no-index`, the global `-c`, `-C`, `--git-dir`,
  `--work-tree`, `--exec-path`, shell expansions (`$`, backticks, brace lists) and `git push`, `git commit`,
  `git config`; a compound command runs only when every part is allowed. Deny rules beat every allow rule, the
  machine's included, and the repository's own rules can only narrow this further. Claude Code itself refuses writes to
  `.git`, a `HEAD` or anything under a `.git` directory, so the agent cannot repoint the worktree at a git directory of
  its own. Outside the sandboxed bypass, configuration given on the command line switches off fsmonitor, hooks, the
  pager and gpg for every git the agent's programs run, and the agent's own read-only git commands (the six above, run
  through a git the runner puts first on the agent's `PATH`) also read no system or global git configuration (none of
  the operator's `~/.gitconfig`), ignore the operator's `GIT_PAGER`, `GIT_EXTERNAL_DIFF` and `GIT_CONFIG_PARAMETERS` and
  reach no remote (`protocol.allow=never`, no ssh). A dependency installer you allow in the safe mode (`npm ci`,
  `go mod download`) still fetches git dependencies, but with **scoped git credentials**: the runner gives every
  program of the run its own global git configuration (`GIT_CONFIG_GLOBAL` in the attempt's state directory) whose only
  credential helper and ssh command pass a request on to yours (credential helpers, `~/.git-credentials`, ssh keys)
  only for the project's repositories on the runner's git host and the URL prefixes you list with
  `--agent-git-allow` (`KINDEV_RUNNER_AGENT_GIT_ALLOW`, e.g. `https://git.corp.example/,git@github.com:acme/`). A git
  URL the agent writes into a manifest outside them gets none of your credential helpers, and over ssh it is refused
  (`GIT_SSH_COMMAND` points at the runner's ssh, so a tool that sets its own only when unset, as npm does, keeps it).
  Nothing else of your `~/.gitconfig` applies to those programs (no `url.insteadOf`, `http.extraHeader`, includes), a
  repository the agent creates cannot add a helper or ssh command of its own, and git found on the agent's `PATH` runs
  with a `HOME` of the runner's, so your `~/.netrc` is not read. With a `--git-base-url` that is no https/http URL
  (e.g. `file://`), only `--agent-git-allow` gets credentials and the runner logs a warning. **Not covered:** code an
  allowed installer runs itself (install scripts) can read your files, `~/.netrc` included; a tool's own
  `git -c credential.helper=…` beats the scope; a git started by absolute path (not through `PATH`) still reads
  `~/.netrc`. `--agent-git-credentials operator`
  (`KINDEV_RUNNER_AGENT_GIT_CREDENTIALS=operator`) restores your own configuration for every URL. The attempt's commit identity still
  comes from `GIT_AUTHOR_*`/`GIT_COMMITTER_*`. Codex runs commands inside its own sandbox in the safe mode and needs no
  list.
- **A repository is never a trusted Codex project.** Codex loads a project's `.codex/config.toml` and `.codex/rules`
  when the machine's `config.toml` trusts that path or the main clone of a worktree; such a project could start MCP
  servers on the host and let commands out of Codex's sandbox (checked with Codex 0.178.0, in a read-only chat too).
  Each Codex run therefore gets a `CODEX_HOME` of the attempt's own whose `config.toml` is the machine's without its
  `projects` table, and the worktree is also named untrusted on the command line. A project's `notify`, profiles and
  model providers are not applied by Codex even when it is trusted (tested too).
- **A Codex run sees only its task's sessions.** The `sessions` folder of the attempt's `CODEX_HOME` is its own, not
  the machine's `~/.codex/sessions` (which holds every task's sessions and the operator's own). It holds only the
  session the run continues, copied in when an earlier attempt of the same task ran it on this runner; another task's
  session cannot be continued there, and one the runner does not keep is not continued: a fresh session starts with
  the task's context. When an attempt ends, the runner copies its session — only that file, only when its first line
  names that session, never a symlink, within the store's quota — into the task's session store in the runner's data
  directory, with or without the strict sandbox, so the next attempt and a chat can continue it. Agents never write to
  `~/.codex/sessions`: your own sessions and the usage limits read from them stay yours, and you cannot `codex resume`
  an agent's session from your own CLI. A chat's own session is not kept. In the strict sandbox the agent's HOME shows
  the task's store and nothing of the host's. The run's `config.toml` is the machine's: paths it names
  (`model_instructions_file`, `notify`, …) still lead to the operator's files. Outside the strict sandbox Codex's own
  sandbox can still read files of the runner's user, `~/.codex` included: only the strict sandbox hides them.
- **What is tested, and how.** A hostile repository (settings with `allow`, hooks, `env`, MCP servers,
  `bypassPermissions`, extra directories, `apiKeyHelper` and plugins; `.mcp.json`; agents with MCP servers; skills with
  tool grants, hooks, scripts and shell injections; `CLAUDE.md`, rules and `AGENTS.md` linked out of the worktree; a
  Codex config with MCP servers, `notify`, profiles, providers and `danger-full-access`; Codex rules) runs through the
  runner against fake CLIs in the safe mode, the bypass and a read-only chat, for Claude and Codex. They prove that
  **nothing of it is passed to the CLI**: not in its arguments, its environment or the files handed to it, and a linked
  `AGENTS.md` stops a Codex run. What a CLI could still **load by itself** from its working directory is checked
  against the real Claude Code 2.1.348 and Codex 0.178.0 with a fake API: Claude loads none of the repository's
  settings, agents, commands, hooks or MCP servers (its skills only as the runner's sanitised copies); Codex loads no
  config, MCP server, rules or `notify` of the repository, whatever the machine trusts. These real-CLI tests run where
  the CLIs are installed, not in CI.

!!! warning "Without the sandbox"
    On macOS, or with a profile that is not `strict`, the CLI runs on the host as the runner user and can read what
    that user can (SSH keys, other repositories). The permission bypass then stays off and the CLI asks before
    acting. Use strict egress for untrusted tasks.

## Chats and the tracker { #chats }

A chat and an agent read text that other people and programs wrote: titles, descriptions and comments of tasks, chat lines,
repository files. All of it is untrusted data.

- **What a chat sees** is what the person writing to it may see: the main chat only the projects they manage now, a project
  chat its project, a task's agent and chat their task's project. Rights are checked again at every call. Text that only some
  people see in YouTrack is not given to them, and the YouTrack token never leaves the panel.
- **What a chat does** goes through one list of operations, under your rights, and is audited. It acts at once only on [your
  own clear request](orchestrator.md#when-it-acts-alone-and-when-it-asks-you); everything else is a card you tap. The check
  reads words, so treat it as a safeguard, not a guarantee. A chat cannot merge, approve, or change settings, rights,
  members, secrets or machines.
- **The token of an answer.** When the program on a machine asks the panel for tools, it gets a token made for that one
  answer or attempt: it stops working when the run ends, is held in memory only and is masked in output. It reaches only the
  projects of that run; a task agent's token only reads. An answer can make at most 40 calls.
- **On the machine** a chat turn reads its copy of the repository and the files of the messages it answers (next
  point), and nothing else: the user settings of Claude Code that
  would widen reading are not loaded, and Codex has its shell switched off, so it reads no files. This needs an up-to-date
  [machine program](upgrading.md#update-agent).
- **Files and commands.** A [file attached to a message](orchestrator.md#files) is untrusted data too. Its type is told
  from its bytes and its name is reduced to a display name, never a path. It is downloaded only by those who may read the
  chat, as a download and never as a page of the panel. The machine that answers fetches it with a short-lived token bound
  to that machine and that one answer, into a folder outside the copy of the repository. The answer stays read-only with
  the same tools: a file cannot ask for an action. [Commands](orchestrator.md#commands) are run by the panel under the
  rights of the person who typed them; `/new` and `/report` wait for a tap, and a `/` in a message sent over MCP is no
  command.
- Your words, the files you attach and the facts of a project go to the AI provider of the program that answers.

## Your own agents (MCP) { #mcp }

A personal [MCP token](mcp.md) lets your coding agent act as you, never with more. The panel keeps only its hash, shows the
value once, and asks you to confirm it is you before making one. It can be read only, limited to chosen projects and given an
expiry. It is revoked at once by **Revoke**, and by changing or removing your password, "end other sessions", a password reset
or disabling your account. Requests are limited in rate. Each call is in the audit log with the token, the operation and the
task, never the arguments. No operation merges, approves or touches settings. Treat the token like a password and keep it out
of repositories.

## Reading a project's other repositories { #read-access }

!!! info "Since v0.4.0"
    Older versions do not have this: an agent sees only the repository it works in.

Off by default. Only the Owner turns it on, per project, with a step-up; both directions are in the audit log. While it is on,
the agent of one repository gets copies of others: the planner and the plan chat those of the project (up to 20), a step only
those its approved plan names for it or changes in other steps. **The AI provider (Claude or Codex) therefore sees their code.**

On every machine:

- The server checks the switch and the project's list of repositories each time it issues a key. A repository of another
  project is refused, whatever the GitHub App can see.
- The key is separate, for one repository, and can only read its contents. The runner holds it in memory and does
  not hand it to the agent. Keys that can write stay limited to the repository of the step.
- The copy holds the files of the integration branch and nothing else: no `.git`, so no remote, hooks or git settings; no
  links, no submodules, no executable files; large-file (LFS) pointers stay pointers. `CLAUDE.md`, `AGENTS.md`, `.claude`,
  `.codex`, `.mcp.json` and the like are left out, so no AI program loads them as instructions. **Any other file is still text the agent
  reads**: a README can try to talk it into something. The agent is told that it is data; the merge gate, review and CI decide.
- The copy is deleted when the attempt ends, also after a crash of the runner. Limits: 512 MB and 100,000 files per
  repository, 1 GB and 200,000 files per attempt, five minutes for all of them. Nothing is copied when the disk is below the
  runner's `--workspace-min-free-mib`. On Linux git may also take at most 256 MB of memory per repository; macOS has no such cap.
- The runner keeps what git downloaded, so the next attempt or chat message of the same project downloads only what
  changed. Keeping it gives nobody access: each time the server decides first, then GitHub names the current commit for that
  attempt's key. If either refuses, there is no copy and what was kept is deleted; if GitHub does not answer in time, there is no
  copy either. The files are rebuilt each time and checked
  against that commit, so a changed cache leads to a new download, not to other files.
- Every project has its own cache. It takes up to 2 GB per machine, counts as **Workspaces and working copies** in **Storage**, and goes after 14 days
  without use, the longest unused first; a workspace that needs the disk space comes before it.
- A repository that cannot be copied does not stop the task. The agent is told; the attempt's **Workspace** says why.

What depends on the machine:

| | Strict sandbox | No strict sandbox |
|---|---|---|
| Agent changes the copy | Impossible: mounted read-only, nothing in it can be run directly | Write-protected, but the agent has the same user and could lift that. The change goes nowhere |
| Agent reads something else on the machine | Hidden | Possible, as [without the switch](#sandbox): whatever the runner's user can read, including copies of other running attempts, the cache of every project on this machine and, while the runner fetches or runs, a key it holds |
| Agent pushes to another repository | No key and no way out except the allowlist | No key from Kindevai. A GitHub sign-in saved for the runner's user would work: do not keep one there |

A machine whose runner is too old works as before, without the copies; the project's page says so.

**Turning it off** works at once for attempts that start afterwards. Running ones keep their copies until they end; stop the
task if you cannot wait. The runners also delete the project's cache, an offline one when it connects again; removing a repository
from the project deletes the cache of that one. What agents already read stays in their conversations, plans and logs, and with the AI provider.

!!! warning "Public and private repositories in one project"
    An agent that reads private code can copy it into the repository it changes. If that one is public, so is the code. The
    review sees the diff; better keep such repositories in separate projects.

## Runner identity

- Enrollment uses a one-time token (256 bits, 10 minutes, only its SHA-256 stored) read from a hidden prompt or a
  0600 file — never from argv.
- The runner's Ed25519 key never leaves the host. Every connection is a challenge-response bound to the connection
  and the Control Plane's address; a relay cannot reuse a signature. Only **approved** runners receive work, and only
  for the projects you granted.
- TLS is always verified; plain `ws://` is accepted only from loopback (and the local Compose network).
- Disabling or revoking a runner cuts its connection at once and fails its running attempts, which retry elsewhere.

## Secrets in output

Runners mask the secrets they hold and secret-shaped strings (tokens, API keys, passwords in URLs, PEM keys)
before output is spooled; the Control Plane masks every chunk again before storing it and once more when the UI
reads it.

## What the agent thinks { #thinking }

While an attempt runs, the **Task chat** beside the task has a folded block **Thinking** (also for the
planner's attempt in the plan chat). It shows what Claude Code or Codex says about its thinking.

- **Live only.** The runner cuts the thoughts out of the CLI's output before anything is written to its disk and sends
  them apart from the log. The Control Plane holds the last 32 KB per attempt in memory and deletes them when the attempt
  ends. Kindevai writes them to no database, file, log, export or message. On a slow connection a part is left out.
- **For whoever may open the attempt's log**, with secrets masked in the same way.
- **No extra tokens.** Kindevai does not change the model, its effort or its budget. Claude Code is asked for the readable
  summary; Anthropic bills the same thinking tokens with and without it. For Codex nothing is changed: its own setting
  `model_reasoning_summary` decides.
- **Not every model shows its thoughts.** Then the block says so. What you see is a summary, never the raw reasoning.

!!! warning "What Kindevai does not control"
    Claude Code and Codex keep their own session files on the machine, to continue a conversation, and thoughts can be in
    them. From its own store the runner deletes a task's sessions after the task has finished: those of the strict
    sandbox, and Codex's from every run. Claude Code's sessions without the strict sandbox are in the `~/.claude` of the
    runner's user and stay as long as the CLI keeps them. Logs recorded by older versions may hold thoughts until their [retention](configuration.md) ends.

To switch it off for the whole installation, start the Control Plane with `KINDEV_LIVE_THINKING=false`.

A task chat answer is also shown while it is written, to everyone who may read the task. This is separate from the
thinking: with `KINDEV_LIVE_THINKING=false` and the default `KINDEV_LIVE_ANSWER=true`, readers see the answer as it is
written, but no thinking summaries are requested or shown. The draft is masked like the output and stored nowhere. Only
the finished answer is kept. `KINDEV_LIVE_ANSWER=false` turns the draft off.

## Accounts and sessions { #accounts }

- First Owner via a one-time setup token from the host; then sign-in by **passkey**, **Telegram** or
  **password** (12+ characters). Server-side sessions: HttpOnly, SameSite=Strict cookies, 12 h idle / 7 days max.
- Dangerous actions (removing GitHub runners, provisioning, the runner terminal…) require a fresh **step-up**.
- Lost the Owner account? Whoever can run commands on the host is trusted to recover it:

    ```bash
    ai-platform recover-owner --data-dir ./data --public-url https://kindevai.example.com
    # Docker: docker compose exec cp ai-platform recover-owner --public-url https://kindevai.example.com
    ```

    It prints a one-time link valid for 15 minutes, is audited and raises a critical alert. Afterwards, check
    **Settings → Audit log → Review recent security changes**.

## Optional features that widen access

| Feature | Default | Risk |
|---|---|---|
| Runner terminal (`ai-runner run --allow-terminal`) | **off**, only the runner host can enable it | An Owner shell on the runner host **outside the sandbox**; step-up, audited, time-limited. |
| CI workloads (`--ci-workloads`) | off | The runner joins the `docker` group (root-equivalent). AI attempts then run only in the strict sandbox. |
| `host-socket` GitHub runners (`--allow-host-socket`) | off | Jobs reach the host's Docker socket — root on the node, no resource limits. Never for public repositories. |
| [Reading a project's other repositories](#read-access) | off, per project | The agent and the AI provider see the code of all repositories of the project. Step-up, audited. |
| Artifact share links | on (needs HTTPS) | Anyone with the link can download one file; one-time and 24 h by default. Turn off with `--artifact-shares=false`. |
| [Install of a missing Go or Node.js](runners-reference.md#sdk-install) by a machine | **on**; off per project (Owner) or per machine (`--sdk-install=off`), never as root | The machine downloads and runs a third-party program. Only these two SDKs, only over `https` from `go.dev`, `dl.google.com` and `nodejs.org`, SHA-256 (and for Node.js the release signature) verified, into the runner's own data directory; a task or a repository picks only the version, in a fixed range. Audited. |

