---
icon: kindevai/maintenance
---
# Updating and backups

Update in this order: **backup → panel → machines**. The panel and the machines should have the same version.

!!! warning "Coming from v0.1.0? Save the files from old chats first"
    v0.1.0 kept the files attached to a plan chat as long as the task. **v0.2.0 deletes the files of every task
    that finished more than an hour ago as soon as it starts**, and the copy the panel makes by itself does not contain them. Before you update:

    - open the tasks you care about and download their files;
    - make the backup from step 1: it contains the files.

    Versions after v0.2.0 keep these old files for 30 more days if you update to them directly from v0.1.0.
    [What is deleted and when](upgrading-reference.md#old-files)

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

## 3. Update the machines { #update-agent }

Old machines keep working, but new functions are missing. The list **Machines** marks them **The Kindevai program needs an update**.

In v0.2 this list is called **Servers**: in the menu, under **Infrastructure**.

In the menu open **Machines** and click the machine.

![The Kindevai program card: 1 the Update the program button](shot:server-update)

1. Click **Update the program** and confirm.

**You should see** the new version after a minute or two. If the new program does not connect within 2 minutes, the old one
comes back by itself.

Several machines? The button **Update the Kindevai program on N machines** in the list updates all of them.

**There is no button?** Machines with v0.1.0 do not have it yet. Run this on the machine itself:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
```

## 4. After the update from v0.6.5 or older { #from-v0-6-5 }

Update the machines (step 3): the [chats' tracker tools](orchestrator.md#tools) need the new program, and it is what keeps a
chat from reading anything on the machine but its copy of the repository. Check that the panel has a public address your
machines reach ([`--public-url`](configuration.md#control-plane)). A chat answered by Codex now needs a Codex that can switch
its shell off: update it on the machine if the chat fails.

## 5. After the update from v0.4 { #from-v0-4 }

Members keep the rights they had, and the home page asks you once whether they may [start agents](autonomy.md#members). If
members already started them with the tag in YouTrack, such tasks, unfinished ones too, now wait for your approval before
work begins and before the merge.

## 6. After the update from v0.3 { #from-v0-3 }

Nothing starts to act by itself, and there is nothing you must do. If agents should
[read the other repositories of a project](security.md#read-access), first update its machines, then allow it on the project's tab
**Repositories**. It stays off until you do.

## 7. After the update from v0.2 { #from-v0-2 }

Nothing stops working and nothing starts to act by itself. Three things are worth a minute:

1. **Machines → the machine → Access and details → Public IPv4 for AI**: the address check is optional. Turn it on if agents
   must start only from a confirmed address; machines work without it. [More](network.md#ipv4)
2. **The project → Repositories → Refresh all from GitHub**: brings the descriptions of the repositories. Several
   repositories in the project? Choose the main one there, too. [More](first-project.md#several)
3. **The project → Autonomy**: the agent still asks you as before. Change it only if you want it to go further alone.
   [More](autonomy.md)

## Go back to the previous version

The installer returns to the old version by itself when an update fails. To go back later you also need the old database:
[Roll back](upgrading-reference.md#roll-back).

## Restore a backup or move to another server

The steps are in [Update details](upgrading-reference.md#restore). In short: stop the old panel, import the backup with its
key into an empty folder, start the new one.

??? info "All the options"
    Pin a version, only look what would change, how the automatic copies work, what the installer does:
    [Update details](upgrading-reference.md).
