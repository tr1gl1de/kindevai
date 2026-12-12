# Troubleshooting and FAQ

!!! tip "Where to look first"
    - **Alert Center** and the task page — every `BLOCKED` or `WAITING` state names its reason.
    - **Integrations** — each adapter's state (`ok`, `degraded`, `circuit_open`) and dead outbox messages.
    - Control Plane logs: `journalctl -u kindevai` (installer, system) or `docker compose logs cp`.
    - Runner logs: `journalctl -u kindevai-runner` (or `journalctl --user -u kindevai-runner`).

## Installation and sign-in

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
| `install.sh`: `cannot reach the Control Plane at …` | Nothing answers at the `--server` address. `127.0.0.1` and `localhost` mean the machine the runner is being installed on: when the Control Plane runs elsewhere, pass its public `https://` URL. |
| `database schema is newer` | You started an older binary on a newer database. Use the newer release, or restore a backup taken before the upgrade. |

## Runners

| Symptom | Cause and fix |
|---|---|
| Remote runner refused | The Control Plane is plain HTTP or the proxy is not trusted. Use HTTPS and set `--trusted-proxies`. |
| Runner connects but gets nothing | It is **pending** or not approved for that project. Compare the fingerprint and approve it for the project. |
| Runner stops with exit code 78 | Revoked, a TLS verification failure, or a challenge for another address. Re-enroll with a new key if revoked; check `--public-url`. |
| Task `BLOCKED` (`runner`) | No approved, connected runner granted the project has the CLI. Check Runners and Agents. |
| A CLI is installed, but the panel says it is not | Its directory is not on the `PATH` of the runner's **service**, which is not your shell's `PATH` (typical for nvm, npm in your home and `~/.local/bin`). The runner never runs it from there; its log names the place. [Add the directory](runners.md#cli-path). |
| "the AI CLI is not installed on this runner, or not on the PATH of its service" | The CLI was removed, or is being updated, just as the task started. The task does not fail: it tries again after 2 minutes, on another CLI or runner if there is one. |
| Task `BLOCKED` (`cli_limit`) | The CLI hit a usage limit or is logged out. It resumes after the reset, or at once on another CLI/runner; after a re-login press **ready again** on Agents. |
| The runner is online but gets no AI steps | Confirm its public IPv4 or skip the check on the runner's page, see [Public IPv4 for AI](runners.md#public-ipv4). |
| Step `WAITING` (`network`), reason `egress_ip_…` or `egress_ipv6_open` | The machine's public address is not the confirmed one. Turn the VPN or proxy on, or confirm the new address on the runner's page. |
| Step `WAITING` (`network`) | The strict sandbox preflight failed (proxy, egress IP, allowlist). Run **Test the network** / `ai-runner test-network`. |
| Strict egress unavailable | Needs Linux 5.12+, `nft` and unprivileged user namespaces; on Ubuntu 24.04 set `kernel.apparmor_restrict_unprivileged_userns=0`. |
| The CLI has no login in the sandbox | Use `ai-runner cli-login` with a long-lived token (`claude setup-token`); interactive logins refreshed inside the sandbox are lost. |
| The user service stops when you log out | `sudo loginctl enable-linger "$(id -un)"`. |

## GitHub and CI

| Symptom | Cause and fix |
|---|---|
| "main/master not protected" | Add the [ruleset](installation.md#protect-main) and press **Refresh**. |
| Task `BLOCKED` (`ci`) | Red CI after 3 fix rounds, or no check runs for 30 minutes (a repository without CI is never merged). Fix CI, then **Resume**; after a refused merge, **Retry merge**. |
| "No CI checks" | CI must report **check runs** (GitHub Actions does); legacy commit statuses are not read. |
| Merge refused | The head moved, a conflict, or the base is protected — the task blocks with the reason instead of forcing. |
| Webhooks return 401 | The webhook secret on GitHub and on Integrations differ. |

## GitHub Actions runners { #github-actions-runners }

| Symptom | Cause and fix |
|---|---|
| `409 workloads_unsupported` | The server's runner does not run with `--ci-workloads`, or the Docker mode is unavailable: `docker_unavailable`, `cgroup_unsupported` (no polkit rule), `strict_sandbox_required`. The agent re-checks every minute. |
| SSH wizard stops with `agent_without_ci_workloads` | A runner is already installed without the flag; [add it](upgrading.md#ci-workloads) and run the wizard again. |
| `host_key_mismatch` | The server's SSH key changed. Verify it; after a reinstall forget the stored key and confirm the new one. |
| `permission_missing` / no repositories in the wizard | Add *Administration: Read and write* to the App, approve it on the installation, install the App on the repository. |
| `409 oversubscribed` | The limits exceed the server's CI budget; lower them or confirm. |
| `host-socket` "Not available on this server" | The runner was not started with `--allow-host-socket`. Add it to `ExecStart`, or use `dind`. |
| "dind sidecar image not allowed" | Only `docker:<version>-dind@sha256:…` from an allowed repository; list a mirror with `--dind-image-repos`. |
| `409 public_repository_dind` | `dind` for a public repository needs the Owner's confirmation and a step-up. Prefer `isolated`. |
| Runner `suspended` | The governor protects the server (the runner page names the threshold), or it is outside its schedule / just booted (120 s settle). |
| A job waits in GitHub's queue | No online runner has **all** the `runs-on` labels. A drained or stopped runner has no labels. |
| Action failed with `expired` | It reached the server 15+ minutes after it was sent (server offline); repeat it. |
| `docker compose: command not found` in a job | The official image has no compose plugin; install it in a step. |

## FAQ

??? question "Which AI CLIs are supported?"
    Claude Code (`claude`) and Codex (`codex`), installed on the runner's `PATH` and logged in with
    `ai-runner cli-login`. Roles (planner, implementer, reviewer) are routed on the **Agents** page.

??? question "Does my code or my CLI login leave my machines?"
    The CLIs run on your runners with your logins; the Claude token stays on the runner host. The Control Plane
    stores plans, task output (masked) and artifacts, on your server.

??? question "Can an agent push to `main`?"
    No. The platform refuses every write to `main`/`master` in code, the runner refuses to push there, and the
    required GitHub ruleset stops even a leaked token.

??? question "Do I need YouTrack?"
    No. Tasks can be created in the Dashboard. YouTrack adds intake by tag, write-back comments and Knowledge Base
    context.

??? question "Can a runner be a laptop or WSL2?"
    Yes. WSL2 with systemd is supported (a user service uses your CLI logins). A sleeping laptop's attempts become
    `UNKNOWN` and are reconciled when it returns. The strict sandbox needs Linux/WSL2; macOS runs without it.

??? question "Are self-hosted GitHub Actions runners safe for a public repository?"
    Not in `dind` or `host-socket` mode: a pull request from a fork runs its workflow on your server. Use `isolated`,
    or keep the repository private.

??? question "How much does the Control Plane need?"
    1 vCPU / 1 GB RAM is plenty: measured peak about 50 MiB RAM with 8 busy runners.
