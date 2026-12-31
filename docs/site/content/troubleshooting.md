# Something isn't working

Find what you see. Every part starts with the quickest check.

**Not sure where to start?** Open **Waiting for you → Failures** in the panel: Kindevai writes down there what it has noticed itself. For a task
that stands still, open [Blockers & queue](blockers.md).

![The Alerts page: each line is one problem, with when it was last seen](shot:alerts)

| What you see | Go to |
|---|---|
| The panel does not start or does not open | [The panel does not start](#panel), [The address does not open](#https) |
| "Wrong login or password." and no way in | [You cannot sign in](#sign-in) |
| "Waiting for the machine…" and nothing happens | [The machine does not appear](#machine) |
| The machine is online but does nothing | [The machine gets no work](#no-work) |
| "Not found" next to claude or codex | [The program is not found](#cli-missing) |
| GitHub answers with an error | [GitHub does not connect](#github) |
| A chat does not answer, leaves a project out or cannot read the tracker | [The chat does not answer](#chat) |
| A task stopped | [A task stands still](#task) |
| A check waits forever on GitHub | [GitHub Actions runners do not start](#github-actions-runners) |
| A code such as `409 oversubscribed` | [All messages and codes](#codes) |

## The panel does not start { #panel }

Ask it for its last lines:

=== "Linux or WSL2"

    ```bash
    journalctl --user -u kindevai -n 30      # installed with sudo: sudo journalctl -u kindevai -n 30
    ```

=== "Docker"

    ```bash
    docker compose logs --tail 30 cp
    ```

| If you see | What to do |
|---|---|
| `address already in use` | Another program uses port 8080. Stop it, or install again with `--listen 127.0.0.1:8090` |
| A message about a missing or different key | The file `master.key` is gone or is another one. Put the saved copy back into the folder `secrets` |
| Another copy is already running on the same data | Two panels were started. Stop one. After a crash wait 30 seconds |
| `error: cannot reach https://github.com/…` from the installer | No internet, or a proxy is needed. Set `https_proxy` and run the command again |
| `error: cannot write to …` from the installer | Add `--bin-dir` with a folder of yours, for example `--bin-dir ~/.local/bin` |
| `ai-platform` or `ai-runner`: `command not found` | Use the full path, `~/.local/bin/ai-platform` or `~/.local/bin/ai-runner`, or sign in to the computer again |
| `System has not been booted with systemd` in WSL2 | Add the two lines `[boot]` and `systemd=true` to `/etc/wsl.conf`, then run `wsl --shutdown` in PowerShell |

## The address does not open { #https }

1. Open `https://` and not `http://`.
2. Does the name point to your server? `ping ai.example.com` must show the server's IP address. A new DNS record can take an
   hour.
3. Are ports 80 and 443 open in the server's firewall **and** at the hosting provider?
4. Does the certificate fail? Look at `docker compose --profile https logs --tail 30 caddy`.
5. Are the three values set? `echo $DOMAIN $KINDEV_PUBLIC_URL $KINDEV_IMAGE_TAG` must print all of them.

## You cannot sign in { #sign-in }

| If you see | What to do |
|---|---|
| "The setup token is invalid or expired…" | Reload the page, then print a new one: [step 2](quick-start.md#owner) |
| "Setup is already completed. Sign in instead." | The account exists. Sign in with it |
| "Wrong login or password." | The login is the one from the first form, not your e-mail |
| "Too many sign-in attempts…" | Wait for the time in the message |
| "Passkeys are not available at this address." | Passkeys need a name, not an IP address: open `http://localhost:8080` or your domain |
| You forgot the password | Run the command below on the panel's computer. It prints a link that works for 15 minutes |

```bash
ai-platform recover-owner --data-dir ~/.local/share/kindevai --public-url http://127.0.0.1:8080
# Docker: docker compose exec cp ai-platform recover-owner --public-url https://ai.example.com
```

## The machine does not appear { #machine }

1. Look at the terminal where you ran the command. The last line says what is wrong.

    | The terminal says | What to do |
    |---|---|
    | `cannot reach the Control Plane at …` | The machine cannot open the panel's address. `127.0.0.1` works only on the panel's own computer |
    | `enrollment failed` | The token is older than 10 minutes or was already used. Click **Create a new token** |
    | `no terminal to ask for the token` | Run the command in a normal terminal window, not in a script |

2. Is the service running? On the machine:

    ```bash
    systemctl --user status kindevai-runner      # installed with sudo: systemctl status kindevai-runner
    ```

    On a Mac: `launchctl list | grep kindevai`. A number in the first column means it runs.

    `active (running)` is good. Otherwise read `journalctl --user -u kindevai-runner -n 30`.

3. Was it **Online** yesterday and is **Unreachable** now? The computer sleeps, is off, or you logged out. For the last case
   run `sudo loginctl enable-linger "$(id -un)"` once.
4. **Revoked** in the list? Its key never works again. [Add the machine anew](runners.md).

## The machine gets no work { #no-work }

Open **Machines** and the machine's name. If something is missing, the first tab says what, with the button for it. Nothing
there? Then check from top to bottom:

1. Is it **Online**?
2. Is your project ticked on the tab **Access and details**, under **Projects this machine may work on**?
3. Does the card **Public IPv4 for AI programs** say **Off**, **Confirmed** or **Check skipped**? "AI is paused" means that the VPN or proxy is
   off or the address has changed: turn it on, or [confirm the new address](network.md#ipv4).
4. Does **Capabilities** on the same tab show a version next to `claude` or `codex`? If not: [The program is not found](#cli-missing).
5. Is a limit used up on the tab **Limits and policy**, under **Limits of AI programs**? The work starts again after the reset.
6. Is the program switched on under **Agents**?

## The program is not found { #cli-missing }

Open the machine's page and the card **AI programs**. **Not installed**? [Install it from there](cli-login.md#install).

**Kindevai does not see it**, although `claude --version` works in your terminal? The reason: the Kindevai program is a service, and
it looks in fewer folders than your terminal.

1. Find the folder: `which claude`. It prints, for example, `/home/maria/.local/bin/claude`.
2. [Add this folder to the service](runners-reference.md#cli-path). For a system service install the program for the whole
   computer instead: `sudo npm install -g @openai/codex`.
3. Wait a minute. The panel notices it by itself.

## GitHub does not connect { #github }

| If you see | What to do |
|---|---|
| "GitHub rejected the App credentials…" | The App ID and the key belong to different Apps, or the key was deleted. Copy the **App ID** again and [create a new key](github.md#key) |
| "This is not a GitHub App private key…" | Paste the whole `.pem` file with its first and last line. A client secret does not fit |
| "Enter the numeric App ID…" | You copied the **Client ID**. The App ID is only digits |
| "The App has no access to this repository…" | [Add the repository](github.md#connect) to the App's installation, then click **Refresh** |
| "GitHub did not let the App in…" (HTTP 403) | Open the App's installation on GitHub: the repository must be selected and new permissions accepted |
| "The GitHub App lacks a permission…" | Add it and [approve the change](github.md#administration) |
| "… has no branch “dev” yet" in the step-by-step setup | Open the repository on GitHub, click the branch name, type `dev` and click **Create branch**. Then click **Check again** on that step |
| "Not protected on GitHub: main…" | [Protect the main branch](installation.md#protect-main) |
| "The Kindevai server could not open GitHub…" | The panel's computer has no way to `api.github.com` |
| "No webhook received yet." | On your own computer this is normal. On a server check the webhook address and that the secret is the same in both places |

## A chat does not answer { #chat }

The chat itself says why. It is answered by an [AI program on one of your machines](orchestrator.md#who-answers).

| The chat says | What to do |
|---|---|
| "Waiting for a machine: no machine of the project can answer now" or, in the main chat, "Waiting for a machine: none can answer now" | Is a machine **Online** and allowed for the project? See [The machine gets no work](#no-work). The answer comes by itself |
| "Waiting in line: all machines are busy" | Nothing: it starts when a step ends |
| "Waiting for an AI program: none can answer now…" | [Sign in](cli-login.md) on a machine, switch the program on under **Agents**, or wait for the limit to reset |
| "No machine took the request in time." | The same as above, then write again |
| **Not in this answer:** *a project* "no machine is online for it" | Allow a machine to work on that project and bring it online |
| **Not in this answer:** "no AI agent can answer on its machine" | Check on that machine that the agent is enabled, signed in and within its limit |
| **Not in this answer:** "it lives on another machine" | Ask in the project's chat, or allow one machine to work on both projects |
| "no machine may answer about this project, so nothing was done" | Start a machine or give it access to the project, then ask again |

**The main chat is missing.** You need a project that you manage.

**The chat does not look things up in the tracker**, or a search finds nothing although the task exists. The panel's tools need
a public address that the machine can reach: set [`--public-url`](configuration.md#control-plane). A machine with a
[strict network profile](network.md) also needs the panel's host in the profile's allowed addresses; a panel on the machine's
own address cannot be reached from inside the sandbox. Without the tools the chat still answers about the tasks you name by
id or title. A task's chat then says "The agent works without the tracker tools: the strict network profile of this run does
not reach the panel." Old machine programs have no tools either: [update the machines](upgrading.md#update-agent).

**A chat answered by Codex fails at once** and says the agent reported an error: an old Codex cannot switch its shell off,
which a chat requires. Update Codex on the machine.

The answer never comes on v0.6.4 or older? Update the panel: see [older versions](v0-2-0.md#not-in-v0-6-4).

## A task stands still { #task }

Open **Waiting for you → Blockers** and read the bold line. [The most frequent reasons](blockers.md) are explained there.

| What happens | Why, and what to do |
|---|---|
| A new task stays at "Created" | Nobody has started it. Click **Make a plan** on its page |
| A YouTrack issue does not become a task | The person who put the tag is not linked: [step 4](tracker.md#connect-youtrack). The project's page names the reason |
| It waits under **Waiting for you → Decisions** | Only the Owner can approve |
| The tests always fail | Run the test command on the machine yourself. Often a program such as Node.js is missing there |
| "The repository has no CI checks" | Without checks nothing is merged. Add a workflow with checks on pull requests |
| "All suitable machines are busy" | It starts by itself when one becomes free. [Add a machine](runners.md) if this happens often |

## GitHub Actions runners do not start { #github-actions-runners }

| What happens | What to do |
|---|---|
| Your server is missing in the deploy form, or Docker is "not available" | It was added without the option for GitHub runners. [Switch it on](upgrading-reference.md#ci-workloads) |
| The list of repositories is empty | The App needs **Administration** and must be installed on the repository: [how](github.md#administration) |
| "Image could not be pulled" | The server cannot reach the registry `ghcr.io`. Check its internet access |
| "Suspended", "Low memory" | The server protects itself. It continues by itself; give the GitHub runners less memory if this repeats |
| A check waits forever on GitHub | The words in `runs-on` must all be in the GitHub runner's **Labels**. Stopped runners do not count |
| `docker compose: command not found` in a check | Install it in a step of the workflow |

## The panel does not start after an update { #after-update }

1. The installer goes back to the old version by itself and says so: `… was rolled back to …, which is running`. Nothing is
   lost.
2. With Docker set the old version again: `export KINDEV_IMAGE_TAG=<old version>` and
   `docker compose --profile https up -d`.
3. The log says `database schema is newer`? The new version has already changed the database. Put back the copy it made
   before: [Roll back](upgrading-reference.md#roll-back).

## Nothing here helps

Open an [issue on GitHub](https://github.com/tr1gl1de/kindevai/issues). Write the version, what you did, what you saw and the
last 30 lines of the log. **Remove tokens, passwords and addresses first**: everybody can read issues.

## FAQ

??? question "Which AI programs are supported?"
    Claude Code (`claude`) and Codex (`codex`), installed on the machine's `PATH` and logged in with
    `ai-runner cli-login`. Roles (planner, implementer, reviewer) are routed on the **Agents** page.

??? question "Does my code or my AI program login leave my machines?"
    The AI programs run on your machines with your logins; the Claude token stays on the machine. The Control Plane
    stores plans, task output (masked) and artifacts, on your server.

??? question "Can an agent push to `main`?"
    No. The platform refuses every write to `main`/`master` in code, the Kindevai program refuses to push there, and the
    required GitHub ruleset stops even a leaked token.

??? question "Do I need YouTrack?"
    No. Tasks can be created in the panel. YouTrack adds intake by tag, write-back comments and Knowledge Base
    context.

??? question "Can a machine be a laptop or WSL2?"
    Yes. WSL2 with systemd is supported (a user service uses your AI program logins). A sleeping laptop's attempts become
    `UNKNOWN` and are reconciled when it returns. The strict sandbox needs Linux/WSL2; macOS runs without it.

??? question "Are self-hosted GitHub Actions runners safe for a public repository?"
    Not in `dind` or `host-socket` mode: a pull request from a fork runs its workflow on your server. Use `isolated`,
    or keep the repository private.

??? question "How much does the Control Plane need?"
    1 vCPU / 1 GB RAM is plenty: measured peak about 50 MiB RAM with 8 busy machines.

## All messages and codes { #codes }

Exact wording for administrators and for searching on this page.

### Installation and sign-in

| Symptom | Cause and fix |
|---|---|
| The Control Plane refuses to start: key missing or different | The database exists but `master.key` is missing or another one. Restore the right key; a new one is never generated. |
| A second Control Plane refuses to start on the same data | One instance per data directory (lock file and an instance record in the database). Stop the other one; a record from another host expires 30 s after its last heartbeat. |
| No setup token | Setup is completed, or the Control Plane has not started yet. The token is valid for 1 h and renewed automatically. |
| Lost the Owner password | `ai-platform recover-owner` on the host — see [Security model](security.md#accounts). |
| Mini App login inside Telegram Web fails behind a proxy | Set `--trusted-proxies` (and/or an HTTPS `--public-url`) so cookies are `Secure`. |
| `install.sh`: `unknown command "attestation" for "gh"`, then `the build provenance could not be verified` | The v0.1.0 installer with a GitHub CLI that is too old for `gh attestation` (Ubuntu's package, e.g. 2.45.0). The download is fine: its SHA-256 was already checked. Update `gh` from the [official repository](https://github.com/cli/cli/blob/trunk/docs/install_linux.md) and run the installer again. Newer installers check the SHA-256 only and say so. |
| `install.sh`: `GitHub could not be asked for the build provenance` | A network, proxy or GitHub API error, not a failed check. Check `gh auth status` and [GitHub's status](https://www.githubstatus.com), then run it again. |
| `install.sh`: `the build provenance could not be verified` without the line about `attestation` | The archive is not confirmed as built by Kindevai's release workflow. Do not install it; report it. |
| `install.sh`: `cannot reach the Control Plane at …` | Nothing answers at the `--server` address. `127.0.0.1` and `localhost` mean the machine the Kindevai program is being installed on: when the Control Plane runs elsewhere, pass its public `https://` URL. |
| `database schema is newer` | You started an older binary on a newer database. Use the newer release, or restore a backup taken before the upgrade. |

### Machines

| Symptom | Cause and fix |
|---|---|
| Remote machine refused | The Control Plane is plain HTTP or the proxy is not trusted. Use HTTPS and set `--trusted-proxies`. |
| A machine connects but gets nothing | It is **pending** or not approved for that project. Compare the fingerprint and approve it for the project. |
| `ai-runner` stops with exit code 78 | Revoked, a TLS verification failure, or a challenge for another address. Re-enroll with a new key if revoked; check `--public-url`. |
| Task `BLOCKED` (`runner`) | No approved, connected machine granted the project has the AI program. Check Machines and Agents. |
| An AI program is installed, but the panel says it is not | Its directory is not on the `PATH` of the Kindevai program's **service**, which is not your shell's `PATH` (typical for nvm, npm in your home and `~/.local/bin`). Kindevai never runs it from there; its log names the place. [Add the directory](runners-reference.md#cli-path). |
| "the AI CLI is not installed on this runner, or not on the PATH of its service" | The AI program was removed, or is being updated, just as the task started. The task does not fail: it tries again after 2 minutes, with another program or on another machine if there is one. |
| Task `BLOCKED` (`cli_limit`) | The AI program hit a usage limit or is logged out. It resumes after the reset, or at once with another program or machine; after a re-login press **ready again** on Agents. |
| Step `WAITING` (`network`), reason `egress_…` | The machine's public address is not the confirmed one. Turn the VPN or proxy on, or [confirm the new address](network.md#ipv4). The step continues by itself. |
| Step `WAITING` (`network`) | The strict sandbox preflight failed (proxy, egress IP, allowlist). Run **Test the network** / `ai-runner test-network`. |
| Strict egress unavailable | Needs Linux 5.12+, `nft` and unprivileged user namespaces; on Ubuntu 24.04 set `kernel.apparmor_restrict_unprivileged_userns=0`. |
| The AI program has no login in the sandbox | Use `ai-runner cli-login` with a long-lived token (`claude setup-token`); interactive logins refreshed inside the sandbox are lost. |
| The user service stops when you log out | `sudo loginctl enable-linger "$(id -un)"`. |

### GitHub and CI

| Symptom | Cause and fix |
|---|---|
| "main/master not protected" | Add the [ruleset](installation.md#protect-main) and press **Refresh**. |
| "GitHub does not offer branch rules for private repositories on your plan" | The repository works. GitHub Free has [no such rules for private repositories](installation.md#protect-main): a paid plan, a public repository, or accept the risk. |
| Task `BLOCKED` (`ci`) | Red CI after 3 fix rounds, or no check runs for 30 minutes where CI is expected (a repository without any CI is merged after a short wait, unless **Require CI** is on). Fix CI, then **Resume**; after a refused merge, **Retry merge**. |
| "No CI checks" | CI must report **check runs** (GitHub Actions does) or commit statuses. Statuses are read only when the commit has no check run, and need the App permission *Commit statuses: read*. |
| Merge refused | The head moved or the base is protected — the task blocks with the reason instead of forcing. |
| "Merge conflict with dev: the agent stopped" | The conflict was too large, touched protected or generated files, or the agent could not resolve it. **Retry merge** lets the agent resolve it anyway (its merge then waits for the Owner's approval); or merge `dev` into the branch yourself and merge the pull request on GitHub: the task notices it within a few minutes and goes on. Reverting that merge later does not reopen the task. |
| Webhooks return 401 | The webhook secret on GitHub and on Integrations differ. |

### Telegram

The result of **Settings → Telegram → Check connection**; the API returns the code as `reason`. More: [Telegram → Connection](telegram.md#connection).

| Symptom | Cause and fix |
|---|---|
| `proxy_unreachable`: "The proxy does not answer…" | Nothing answers at the proxy's address and port, or the server cannot reach it. Check the address, the port and the firewall. |
| `proxy_auth_failed`: "The proxy refused the login or password…" | HTTP 407 from the proxy, or SOCKS5 refused the login. Type the login and password again and save. |
| `timeout`: "No answer in time…" | The proxy or the network is slow or drops the connection. Try again or use another proxy. |
| `conflict`: "Another program reads this bot's updates (Telegram answered 409)…" | The bot answers, but another program calls `getUpdates` with this token, or the bot has a webhook. Stop it or remove the webhook, or create a separate bot. Kindevai tries again every 5 s. |
| `bot_token_rejected`: "Telegram does not accept the bot token…" | HTTP 401: the token was revoked or mistyped. Paste a new one from BotFather. |
| `not_configured`: "No bot token is stored yet…" | Fill in the bot first. |
| `network`: "Telegram cannot be reached from this server…" | No proxy is set and `api.telegram.org` does not answer. Set a proxy. |
| `expired`: "The check did not finish in time…" | The background check did not report within 2 minutes (the panel was restarting or busy). Check again. |
| `unknown` | A failure of another kind. The server log has the error; the proxy password and the bot token are masked there. |
| A press on a button in Telegram is noticed late | Switch **Ask Telegram for button presses** to **All the time**. |

### GitHub Actions runners 

| Symptom | Cause and fix |
|---|---|
| `409 workloads_unsupported` | The Kindevai program on the server does not run with `--ci-workloads`, or the Docker mode is unavailable: `docker_unavailable`, `cgroup_unsupported` (no polkit rule), `strict_sandbox_required`. The agent re-checks every minute. |
| SSH wizard fails with "its service starts without --ci-workloads" | An override in `/etc/systemd/system/kindevai-runner.service.d/` sets its own `ExecStart` without the flag. Add `--ci-workloads` there (or remove the override) and run the wizard again. |
| `host_key_mismatch` | The server's SSH key changed. Verify it; after a reinstall forget the stored key and confirm the new one. |
| `permission_missing` / no repositories in the wizard | Add *Administration: Read and write* to the App, approve it on the installation, install the App on the repository. |
| `409 oversubscribed` | The limits exceed the server's CI budget; lower them or confirm. |
| `host-socket` "Not available on this machine" | `ai-runner` was not started with `--allow-host-socket`. Add it to `ExecStart`, or use `dind`. |
| "dind sidecar image not allowed" | Only `docker:<version>-dind@sha256:…` from an allowed repository; list a mirror with `--dind-image-repos`. |
| `409 public_repository_dind` | `dind` for a public repository needs the Owner's confirmation and a step-up. Prefer `isolated`. |
| GitHub runner `suspended` | The governor protects the server (the GitHub runner page names the threshold), or it is outside its schedule / just booted (120 s settle). |
| A job waits in GitHub's queue | No online GitHub runner has **all** the `runs-on` labels. A drained or stopped GitHub runner has no labels. |
| Action failed with `expired` | It reached the server 15+ minutes after it was sent (server offline); repeat it. |
| `docker compose: command not found` in a job | The official image has no compose plugin; install it in a step. |
