# Connecting runners

A **runner** is the machine where the AI CLIs actually work. It runs the `ai-runner` daemon, which keeps one
**outbound** WebSocket (`wss://`) to the Control Plane — no inbound ports, no VPN.

```mermaid
sequenceDiagram
  autonumber
  actor O as Owner
  participant CP as Control Plane
  participant R as Runner host
  O->>CP: Runners → Add runner
  CP-->>O: install command + one-time token (10 min)
  O->>R: install.sh runner --server https://…
  R->>R: generate Ed25519 key
  R->>CP: enroll(token, public key)
  CP-->>O: runner is "pending"
  O->>R: ai-runner fingerprint
  O->>CP: compare SHA256:… and approve for projects
  R->>CP: connect (challenge-response signature)
  CP-->>R: work for approved projects only
```

## Option 1: copy the command from the panel

Open **Runners → Add runner**, copy the command, run it on the machine and paste the one-time token when the installer
asks. The dialog then shows the machine, its fingerprint and the approval, and says when it is online.

The command is filled in for you: the address is the first `--public-url` (without it, the address your browser uses) and
`--version` pins the Control Plane's own release. **Other system or options** switches it to a system service (`sudo`),
macOS or [CI workloads](#ci-workloads). An expired token is replaced in the same dialog.

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --server https://kindevai.example.com
```

- Asks for the one-time token with a hidden prompt (or `--token-file <0600 file>`).
  The token is never a command-line argument.
- Checks the host (git, `nft`, user namespaces, kernel) and prints the fixes.
- **As root**: a system service `kindevai-runner` with its own user, data in `/var/lib/kindevai-runner` and a
  separate CLI home. **As a user**: a systemd user service (WSL2 — the CLIs use your logins), or a launchd agent on
  macOS.
- Run it again with `--upgrade` to upgrade: the enrollment is kept, the service file is merged (your flags stay,
  previous file `<unit>.bak`), and a runner that does not stay up is rolled back. With systemd the runner can later be
  updated from the panel — see [Updating runners](#update).

!!! warning "The address must be reachable from the machine"
    A loopback address (`127.0.0.1`) works only for a runner on the Control Plane's own host, and the runner refuses
    plain HTTP to any other one. For remote machines [set up HTTPS and `--public-url`](installation.md#start) first.

!!! tip "Keep a user service running after logout"
    `sudo loginctl enable-linger "$(id -un)"`

## Option 2: provision a server over SSH { #ssh }

Infrastructure → Servers → **Add server via SSH** prepares an **Ubuntu or Debian** server (x86_64/aarch64,
systemd, apt) without you logging in. Needs `--public-url`.

1. **Host key** — the wizard shows the server's `SHA256:` fingerprint; compare it with
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server and confirm.
2. **Sign in** — root, a user with passwordless sudo, or with a sudo password; password or private key. The
   credentials live **only in the job's memory**: never stored, logged or put on a command line.
3. **Preflight and plan** — a read-only check (OS, CPU, memory, disk, Docker, cgroup v2, GitHub reachability…).
   Steps that change the system (packages, Docker) are marked dangerous.
4. **Install** — confirmed with a step-up. The Control Plane runs `install.sh runner --ci-workloads` there; the runner
   then appears on the Runners page for the usual fingerprint check.

Provisioning never touches other containers, the firewall, SSH configuration or the OS version and never reboots.
Running it again is safe.

## Option 3: by hand

1. Download `kindevai-runner_<version>_<os>_<arch>.tar.gz` and `SHA256SUMS` from the GitHub Release:

    ```bash
    sha256sum --check --ignore-missing SHA256SUMS
    tar -xzf kindevai-runner_*_linux_amd64.tar.gz ai-runner && sudo install -m 0755 ai-runner /usr/local/bin/
    ```

2. Enroll with the commands at the top of the service file you use: `deploy/runner/kindevai-runner.service`
   (systemd, own user), `kindevai-runner-user.service` (WSL2 / your user) or `io.kindevai.runner.plist` (macOS).

    ```bash
    ai-runner enroll --server https://kindevai.example.com   # hidden prompt for the token
    ai-runner fingerprint                                    # compare before approving
    ```

## Approve and log the CLIs in

1. Compare `ai-runner fingerprint` with the runner's card and **approve it for explicit projects**. Later you can
   change the projects, disable/enable or revoke it (revocation is final).
2. Log the CLIs in **where the runner runs, as the runner's user**:

    ```bash
    claude setup-token                               # on any machine with a browser
    ai-runner cli-login claude                       # paste the token (hidden prompt)
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key  # Codex: an API key
    ai-runner cli-login status                       # what each CLI uses, token expiry
    ```

    Codex reads the key only from a pipe; with a ChatGPT account use `ai-runner cli-login codex -- --device-auth`.
    The runner reports the result within about 15 seconds (a macOS keychain login: up to 5 minutes), no restart needed.

    For a system service, pass its CLI home: the installer prints the exact
    `sudo -u kindevai-runner ai-runner cli-login claude --cli-home …` line.

    A CLI installed, updated or removed later needs no restart either: the runner notices it within about a minute.

3. `ai-runner test-network` checks egress and whether the strict sandbox is available.

### A CLI the service cannot find { #cli-path }

The runner uses only the CLIs on the `PATH` of its **service**. A service does not read your shell's profile, so a CLI
installed with nvm, with npm into your home or into `~/.local/bin` may work in your terminal and still be "not
installed" for the runner. The runner's log then names the directory. Add it to the service (use your own paths; the line replaces the whole `PATH`, so keep the system directories):

```bash
systemctl --user edit kindevai-runner    # system service: sudo systemctl edit kindevai-runner
```

```ini
[Service]
Environment=PATH=%h/.local/bin:%h/.nvm/versions/node/v22.11.0/bin:/usr/local/bin:/usr/bin:/bin
```

```bash
systemctl --user restart kindevai-runner # only this change needs a restart
```

On macOS, add an `EnvironmentVariables` dictionary with `PATH` to `~/Library/LaunchAgents/io.kindevai.runner.plist`.

A Linux system service runs as
`kindevai-runner` and cannot read a CLI in your home directory: install it for the whole machine
(`sudo npm install -g @openai/codex`). Add only directories that nobody but you or root can write to: the runner runs what it finds there.

## Public IPv4 for AI { #public-ipv4 }

A new runner gets no AI steps until you decide where its AI traffic may leave from. On the runner's page, or right in the
**Add runner** dialog:

- press **Confirm** next to the address the machine has now. Turn the VPN or proxy on first;
- or tick **Skip the IPv4 check on this runner** (Owner only, with identity confirmation).

Before every start of Claude Code or Codex, and every minute while one works, the runner measures its public IPv4 the way
the CLI connects. On a wrong or unknown address no CLI starts, a running one is stopped, and the step waits and continues
by itself when the VPN is back. For a changing address enter a short list or a range up to `/24`.

Set a proxy for the CLIs with `HTTPS_PROXY` in the environment of the runner's service. If the machine has IPv6, confirm it
together with IPv4 or turn it off. The check cannot rule out a leak in the moment between two measurements; the strict
sandbox below can. GitHub Actions runners are not checked.

## Strict egress sandbox (Linux, WSL2)

The CLI permission bypass (`--dangerously-skip-permissions` and the like) is allowed **only** inside the sandbox.
It needs kernel 5.12+, `nft` and unprivileged user namespaces. Ubuntu 24.04 restricts those:

```bash
echo 'kernel.apparmor_restrict_unprivileged_userns=0' | sudo tee /etc/sysctl.d/60-kindevai-userns.conf
sudo sysctl --system
```

Without it (macOS, or a profile that is not `strict`) the CLI runs on the host as the runner user and keeps asking
before acting. Details: [Security model](security.md#sandbox).

## CI workloads (`--ci-workloads`) { #ci-workloads }

A Linux runner with Docker can also host **GitHub Actions runners** for your repositories:

```bash
curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sudo sh -s -- runner --ci-workloads --server https://kindevai.example.com
```

!!! warning "Root-equivalent"
    With `--ci-workloads` the runner's service joins the `docker` group, which is root-equivalent on that host. AI
    attempts there run only in the strict sandbox, which hides Docker from them.

On an existing runner, the same command writes the polkit rule and merges the CI settings into the service file —
see [Upgrading → enable CI workloads](upgrading.md#ci-workloads). Everything else: [GitHub Actions runners](github-runners.md).

## Updating runners { #update }

Keep runners on the Control Plane's release. **Infrastructure → Servers** marks an older agent with
**Agent outdated**; an action it does not implement is refused with `agent_update_required`.

=== "From the panel"

    **Update agent** on the server's page, or **Update outdated agents (n)** on the list (Owner, confirmation and
    step-up, audited). The runner downloads the Control Plane's release from GitHub, checks the SHA-256, swaps the
    binary and rolls back if the new agent does not reconnect within 2 minutes. Needs a runner installed or upgraded
    by `install.sh` on Linux with systemd — details in [Upgrading → Update agents](upgrading.md#update-agent).

=== "On the host"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
    # system service: ... | sudo sh -s -- runner --upgrade   options: --version X.Y.Z --dry-run --yes --verify-attestation
    ```

## Useful `ai-runner run` flags

| Flag | Effect |
|---|---|
| `--projects <id,…>` | accept work only for these projects (checked by the runner itself) |
| `--max-parallel-steps N` | at most N workflow steps at once |
| `--cli-home <dir>` | a dedicated home for CLI logins, apart from yours |
| `--measure-space` | report space consumers to the Storage page (every 6 h) |
| `--usage-probe` | refresh Claude Code usage limits with a zero-token probe |
| `--repo-seed owner/name=/abs/path` | fill a large repository's first mirror from a local checkout |
| `--self-update=system\|user` | allow **Update agent** from the panel (set by `install.sh` with systemd; empty turns it off) |
| `--allow-terminal` | let the Owner open a shell on this host from the Dashboard (off by default; **outside the sandbox**) |
| `--ci-workloads`, `--allow-host-socket`, `--dind-image-repos` | GitHub Actions runners, see [GitHub Actions runners](github-runners.md) |

Full list: [Configuration reference](configuration.md#runner). A laptop that sleeps is fine: its attempts become
`UNKNOWN` and are reconciled when it returns.
