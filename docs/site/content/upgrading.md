# Upgrading and backups

!!! abstract "The short version"
    1. Export a backup (and keep the encryption key apart).
    2. Upgrade the Control Plane — migrations run on start.
    3. Upgrade every runner to the **same release**.

## Back up { #backup }

There are no automatic backups yet: export regularly. Export works **while the Control Plane is serving** (an
online, consistent SQLite snapshot).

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

```mermaid
flowchart LR
  E["ai-platform export"] --> CP["Upgrade Control Plane<br/>(migrations on start)"] --> R["Upgrade runners<br/>same release"] --> C["Check Overview,<br/>Runners, Servers"]
```

=== "Docker Compose"

    ```bash
    export KINDEV_IMAGE_TAG=X.Y.Z          # the new release; keep DOMAIN and KINDEV_PUBLIC_URL set
    docker compose --profile https pull && docker compose --profile https up -d
    ```

=== "Installer"

    Run the same install command again; it upgrades the binary and keeps the data and the service file:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
    ```

Then **every runner**:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner
```

It upgrades the binary and keeps the enrollment and the service file. Older runners keep working with a newer
Control Plane; they just miss the new features.

!!! note "An existing service file is never overwritten"
    If a release needs new service settings (for example CI workloads below), the release notes and this page say
    what to add with `systemctl edit --full <service>`.

### Enable CI workloads on an existing runner { #ci-workloads }

Servers added with **Add server via SSH** get it automatically. On an existing Linux runner with Docker, as root:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --ci-workloads
```

It writes the polkit rule `/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules` but keeps your service file, so add
these settings yourself (`systemctl edit --full kindevai-runner`), or delete the file before running the installer:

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

then `systemctl daemon-reload && systemctl restart kindevai-runner`.

## Roll back

An older `ai-platform` refuses a database migrated by a newer one (`database schema is newer`). Roll back by
restoring the export taken before the upgrade with the older image or binary.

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

1. **Maintenance mode** (Owner, *Maintenance* in the menu): no new steps start; running ones finish. Wait until none are.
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
