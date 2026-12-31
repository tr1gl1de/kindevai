# Backup, restore and moving the installation

[Русская версия](backup.ru.md) · [← README](../../README.md)

Besides the automatic copy taken before migrations (see [Backups and upgrades](installation.md#9-backups-and-upgrades)),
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
   `data/artifacts/` (agents' files, reports and the attachments of plan chats, cards and chats with the orchestrator:
   `artifacts/chat-attachments`). **The encryption key is never inside it.** You choose explicitly: `--key-out` writes it to a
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
