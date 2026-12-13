# Try it in 10 minutes

Everything runs on **one computer** with Linux or WSL2 (Linux inside Windows). Nobody else can open the panel.
After 10 minutes the panel runs and the machine is connected. GitHub and the first task take about 10 more.

For a server and a team, read [Install on a server](installation.md) instead.

!!! tip "Only want to look around?"
    The demo has invented projects and needs no accounts. It needs Git, Go and Node.js. Run
    `git clone https://github.com/tr1gl1de/kindevai.git && cd kindevai && make demo`, open the address it prints and
    sign in as `demo` with the password `kindevai-demo`.

## Before you start

Run these commands in a terminal. Each one must print a version:

```bash
git --version
claude --version   # or: codex --version
```

No version of Claude Code or Codex? Go on: the panel [installs one for you](cli-login.md#install) after step 4.

## 1. Start the panel

=== "Linux or WSL2"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- control-plane
    ```

=== "Docker"

    ```bash
    git clone https://github.com/tr1gl1de/kindevai.git && cd kindevai
    export KINDEV_IMAGE_TAG=latest
    docker compose pull && docker compose up -d
    ```

**You should see** `The Control Plane is running on http://127.0.0.1:8080` (the installer) or `Started` (Docker).

!!! tip "Keep the panel running after you log out (Linux, WSL2)"
    Run `sudo loginctl enable-linger "$(id -un)"` once. Otherwise Linux stops it when you log out.

**If not:** [The panel does not start](troubleshooting.md#panel).

## 2. Create your account { #owner }

1. Print the one-time setup token:

    === "Linux or WSL2"

        ```bash
        ai-platform setup-token --data-dir ~/.local/share/kindevai
        ```

        `command not found`? Use the full path: `~/.local/bin/ai-platform`.

    === "Docker"

        ```bash
        docker compose exec cp ai-platform setup-token
        ```

2. Open `http://127.0.0.1:8080` in the browser.
3. Fill in the form. The numbers are the same in the picture and in the table.

![The first-run form with six numbered places: setup token, login, password, repeat, platform name and the button](shot:setup-owner)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Setup token** | The token from the terminal | a long line of letters | Step 1. It works for one hour |
| 2 | **Owner login** | Your name for signing in | `maria` | Make it up: 3–64 characters, a–z, digits, `.`, `-`, `_`. It starts with a letter or a digit |
| 3 | **Password** | At least 12 characters | four random words | Your password manager |
| 4 | **Repeat password** | The same password | | |
| 5 | **Platform name** | Any name | `Acme Kindevai` | Make it up. It is shown in the panel and in messages |
| 6 | **Create Owner and finish setup** | Click it | | |

**You should see** the setup guide with four steps. It remembers where you stopped. Later you find it under
**Settings → Setup guide**.

![An example of the setup guide: four steps, project, repository, runner and Telegram bot, two of them already done](shot:setup-guide)

**If not:** "The setup token is invalid or expired" means an hour has passed or a character is missing. Reload the page
and then print the token again.

!!! warning "Save the encryption key now"
    The panel encrypts your tokens with one key file. Lose it, and they cannot be read. Copy it to a safe place:
    `~/.local/share/kindevai/secrets/master.key`. With Docker:
    `docker compose cp cp:/data/secrets/master.key ./kindevai-master.key`.

## 3. Create a project

In the setup guide, step 1, type a name and click **Create project**. A project holds repositories, people and tasks.

**You should see** "Done" under the first step. Skip the repository for now with **Skip for now**.

## 4. Connect this computer

1. In step 3 of the guide click **Create enrollment token**. You see a command and a one-time token.
2. Copy the command and run it in the terminal.
3. The installer asks for the token. Paste it and press ++enter++. Nothing appears while you paste: that is on purpose.
4. The panel shows your computer and a **fingerprint** that starts with `SHA256:`. Run the fingerprint command the
   installer printed. Both lines must be the same. `command not found`? Write `~/.local/bin/ai-runner` instead of
   `ai-runner`, here and in step 5.
5. Tick your project and click **Approve runner**.
6. Open **Machines → Runners** and click your computer's name. In the card **Public IPv4 for AI** click **Confirm**. Until
   then the agents get no work. [More about this check](network.md#ipv4).

**You should see** your computer marked **Online** and **Confirmed** in the card.

**If not:** [The machine does not appear](troubleshooting.md#machine). Pictures of every step: [Add a machine](runners.md).

## 5. Sign the agent in

The agent program needs its own sign-in on this computer:

=== "Claude Code"

    ```bash
    claude setup-token            # opens the browser and prints a token
    ai-runner cli-login claude    # paste the token here
    ```

=== "Codex"

    ```bash
    ai-runner cli-login codex -- --device-auth   # shows a link and a code
    ```

Installed from the panel? Copy the commands from the card **AI CLIs** on the machine's page: `claude` alone is not found then.

**Check it:** `ai-runner cli-login status` shows a token with its end date or `logged in`, not `not logged in`. More: [Claude Code and Codex](cli-login.md).

## Next: GitHub and the first task

1. [Connect GitHub](github.md): one click, then choose the repositories.
2. [Add the repository to your project](first-project.md#repository).
3. [Give the agent its first task](first-task.md).

!!! info "On your own computer GitHub cannot call the panel"
    That is fine. The panel asks GitHub itself once a minute, so results come a little later.
