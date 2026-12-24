# Updating and backups: details

The [step-by-step guide](upgrading.md) covers a normal update. This page lists every option, what the installer does,
how automatic backups work and how to move to another server.

## Back up { #backup }

The only automatic backup is the [copy taken before migrations](#pre-migration-backup): export regularly. Export
works **while the Control Plane is serving** (an online, consistent SQLite snapshot).

!!! danger "The encryption key is never inside the archive"
    Copy `data/secrets/master.key` once and keep it apart from the archives — it never changes. Whoever has both the
    archive and the key can read every stored secret; without the key nothing can be restored.

=== "Docker Compose"

    ```bash
    docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key  # once
    f=backup-$(date +%F).tar.gz
    docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
    docker compose cp cp:/data/$f .
    docker run --rm -v kindevai_data:/data busybox rm /data/$f   # the image has no shell: remove the copy from the volume
    ```

=== "Binary / installer"

    ```bash
    ai-platform export --data-dir ./data --out backup.tar.gz --key-out backup.key
    # or --without-key and copy data/secrets/master.key yourself
    ```

The archive holds a manifest (format, version, schema, installation id, SHA-256 of every file), the database and
`data/artifacts/`.

## Upgrade { #upgrade }

!!! warning "From v0.1.0 to v0.2.0: old chat files are deleted at the first start"
    Make the export below even though it is marked optional, and read [which files are deleted](#old-files) first.

```mermaid
flowchart LR
  E["ai-platform export"] --> CP["Upgrade Control Plane<br/>(backup + migrations on start)"] --> R["Upgrade runners<br/>same release"] --> C["Check Overview,<br/>Machines"]
```

=== "Docker Compose"

    Upgrading is a tag change. Keep `DOMAIN` and `KINDEV_PUBLIC_URL` set as before:

    ```bash
    docker compose exec cp ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # optional
    export KINDEV_IMAGE_TAG=X.Y.Z          # the new release
    docker compose --profile https pull && docker compose --profile https up -d
    docker compose logs cp | grep -E 'backed up before applying migrations|control plane listening'
    ```

    To roll back, set the previous tag again; if the new release already migrated the database, restore the
    [pre-migration backup](#pre-migration-backup) first.

=== "docker run"

    A container started with `docker run` (the command in the README) is replaced; the data stays in its volume:

    ```bash
    docker exec kindevai ai-platform export --data-dir /data --out /data/pre-upgrade.tar.gz --without-key  # optional
    docker pull ghcr.io/tr1gl1de/kindevai:X.Y.Z && docker stop kindevai && docker rm kindevai
    docker run -d --name kindevai --restart unless-stopped -p 127.0.0.1:8080:8080 -v kindevai-data:/data ghcr.io/tr1gl1de/kindevai:X.Y.Z
    docker logs kindevai 2>&1 | grep -E 'backed up before applying migrations|control plane listening'
    ```

    The export stays in the volume: copy it out with `docker cp kindevai:/data/pre-upgrade.tar.gz .` and keep it safe.
    Repeat the options you started the container with. The volume here is `kindevai-data`, not Compose's `kindevai_data`: use that
    name in the commands on this page.

=== "Installer"

    The same `install.sh` upgrades in place. It finds the installation (binary, service file and the data directory
    named in it) by itself; with `--upgrade` it also refuses to run when nothing is installed:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
    # a system service (installed as root):  ... | sudo sh -s -- control-plane --upgrade
    ```

Then **every runner**, on its host (or from the panel, see [Update agent](#update-agent)):

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# a system service (installed as root):  ... | sudo sh -s -- runner --upgrade
```

Older runners keep working with a newer Control Plane: they miss the new features, **Machines** marks them
**The Kindevai program needs an update**, and an action they do not implement is refused with `agent_update_required` instead of being
silently ignored.

| Option | Meaning |
|---|---|
| `--upgrade` | upgrade the existing installation; fails if there is none |
| `--version X.Y.Z` | this release instead of the latest one (`vX.Y.Z` works too) |
| `--dry-run` | download and verify, print the plan and the service file changes; change nothing |
| `--yes`, `-y` | do not ask before upgrading (automation; without a terminal nothing is asked anyway) |
| `--verify-attestation` | fail unless `gh attestation verify` confirms the build provenance |

```bash
# see what would change, then pin a release and run without a question
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --dry-run
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade --version X.Y.Z --yes
```

### What the installer does { #installer-steps }

1. Shows `current -> target`. When they are the same, the binary stays; the runner's service file is still brought
   up to date.
2. Downloads the release over HTTPS and checks the SHA-256 against the release's `SHA256SUMS`. When `gh` is logged
   in it also checks the build provenance (`--verify-attestation` makes that mandatory). The new binary must run
   (`version`) before anything is replaced.
3. Asks on a terminal (unless `--yes`), keeps the old binary as `<binary>.prev` and swaps in the new one with a rename.
4. **Runner: merges the service file.** Kindevai's own settings come from the new release (`Restart`,
   `TimeoutStopSec`, `KillMode`, hardening, CI settings, `--self-update`); everything of yours stays — every other
   flag on the `ExecStart` line, `Environment=`, `User=`, other settings and sections. The previous file is kept as
   `<unit>.bak`; an unchanged file is not touched. The **Control Plane's** service file is kept as it is.
5. Restarts the service and checks its health: the **Control Plane** must answer `/api/health` within 30 s; the
   **runner** must stay active, without an automatic restart, for 15 s.
6. **On failure it rolls back by itself** — systemd services only: the previous binary (and the runner's previous
   service file) come back and the service restarts. A macOS launchd runner is only replaced and restarted; an
   install without a service just gets the new binary. If the previous Control Plane refuses a database the new one
   already migrated, the installer prints the newest pre-migration backup and the commands to restore it.

### Automatic backup before migrations { #pre-migration-backup }

Before a new Control Plane applies pending migrations to an existing database, it writes a consistent copy
(SQLite `VACUUM INTO`) to `<data-dir>/backups/pre-migration-<UTC time>-v<from>-to-v<to>.db` (mode 0600) and logs
`database backed up before applying migrations`. Nothing is written when the schema is already current.

- The newest **3** copies are kept: `ai-platform serve --pre-migration-backups N` or `KINDEV_PRE_MIGRATION_BACKUPS=N`
  (0–100; `0` turns them off and logs a warning). Other files in that directory are never touched.
- **If the backup fails, nothing is migrated and the Control Plane does not start** — free disk space or fix the
  directory's permissions and start it again.
- The copy holds secrets encrypted with the installation key, which it does not contain: restore it on the same
  installation.

Restore one (Docker paths; for a binary install use its data directory, e.g. `/var/lib/kindevai`):

```bash
docker compose stop cp                                   # or: systemctl stop kindevai
b=pre-migration-20261211T170405Z-v0061-to-v0062.db       # list the backups directory to pick one
docker run --rm -v kindevai_data:/data busybox sh -c \
  "cp -p /data/backups/$b /data/db/platform.db && rm -f /data/db/platform.db-wal /data/db/platform.db-shm"
```

Then start **the previous release** (its `KINDEV_IMAGE_TAG` or binary). Starting the new release again would back the
restored database up and migrate it once more.

The copy is only the database, without the files people attached. Files are in an [export](#backup).

### Files from before the retention rules { #old-files }

v0.1.0 kept the files of a plan chat as long as the task. Newer versions [remove them](configuration.md) some time after
the task is finished. What happens to the files you already have depends on the version you update to:

| You update from v0.1.0 to | Files from before the update |
|---|---|
| **v0.2.0** | Deleted **at the first start** if the task was completed or cancelled more than 1 hour ago, if it failed more than 7 days ago, or if the file is older than 30 days. The rest follow when they reach the same age. There is no list and no warning in the panel. |
| **a version after v0.2.0**, directly | Kept for **30 days** from the first start, whatever periods are configured. The **Overview** shows the date and the tasks to the Owner and the project admins, and the file in the chat says **Kept until …**. |

Files that v0.2.0 has deleted do not come back with a later version.

**Before you update to v0.2.0**, download the files you need from the chats and make an [export](#backup): it contains the
files, the automatic copy does not. You can also set longer periods before the first start of v0.2.0:
`KINDEV_ATTACHMENTS_TERMINAL_GRACE=720h`, `KINDEV_ATTACHMENTS_FAILED_GRACE=720h` and `KINDEV_ATTACHMENTS_MAX_AGE_DAYS=0`.
720 hours (30 days) is the maximum for the first two, so files of tasks that finished earlier than that are deleted anyway.

### Update agents from the panel { #update-agent }

Once the Control Plane is upgraded, **Machines** marks every runner whose agent is older than the
Control Plane with **The Kindevai program needs an update**. In v0.2 that list is **Infrastructure → Servers**. Runners with v0.1.0 cannot be
updated from the panel yet: run the `install.sh` command on their machine once.

- **Update the program** on a server's page updates that runner; **Update the Kindevai program on N machines** on the list updates all
  outdated ones. Owner only, after a confirmation and a step-up; `runners.agent_update_requested` and
  `runners.agent_update_result` are audited.
- The Control Plane sends only its own release version — never a URL or a checksum. The runner's
  `kindevai-runner-update.service` downloads that release from `https://github.com/tr1gl1de/kindevai/releases`,
  checks the SHA-256 against `SHA256SUMS`, keeps `ai-runner.prev`, swaps the binary and restarts the runner. If the new
  agent does not connect within **2 minutes**, the previous binary comes back. The outcome (updated, rolled back,
  failed) shows on the server page; a failure before anything is replaced arrives within seconds, without restarting
  the runner.
- While an update has no outcome yet (at most 45 minutes), the server shows **Updating to …** and a second update of
  that server is refused (`409 agent_update_running`).
- It works for runners installed or upgraded by this `install.sh` on **Linux with systemd**: the installer adds the
  update unit, `--self-update=system|user` on the runner's `ExecStart` and, for a system install, a polkit rule that
  lets the `kindevai-runner` user start only that unit. Other agents show the `install.sh` command to run instead.
- Build provenance is not checked here (that needs `gh`): use `install.sh runner --upgrade --verify-attestation` when
  you require it.
- To opt out, set `--self-update=` (empty) on the runner's `ExecStart` line; the merge keeps it (a removed flag would
  come back from the template). When the installer adds the flag to an existing runner it prints a notice.
- Safety: downloads follow redirects only to `github.com` and GitHub's release asset hosts. If the update is
  interrupted while it waits for the new agent (a reboot, the OOM killer), the runner finishes it when it starts again:
  the new agent is confirmed or the previous binary comes back. Attempts are at least a minute apart.
- The runner's own user can trigger its update unit, but only towards a newer official release. The Control Plane
  checks every reported outcome against the requests it sent; one it never asked for, or one that contradicts the
  request, is audited with an `integrity` flag (`unsolicited`, `target_mismatch`, `agent_version_mismatch`).

### Enable CI workloads on an existing runner { #ci-workloads }

Machines added over SSH get it automatically. On an existing Linux runner with Docker, as root:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sudo sh -s -- runner --ci-workloads
```

It writes the polkit rule `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules`, merges `--ci-workloads`,
`SupplementaryGroups=docker`, `Restart=always`, `TimeoutStopSec=90s` and `KINDEV_RUNNER_SHUTDOWN_GRACE=60s` into the
service file (keeping your own flags, previous file `kindevai-runner.service.bak`) and restarts the runner.

## Roll back { #roll-back }

An older `ai-platform` refuses a database migrated by a newer one (`database schema is newer`). The installer rolls
a failed upgrade back by itself; to go back later, put back the [pre-migration backup](#pre-migration-backup) (or the
export taken before the upgrade) **first**, then start the older version. Everything done in the panel since the update is lost; what
is on GitHub stays.

**Docker:** the commands under [Automatic backup before migrations](#pre-migration-backup), then the old `KINDEV_IMAGE_TAG`.

**Installer.** A backup's name, `pre-migration-<time>-v<old>-to-v<new>.db`, says which schema it holds: the first number is
the one the version you go back to understands.

| Number after `pre-migration-<time>-` | Versions |
|---|---|
| `v0069` | v0.2.0, v0.2.1 |
| `v0081` | v0.3.0, v0.3.1 |
| `v0083` | v0.4.0, v0.4.1 |
| `v0091` | v0.5.0, v0.5.1 |
| `v0100` | v0.6.0 |
| `v0105` | v0.6.1 |
| `v0108` | v0.6.2 |
| `v0113` | v0.6.3 |
| `v0120` | v0.6.4, v0.6.5 |

Versions in one row share a schema: going back between them needs no restore. Otherwise take the oldest file of the update you
undo. Here from v0.6.5 to v0.6.3:

```bash
sudo -i                                   # a system service; without root see below
d=/var/lib/kindevai
ls $d/backups
b=$d/backups/pre-migration-20261224T090000Z-v0113-to-v0120.db
systemctl stop kindevai
cp -p "$b" $d/db/platform.db && rm -f $d/db/platform.db-wal $d/db/platform.db-shm
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade --version 0.6.3
```

Installed without root? Then `d=~/.local/share/kindevai`, no `sudo -i`, and `systemctl --user stop kindevai`.

Runners may stay on the newer version: for example, a v0.5.0 runner works with a v0.4 panel. It reconnects within about a minute.

## Restore or move to a new host { #restore }

```mermaid
sequenceDiagram
  participant Old as Old host
  participant New as New host
  Old->>Old: Maintenance mode on, wait for running steps
  Old->>Old: ai-platform export (+ key, separately)
  Old->>Old: stop (docker compose down)
  Old-->>New: archive and key over different channels
  New->>New: ai-platform import into an empty data dir
  New->>New: start, point DNS / --public-url, maintenance off
  Note over New: runners reconnect by themselves
```

1. **Maintenance mode** (Owner, *Settings → Maintenance*): no new steps start; running ones finish. Wait until none are.
2. **Export** as above.
3. **Stop** the old Control Plane — two instances must never run on the same data (a lock and an instance record in
   the database enforce it).
4. **Import** into an empty data directory:

    ```bash
    ai-platform import --data-dir ./data --archive backup.tar.gz --key backup.key
    # Docker (files readable by uid 65532):
    # docker compose run --rm --no-deps -v "$PWD:/backup:ro" cp import --data-dir /data --archive /backup/backup.tar.gz --key /backup/backup.key
    ```

    Import checks the manifest, every checksum, database integrity, the schema version and that the key matches.
    Then it applies pending migrations.

5. **Start** the new Control Plane, point DNS / `--public-url` at it and switch maintenance mode off.
