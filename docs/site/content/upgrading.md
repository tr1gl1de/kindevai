# Updating and backups

Update in this order: **backup → panel → machines**. The panel and the machines should have the same version.

## 1. Make a backup { #backup }

You need two files: the **backup** (make a new one regularly) and the **encryption key** (copy it once). Keep them in
different places: together they open all your stored tokens.

=== "Docker"

    ```bash
    # the key, only once
    docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key

    # the backup
    f=backup-$(date +%F).tar.gz
    docker compose exec cp ai-platform export --data-dir /data --out /data/$f --without-key
    docker compose cp cp:/data/$f .
    docker run --rm -v kindevai_data:/data busybox rm /data/$f
    ```

=== "Installer"

    ```bash
    ai-platform export --data-dir ~/.local/share/kindevai --out backup.tar.gz --key-out backup.key
    ```

    Installed with `sudo`? Then the folder is `/var/lib/kindevai`, and the command starts with `sudo -u kindevai`. Choose
    files in a folder where this user may write.

**You should see** a file `backup…tar.gz` in the current folder. The panel keeps working meanwhile.

## 2. Update the panel { #upgrade }

=== "Docker"

    Find the newest version on the [releases page](https://github.com/tr1gl1de/kindevai/releases) and put it in:

    ```bash
    export KINDEV_IMAGE_TAG=X.Y.Z
    docker compose --profile https pull && docker compose --profile https up -d
    ```

    `DOMAIN` and `KINDEV_PUBLIC_URL` must be set as before. Without your own address leave `--profile https` out.
    Did you start the panel with `docker run`? Use [these commands](upgrading-reference.md#upgrade).

=== "Installer"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
    ```

    Installed with `sudo`? Write `| sudo sh -s --` instead of `| sh -s --`.

**You should see** the panel again after about half a minute. Before it changes the database, it saves a copy by itself.

**If not:** [The panel does not start after an update](troubleshooting.md#after-update).

Coming from v0.1.0? Files attached to old tasks stay [30 more days](upgrading-reference.md#old-files); the **Overview**
lists them.

## 3. Update the machines { #update-agent }

Old machines keep working, but new functions are missing. The list **Machines → Servers** marks them **Agent outdated**.

In the menu open **Machines → Servers** and click the machine.

![The Agent card: 1 the Update agent button](shot:server-update)

1. Click **Update agent** and confirm.

**You should see** the new version after a minute or two. If the new program does not connect within 2 minutes, the old one
comes back by itself.

Several machines? The button **Update outdated agents** in the list updates all of them.

**There is no button?** Then run this on the machine itself:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
```

## Go back to the previous version

The installer returns to the old version by itself when an update fails. To go back later you also need the old database:
[Roll back](upgrading-reference.md#roll-back).

## Restore a backup or move to another server

The steps are in [Update details](upgrading-reference.md#restore). In short: stop the old panel, import the backup with its
key into an empty folder, start the new one.

??? info "All the options"
    Pin a version, only look what would change, how the automatic copies work, what the installer does:
    [Update details](upgrading-reference.md).
