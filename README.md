<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/brand/lockup-dark.svg">
    <img src="docs/brand/lockup-light.svg" alt="Kindevai" width="320">
  </picture>
</p>

# Kindevai

**Collective intelligence. Individual care.** Autonomous AI development platform.

[Русская версия](README.ru.md) · [Documentation site](https://tr1gl1de.github.io/kindevai/)

Kindevai is a self-hosted platform that turns tasks into code changes. You write a task on its own board or in
YouTrack. AI programs (Codex, Claude Code, ZCode) do it on your own machines, under your approval rules. The project is
under active development.

## Demo

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/demo/overview-dark-en.png">
  <img src="docs/demo/overview-light-en.png" alt="Kindevai Overview: tasks completed, pull requests merged, agent hours, machines and what waits for a decision">
</picture>

More screens and a recording of the core flow are in the [presentation kit](docs/demo/README.md). `make demo` serves
the same fake dataset to click through.

## How it works

- **Control Plane** — one Go process with SQLite and the web UI (also a Telegram Mini App). A 1 vCPU / 1 GB RAM server
  is enough; no PostgreSQL or Redis.
- **Runner** — a daemon on Linux, WSL2 or macOS. It connects out to the Control Plane and runs the AI programs in
  isolated git worktrees.

Words: the screens call a computer with the agents a **machine**, `ai-runner` on it the **Kindevai program**, and Claude
Code or Codex an **AI program**. In commands and technical notes, "runner" means that machine or program;
"GitHub runner" is a GitHub Actions runner.

## Requirements

- To install a release: Linux, WSL2 or macOS (amd64, arm64), or Docker.
- To build from source: Go (version in `go.mod`), Node.js 24+ and npm (only to build the web UI), `make`.

## Quick start

One command, on Linux, WSL2 or macOS (amd64, arm64). It installs the latest release after checking its SHA256 (and
its build provenance when `gh` is logged in) and sets up a systemd service (on macOS a launchd agent for the runner; the Control Plane there is started by hand). No root needed; as root it installs
system-wide. To upgrade, run it again with `--upgrade` (see [Upgrading with one command](docs/guide/installation.md#upgrading-with-one-command)).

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

Then, before real use:

- Open the Control Plane, enter the setup token and follow the step-by-step setup.
- **Protect `main`/`master` on GitHub** in every repository. This is required:
  [how and why](docs/guide/installation.md#3-protect-mainmaster-on-github-required).
- **Keep a copy of the encryption key** (`data/secrets/master.key`) apart from backups. Without it nothing can be
  decrypted.

For a server with HTTPS, follow [Installation](docs/guide/installation.md).

## Features

- Own kanban board, or tasks from YouTrack with write-back.
- Plan, code, review, pull request into `dev`, CI, merge. Only you merge `main`.
- Approvals, a risk policy and two autonomy levels per project.
- A chat over all your projects, per project and per task: ask what is going on, start and create tasks, get reports on
  the code as files. Slash commands (`/tasks`, `/waiting`, `/new`…), attached files and pasted screenshots.
- Your own coding agent can work with your tasks, ask a project chat and take its files through MCP.
- Several machines, several repositories per project, provisioning over SSH.
- Managed GitHub Actions runners on your servers.
- Network profiles and proxy for the AI programs.
- Machines find the Go, Node.js and other tools already installed on them, and install a missing Go or Node.js by
  themselves (official sites only, verified, without root), so a task does not wait for you. Can be turned off.
- Passkeys, Telegram sign-in, notifications, audit log.
- Backup, restore, one-command upgrade with rollback.
- Web UI in English and Russian, also as a Telegram Mini App.

## Backup, restore and moving the installation

`ai-platform export` and `import` back up and move an installation. The encryption key is never inside the archive.
Commands for binary and Docker installs: [Backup and restore](docs/guide/backup.md).

### Automatic backup before migrations

Before a new release migrates the database, the Control Plane copies it to `<data-dir>/backups/`. If the upgrade
fails, `install.sh` rolls back on its own (systemd services; a macOS launchd runner is only replaced and restarted).
To restore by hand: [Automatic backup before migrations](docs/guide/installation.md#automatic-backup-before-migrations).

## Documentation

User guides are on the [documentation site](https://tr1gl1de.github.io/kindevai/) (sources in
[`docs/site/`](docs/site/)). The full reference is here:

| Guide | What is inside |
|---|---|
| [Installation](docs/guide/installation.md) | server, HTTPS, branch protection, GitHub App, YouTrack, Telegram, upgrades, Docker Compose |
| [Access and first setup](docs/guide/access.md) | data directory, first run, signing in, **recovering the Owner account**, projects |
| [Tasks, chat and approvals](docs/guide/tasks.md) | board, chats, risk policy, audit log |
| [Runners](docs/guide/runners.md) | adding machines, provisioning over SSH, GitHub runner deployment |
| [Operating GitHub runners](docs/guide/github-runners.md) | updates, removal, troubleshooting |
| [Connect your agent (MCP)](docs/guide/mcp-connect.md) | a token for Claude Code, Codex or another MCP client |
| [Runner daemon (`ai-runner`)](docs/guide/runner-daemon.md) | enrollment, isolation, workspaces, the pipeline |
| [Integrations](docs/guide/integrations.md) | credentials, YouTrack, GitHub App |
| [Network profiles](docs/guide/network.md) | proxy, VPN, the network test |
| [Backup and restore](docs/guide/backup.md) | export, import, moving |
| [Development](docs/guide/development.md) | repository layout, `make` targets, demo mode, brand |
| [CI and releases](docs/guide/ci-and-releases.md) | checks, release notes, required repository settings |

## Development

```bash
make help    # list targets
make dev     # run the Control Plane on this worktree's port
make demo    # fake demo dataset
make test    # Go tests + web unit tests + script tests
make lint    # go vet + TypeScript typecheck
make build   # web UI + binary
```

Branches start from `dev`; pull requests target `dev`. `main` is owner-only. More: [Development](docs/guide/development.md).

## Brand

Write the name as **Kindevai**. Assets are in [`docs/brand/`](docs/brand/); rules are in
[Development](docs/guide/development.md#brand).

## License

See [LICENSE](LICENSE).
