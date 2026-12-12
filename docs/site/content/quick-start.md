# Quick start

From zero to a first AI task in about 15 minutes: the Control Plane in ~5, a runner in ~5, the first task in ~5.
Everything here runs on **one machine** over plain HTTP on `127.0.0.1` — perfect for a trial. For a server with
HTTPS and remote runners, follow [Installation](installation.md).

```mermaid
flowchart LR
  A["1. Control Plane"] --> B["2. Owner account"] --> C["3. Runner"] --> D["4. GitHub App + repo"] --> E["5. First task"]
```

!!! tip "Just want to look around?"
    From a clone of the repository, `make demo` serves a realistic fake dataset with no credentials and no outbound
    calls. Sign in with `demo` / `kindevai-demo`.

## 1. Start the Control Plane

=== "Installer (Linux, WSL2)"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
    ```

    The installer downloads the latest release, checks its SHA-256 (and its build provenance when `gh` is logged
    in) and starts a systemd service on `http://127.0.0.1:8080`. No root needed; as root it installs system-wide.
    It prints the exact command for the next step.

=== "Docker"

    ```bash
    git clone https://github.com/tr1gl1de/kindevai.git && cd kindevai
    export KINDEV_IMAGE_TAG=latest
    docker compose pull && docker compose up -d      # http://127.0.0.1:8080
    ```

    Compose publishes the port on loopback only and lets a runner on this host connect over plain `ws://`.

## 2. Create the Owner

A new installation starts in setup mode and needs a one-time **setup token**. It is never shown in logs or over
HTTP — read it on the host:

=== "Installer"

    ```bash
    ai-platform setup-token --data-dir ~/.local/share/kindevai
    # installed as root: sudo -u kindevai /usr/local/bin/ai-platform setup-token --data-dir /var/lib/kindevai
    ```

=== "Docker"

    ```bash
    docker compose exec cp ai-platform setup-token
    ```

Open `http://127.0.0.1:8080`, paste the token (valid for an hour, renewed automatically) and create the Owner
(password of 12+ characters). The **setup guide** (`/setup`) then walks you through the next steps.

!!! warning "Back up the encryption key"
    The first start generates `data/secrets/master.key`. Without it nothing stored can be decrypted, and the Control
    Plane refuses to start on a database whose key is missing. See [Upgrading and backups](upgrading.md).

## 3. Add a runner

On the same machine (it needs `git`, and `claude` and/or `codex` on the `PATH`):

1. Dashboard → **Runners → Add runner**: copy the command — the panel's address is already in it — and run it in a
   terminal. It looks like this:

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server http://127.0.0.1:8080
    ```

2. When the installer asks, paste the **one-time token** shown under the command (valid 10 minutes; the prompt hides
   it, and it is never an argument).
3. The dialog shows the machine as soon as it registers. Compare the fingerprint and approve it for your project there:

    ```bash
    ai-runner fingerprint      # must match the fingerprint in the dialog
    ```

4. Log the AI CLIs in for the runner:

    ```bash
    claude setup-token               # on any machine with a browser: a one-year token
    ai-runner cli-login claude       # paste it (hidden prompt)
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key
    ai-runner cli-login status
    ```

!!! note "Installed as root?"
    The runner then runs as its own user with data in `/var/lib/kindevai-runner`: prefix the commands with
    `sudo -u kindevai-runner` and add `--data-dir /var/lib/kindevai-runner` (the installer prints the exact lines,
    including `--cli-home` for `cli-login`).

More options (system service, WSL2, macOS, SSH provisioning): [Connecting runners](runners.md).

## 4. Connect a repository

1. Create a **GitHub App** with the minimal permissions and install it on one repository —
   see [GitHub App](github.md). Enter the App ID, private key and webhook secret on **Integrations**.
2. Create a **project**, register the repository as `owner/name` with integration branch `dev` (it must exist) and a
   test command such as `make test`.
3. Protect `main`/`master` with a ruleset that only you can bypass —
   [why this is required](installation.md#protect-main).

!!! info "Webhooks on a local trial"
    GitHub cannot reach `127.0.0.1`, so CI results arrive through the reconciliation that runs every minute instead
    of webhooks. For production, use the HTTPS setup.

## 5. Run the first task

Open **Tasks → New task**, describe a small change, then **Plan with AI**. Watch the plan appear, approve it if it is
L2/L3, and follow the steps: implement → tests → review → pull request into `dev` → CI → merge.

Want tasks to come from YouTrack instead? Connect it on **Integrations** and tag an issue with `kindevai` — see
[Installation → Connect YouTrack](installation.md#connect-youtrack).

## Keep it up to date { #upgrade }

Upgrade the Control Plane first, then the runners to the same release. The Control Plane backs its database up to
`<data-dir>/backups` before it migrates, and the installer rolls a failed upgrade back by itself:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane --upgrade
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
# Docker: export KINDEV_IMAGE_TAG=X.Y.Z && docker compose pull && docker compose up -d
```

Runners marked **Agent outdated** on **Servers** can also be updated there with **Update agent**. Details:
[Upgrading and backups](upgrading.md#upgrade).

## Next steps

- [Installation](installation.md) — production setup with HTTPS.
- [How it works](how-it-works.md) — the full flow and the approval model.
- [Telegram and Mini App](telegram.md) — alerts and approvals on your phone.
