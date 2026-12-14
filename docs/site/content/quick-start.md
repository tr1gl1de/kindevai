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

**You should see** the setup guide: six steps up to your first finished task, the first one already done. The menu shows
how far you are, so you can leave and come back. Later you find it under **Settings → Setup guide**.

![The setup guide: four of six steps are done, the fifth is open and shows the commands for the sign-in](shot:setup-guide)

**If not:** "The setup token is invalid or expired" means an hour has passed or a character is missing. Reload the page
and then print the token again.

!!! warning "Save the encryption key now"
    The panel encrypts your tokens with one key file. Lose it, and they cannot be read. Copy it to a safe place:
    `~/.local/share/kindevai/secrets/master.key`. With Docker:
    `docker compose cp cp:/data/secrets/master.key ./kindevai-master.key`.

The guide explains every step and checks it by itself. Below is the same in short. Does something not work? Open
**Not working?** in the step.

## 3. Connect GitHub

1. Click **Connect GitHub** and confirm with your password. GitHub opens with everything filled in: click
   **Create GitHub App**.
2. Back in the panel click **Install App**, choose your repository on GitHub and return to this tab.

**You should see** "GitHub connected". Click **Continue**. [The same with pictures](github.md).

## 4. Choose a repository

1. Choose your repository. The project gets its name; you can change it.
2. Leave the branch `dev` and click **Use this repository**.

The repository has no branch `dev` yet? Press **Create branch “dev”**: it starts from the
repository's default branch, and nothing else changes. You can also create it on GitHub yourself: the guide shows how.

**You should see** "Repository and project" with a tick.

## 5. Connect this computer { #computer }

1. Click **Show the command**. You see a command and a one-time token.
2. Copy the command and run it in the terminal.
3. The installer asks for the token. Paste it and press ++enter++. Nothing appears while you paste: that is on purpose.
4. The panel shows your computer and a **fingerprint** that starts with `SHA256:`. Run the fingerprint command the
   installer printed. Both lines must be the same. `command not found`? Write `~/.local/bin/ai-runner` instead of
   `ai-runner`, here and in step 6.
5. Click **Approve machine**. Your project is already ticked.
6. In the card **Public IPv4 for AI** click **Confirm**. Until then the agents get no work.
   [More about this check](network.md#ipv4).

**You should see** "Machine ready".

**If not:** [The machine does not appear](troubleshooting.md#machine). Pictures of every step: [Add a machine](runners.md).

## 6. Sign the agent in

The agent program needs its own sign-in on this computer. No Claude Code and no Codex here? Click **Install Claude Code** or
**Install Codex** first. Then run the commands the guide shows, for example:

=== "Claude Code"

    ```bash
    claude setup-token            # opens the browser and prints a token
    ai-runner cli-login claude    # paste the token here
    ```

=== "Codex"

    ```bash
    ai-runner cli-login codex -- --device-auth   # shows a link and a code
    ```

Installed from the panel? Copy the commands from the guide: `claude` alone is not found then.

**You should see** "AI program signed in" after about 15 seconds. More: [Claude Code and Codex](cli-login.md).

## 7. Run the first task { #sample }

Click **Start the example task**. The agent gets a small real task: add a short project overview to the README.

1. After a few minutes the plan is ready. In the guide click **Read the plan**, then **Approve revision 1**.
2. The agent works and opens a pull request: a proposal to change the code, into the branch `dev`.

!!! tip "It is safe"
    This task always asks you: before the work begins and before anything is merged, whatever the project's settings say.
    Nothing is ever written to `main`.

**You should see** "Your first task is done!" and a link to the changes on GitHub.

**If not:** [A task stands still](troubleshooting.md#task).

## Next

1. [Write a task of your own](first-task.md).
2. [Tell the project how to run its tests](first-project.md).
3. Not needed right away: [Telegram](telegram.md), [YouTrack](tracker.md), people in **Settings → Users**.

!!! info "On your own computer GitHub cannot call the panel"
    That is fine. The panel asks GitHub itself once a minute, so results come a little later.
