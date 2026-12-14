# Installation

A production setup: the Control Plane on a small server behind HTTPS, runners on other machines.

## Requirements

| Component | Needs |
|---|---|
| **Control Plane host** | Linux VPS, **1 vCPU / 1 GB RAM** is enough. Docker with Compose v2 (or the installer), a DNS name pointing to it, ports 80/443 open for the ACME certificate. Do not run runners or AI CLIs here. |
| **Runner host** | Linux x86_64/aarch64, WSL2 with systemd, or macOS arm64/x86_64. `git`, the AI CLIs (`claude`, `codex`) on the `PATH`, at least 2 GiB free per workspace. Strict egress sandbox: Linux/WSL2, kernel 5.12+, `nft`, unprivileged user namespaces. |
| **GitHub** | A GitHub App you create (minimal permissions), a `dev` branch, CI reporting check runs on pull requests. |
| **YouTrack** *(optional)* | A dedicated user with a permanent token. |
| **Telegram** *(optional)* | A bot from @BotFather; HTTPS is required. |

!!! success "Measured footprint"
    Under `--cpus=1 --memory=1g`, with 8 runners running 1000 mock tasks in 33 s, the Control Plane used at most
    50 MiB of RAM and 67% of the vCPU (about 11 MiB at idle). Real AI tasks take minutes each, so the load is far lower.

## Choose a delivery profile

| Profile | Command | Use |
|---|---|---|
| **Compose + HTTPS (Caddy)** | `DOMAIN=ai.example.com docker compose --profile https up -d` | **A server.** Recommended. |
| Installer behind your proxy | `install.sh control-plane --with-caddy …` / `--listen … --public-url …` | A server that already runs Caddy or nginx. |
| Compose, plain HTTP | `docker compose up -d` | This machine only: `http://127.0.0.1:8080`. |
| Standalone, plain HTTP | `ai-platform serve` | This machine only, without Docker. |

!!! danger "Remote access needs HTTPS"
    Public access, the Telegram Mini App and **remote runners** need HTTPS. Plain HTTP (and `ws://` for runners) is
    only for a browser and a runner on the same host. Never publish the plain-HTTP port — Compose binds it to
    `127.0.0.1`.

## Start the Control Plane { #start }

=== "Docker Compose + HTTPS"

    ```bash
    git clone --branch vX.Y.Z https://github.com/tr1gl1de/kindevai.git && cd kindevai   # a release: compose.yml matches it
    export KINDEV_IMAGE_TAG=X.Y.Z                       # the same release
    export DOMAIN=ai.example.com KINDEV_PUBLIC_URL=https://ai.example.com
    docker compose --profile https pull && docker compose --profile https up -d
    docker compose exec cp ai-platform setup-token     # one-time setup token, valid 1 h
    ```

    Caddy obtains the certificate automatically. Keep `DOMAIN`, `KINDEV_PUBLIC_URL` and `KINDEV_IMAGE_TAG` in your
    shell profile or a systemd unit: every later `docker compose` command needs the same values. No `.env` is
    needed. The image is distroless, runs as a non-root user with a read-only root filesystem and has a built-in
    health check (`ai-platform health`).

=== "Installer + Caddy on the host"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --with-caddy kindevai.example.com
    ```

    Binds the Control Plane to loopback, sets `--public-url https://kindevai.example.com` and trusts the local Caddy.
    It adds `conf.d/kindevai.caddy` when your Caddyfile imports `conf.d/*`, otherwise it prints the site block. It
    never changes an existing file and never reloads Caddy (`sudo systemctl reload caddy` is yours).

=== "Installer + nginx / Traefik / HAProxy"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane \
      --listen 127.0.0.1:8080 --public-url https://kindevai.example.com --trusted-proxies 127.0.0.1/32,::1/128
    ```

    A ready nginx site is in `deploy/nginx/kindevai.conf` (Caddy: `deploy/caddy/kindevai.caddy`).

Open `https://ai.example.com`, enter the setup token and create the Owner (password: 12+ characters).
`KINDEV_PUBLIC_URL` pins the origin runners may dial, and it is the link used in YouTrack comments and Telegram.

??? info "Installer options"
    | Option | Meaning |
    |---|---|
    | `--version vX.Y.Z` | install this release (default: the latest) |
    | `--bin-dir DIR` | default `/usr/local/bin` as root, `~/.local/bin` otherwise |
    | `--data-dir DIR` | default `/var/lib/<name>` as root, `~/.local/share/<name>` otherwise |
    | `--no-service` | install the binary only |
    | `--verify-attestation` | fail unless `gh attestation verify` confirms the build provenance |
    | `--listen ADDR:PORT` | control-plane: default `127.0.0.1:8080` |
    | `--public-url URL` | control-plane: the `https://` origin users and runners open |
    | `--trusted-proxies CIDRS` | control-plane: proxies whose `X-Forwarded-*` headers are believed |
    | `--with-caddy DOMAIN` | control-plane: behind a Caddy on this host |
    | `--upgrade` | upgrade an existing installation in place; fails if there is none |
    | `--dry-run` | download and verify, print the plan; change nothing |
    | `--yes`, `-y` | do not ask before upgrading |

    As root the service runs as its own system user (`kindevai`); otherwise as a systemd user service. Run the
    same command again (or with `--upgrade`) to upgrade: health check and automatic rollback, the Control Plane's
    service file is kept as it is — see [Upgrading](upgrading.md#upgrade). `… | sh -s -- --help` lists everything.

### Behind a reverse proxy { #reverse-proxy }

Any proxy must pass the WebSocket upgrade of `/runner/connect` with a read timeout well over 30 s, keep `Host`,
allow 64 MiB request bodies and set `X-Forwarded-For` / `X-Forwarded-Proto`.

!!! warning "Forwarded headers are ignored by default"
    Only peers in `--trusted-proxies` (`KINDEV_TRUSTED_PROXIES`) may set the client address (rate limits, audit) and
    `https` (runner connections, cookies); without it **remote runners are refused**. List only the proxy. A proxy on
    the host in front of a Docker container appears as the bridge gateway (check with
    `docker network inspect bridge`, usually `172.17.0.1/32`).

## Protect `main`/`master` on GitHub { #protect-main }

!!! danger "Required in every deployment"
    For each repository the platform works in, a **ruleset** (or classic branch protection) must block direct pushes
    to `main`/`master` and merges into them. Only you may bypass it. **Never add the GitHub App to the bypass list.**

The platform refuses every write to `main`/`master` in code, but a runner gets a short-lived token with
*Contents: write* that GitHub scopes to the repository, not to a branch — only GitHub can stop a leaked token.

**Settings → Rules → Rulesets → New branch ruleset**:

1. Target branches `main` and `master`; enforcement **Active**.
2. Rules: **Restrict updates**, **Restrict deletions**, **Block force pushes**, **Require a pull request before merging**.
3. Bypass list: only you (or the repository admin role).

After **Refresh** on the Integrations page the repository must no longer show "main/master not protected".

!!! warning "Private repository on GitHub Free"
    GitHub offers these rules for private repositories only on a paid plan (Pro, Team). On Free there is nothing to set
    up: Kindevai works as usual and still never writes to `main` or `master` itself, but nothing on GitHub stops a push
    there, whoever sends it. You can move to a paid plan, make the repository public, or accept the risk.

## Connect GitHub

Create the App and connect repositories: [GitHub App](github.md).

## Connect YouTrack { #connect-youtrack }

1. Create a dedicated YouTrack user and a permanent token. It needs to read issues and Knowledge Base articles,
   comment, apply commands (state changes), and update articles if you want KB write-back.
2. **Integrations**: enter the YouTrack base URL (e.g. `https://youtrack.example.com`) and the token, then
   **Test connection**.
3. Per project: link the YouTrack project by short name and pick the trigger tag (`kindevai` by default). Map
   platform users to their YouTrack logins — only the account of **whoever applied the tag** can start a task.
4. Optional: map task states to YouTrack states on the project page (**YouTrack states**), and set up the webhook.
   Polling (every 60 s by default) works without it.

## Add runners

Open **Runners → Add runner** and copy the ready command. All ways to connect a machine and the CLI logins:
[Connecting runners](runners.md).

## Optional: network profiles

**Network** page (Owner): an upstream proxy, the expected egress IP and an allowlist, assigned to the installation,
a runner, a project or a CLI. A `strict` profile runs the CLI in the sandbox, which can reach only the allowlist
through the proxy — it needs `api.anthropic.com` for Claude Code, plus your GitHub and YouTrack hosts. Lower levels
can only tighten, never relax. **Test the network** checks a profile from a runner.

## Checklist

- [ ] Compose HTTPS profile with a real `DOMAIN`, `KINDEV_PUBLIC_URL` set, plain-HTTP port not public.
- [ ] Encryption key exported and stored apart from the backups ([how](upgrading.md#backup)).
- [ ] **Rulesets on `main`/`master` in every repository**, bypass only you, the App not listed.
- [ ] GitHub App with the minimal permissions, installed on the platform's repositories only; `dev` exists; CI runs on pull requests.
- [ ] YouTrack integration user with a permanent token, projects linked, users mapped.
- [ ] Runners verified by fingerprint, approved for explicit projects, CLIs logged in, `ai-runner test-network` passes.
- [ ] Regular `ai-platform export`; pre-migration backups left on (`--pre-migration-backups`, default 3).
