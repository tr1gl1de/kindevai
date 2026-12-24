# Installation

[Русская версия](installation.ru.md) · [← README](../../README.md)

A step-by-step deployment. The other guides describe each part in detail: [access](access.md), [runners](runners.md),
[integrations](integrations.md), [network](network.md), [backups](backup.md).

## 1. Choose the delivery profile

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

## 2. Start the Control Plane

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

### Behind a reverse proxy (Caddy/nginx)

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

## 3. Protect `main`/`master` on GitHub (required)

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
   [CI and releases](ci-and-releases.md#ci-and-releases).

**A private repository on a Free plan has neither rulesets nor branch protection**: GitHub offers them there only on a
paid plan (Pro, Team). Then nothing on GitHub stops a push to `main`/`master`, whoever sends it. Kindevai works as usual,
still never writes there itself, and shows the repository as not protected. Your options: a paid GitHub plan, a public
repository, or accepting the risk.

Instead of a ruleset, classic branch protection on `main`/`master` (require a pull request, restrict who can push to
you, do not allow bypassing) also works where the plan has it. After **Refresh** on the Integrations page, the repository
must no longer show the "main/master not protected" warning.

## 4. Connect GitHub (GitHub App)

The short way: Dashboard → **Settings → Integrations → Connect GitHub**, confirm on GitHub, **Install App**, then go on with step 10
([GitHub App](integrations.md#github-app)). By hand:

1. In the account or organisation that owns the repositories: **Settings → Developer settings → GitHub Apps → New
   GitHub App**. Fill in **GitHub App name** (any free name) and **Homepage URL** (your dashboard's address).
2. Webhook: **Active**, URL `https://ai.example.com/api/webhooks/github` and a random webhook secret of 16+ characters.
   Keep the secret: you enter it again in step 9.
3. Repository permissions: only those listed in [GitHub App](integrations.md#github-app) (Contents and Pull requests read and write,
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

## 5. Connect YouTrack

1. Create a dedicated YouTrack user for the platform and a permanent token for it. The user needs to read issues
   and Knowledge Base articles, comment, apply commands (state changes), and update articles if you want KB
   write-back.
2. **Settings → Integrations** → **YouTrack** → **Set up**: enter the base URL and the token, then **Test connection**.
3. Per project, on its **Tracker** tab: link the YouTrack project by short name and choose the trigger tag (`kindevai`). Map platform users
   to their YouTrack logins: only the account of whoever applied the tag can start a task. Optionally map task
   states to YouTrack states (`PUT /api/projects/{id}/integrations/youtrack/states`) and set up the webhook. Polling
   works without it.

## 6. Telegram (optional)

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
5. Optionally give the bot the Kindevai look (avatar, name, descriptions, Mini App photo): see
   [docs/brand/telegram](../brand/telegram/README.md).

## 7. Add a runner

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

## 8. Network profiles and proxy (optional)

**Network** page (Owner): create a profile with the upstream proxy, the expected egress IP and the allowlist, and
assign it to the installation, a runner, a project or a CLI. A `strict` profile runs the CLI in the sandbox, which
can reach only the allowlist through the proxy. It needs `api.anthropic.com` for Claude Code, plus your GitHub and
YouTrack hosts. The **network test** checks the profile from a runner before you rely on it.

## 9. Backups and upgrades

The only automatic backup is the pre-migration copy described below. Copy the encryption key once and keep it apart
from the archives (it never changes), then export regularly. Export works while the Control Plane is serving:

```bash
docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key  # once
f=backup-$(date +%F).tar.gz
docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
docker compose cp cp:/data/$f .
docker run --rm -v kindevai_data:/data busybox rm /data/$f   # the image has no shell: remove the copy from the volume
```

To move or restore, follow [Backup, restore and moving the installation](backup.md#backup-restore-and-moving-the-installation),
and never run two Control Planes on the same data. To upgrade, export first, then set the new `KINDEV_IMAGE_TAG`,
`docker compose --profile https pull && docker compose --profile https up -d`. Migrations run on start. Then
upgrade the runners.

### Upgrading with one command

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
**Machines** with **Update the program** (see [Runner version and command gating](runners.md#runners)): the same SHA-256 check and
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

### Automatic backup before migrations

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

### Upgrading an existing installation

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

## 10. Connect the first GitHub runner (optional)

1. GitHub App: Administration: Read and write, approved on the installation of a **private** repository
   ([GitHub App](integrations.md#github-app)).
2. **Machines → Add machine → Connect over SSH**: address, compare and trust the host key, sign in (root, or a
   user with sudo; password or key), review the checks and the plan, confirm with a step-up. Then compare the new
   runner's fingerprint on the Machines page and approve it.
3. Optionally Machines → the machine → Limits and policy: CI budget, pause under load, schedule.
4. Infrastructure → GitHub runners → **Deploy runners**: the server, the repository, count, CPU and memory (Docker mode
   `dind` by default). Wait until the progress shows the runner registered on GitHub (Settings → Actions → Runners).
5. Add the workflow from [Runners](runners.md#runners) with `runs-on: [self-hosted, kindevai]` and push.

## Checklist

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
