# Machines: every option

The [step-by-step guide](runners.md) adds a machine with one command. This page has the other ways, the requirements of
the sandbox and all the flags. A machine is called a **runner** in the panel and in the commands.

```mermaid
sequenceDiagram
  autonumber
  actor O as Owner
  participant CP as Control Plane
  participant R as Runner host
  O->>CP: Machines → Add machine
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

## What the install command does { #install-command }

Open **Machines → Add machine**, copy the command, run it on the machine and paste the one-time token when the installer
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

## Prepare a server over SSH { #ssh }

**Machines → Add machine → Connect over SSH** prepares an **Ubuntu or Debian** server (x86_64/aarch64,
systemd, apt) without you logging in. Needs `--public-url`.

1. **Host key** — the wizard shows the server's `SHA256:` fingerprint; compare it with
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server and confirm.
2. **Sign in** — root, a user with passwordless sudo, or with a sudo password; password or private key. The
   credentials live **only in the job's memory**: never stored, logged or put on a command line.
3. **Preflight and plan** — a read-only check (OS, CPU, memory, disk, Docker, cgroup v2, GitHub reachability…).
   Steps that change the system (packages, Docker) are marked and need your permission. If the runner gets **access to
   Docker**, the plan says so and asks separately, also when a runner already works there without it: that access is
   equivalent to root on the server.
4. **Install** — confirmed with a step-up. The Control Plane runs `install.sh runner --ci-workloads` there; the runner
   then appears on the Machines page for the usual fingerprint check.

Provisioning never touches other containers, the firewall, SSH configuration or the OS version and never reboots.
Running it again is safe.

## Install by hand { #by-hand }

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

## Install Claude Code or Codex { #cli-install }

The runner needs **one** of the two CLIs. By default you install it yourself; an AI CLI is never installed on its own (Go and Node.js are another matter: see [tools a task needs](#sdk)). The machine's page and **Add machine** show for each CLI whether it is installed, whether the service sees it, whether it is
signed in, and the next step. If one is missing:

- **From the panel** — **Install Claude Code** / **Install Codex**. Owner only, after a confirmation and a step-up, one
  install per runner at a time, audited. The panel sends only the CLI's name.
- **On the machine**, the same install by hand:

    ```bash
    ai-runner cli-install claude   # or codex
    # system service: sudo -u kindevai-runner /usr/local/bin/ai-runner cli-install claude \
    #   --cli-home /var/lib/kindevai-runner-home --data-dir /var/lib/kindevai-runner
    ```

- **Your own way** — any install the service finds on its `PATH` works and always comes first. The runner never
  changes it.

What an install does: the runner takes the vendor's official package with the native binary from `registry.npmjs.org`
(`@anthropic-ai/claude-code`, release channel `stable`; `@openai/codex`, `latest`), checks the registry's signature with
a key built into the runner and the SHA-512 it signs, unpacks it, and tries `--version`. Neither Node.js nor root is needed,
and no script of the package is run. The download goes through the proxy of the runner's default network profile (its
allowlist applies to agents, not to this). It is about 200 MB, and 500 MB on disk; 1 GB must be free.

The CLI goes to `<CLI home>/.local/share/kindevai-clis`, which belongs to the runner's user and which the runner looks in
after its `PATH`. It is not on your shell's `PATH`. A CLI installed this way does not update itself: use **Update** on the
runner's page or run `cli-install` again; the previous release stays for the tasks that still use it. To remove it, delete
that folder.

Supported: Linux (glibc 64-bit, musl too) and WSL2, macOS; x64 and arm64. **Not supported:** Windows outside WSL2, 32-bit
systems, other Unixes. The vendors' own system requirements apply (Claude Code: macOS 13+, Ubuntu 20.04+, Debian 10+).

The button is on by default, because it adds no power: only a listed CLI from its official source can be installed,
without root, by the Owner, who can already run these CLIs there. To turn it off on a machine, start the runner with
`--cli-install=off`, or set it for the service so that upgrades keep it (`systemctl --user edit kindevai-runner`, system
service: `sudo systemctl edit kindevai-runner`), then restart the service:

```ini
[Service]
Environment=KINDEV_RUNNER_CLI_INSTALL=off
```

The panel then shows only the command. The same goes for a runner older than this feature.

## A CLI the service cannot find { #cli-path }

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

## Go, Node.js and other tools a task needs { #sdk }

A step of a plan can need tools: `go`, `node`, `npm`, `python3`, `git`, `make`, `docker`. A task used to wait with
"no runner of this project has go" whenever the tool was not on the `PATH` of the runner's **service**, also when it was
installed one folder further. Now the runner gets a tool in three ways, in this order:

1. **On the service's `PATH`**, as before. This always comes first.
2. **Found beside the `PATH`**: the standard install folders and the version managers, see the table.
3. **Installed by the runner itself**: only Go and Node.js (with npm), only when a step needs one and the machine has
   none.

The card **Capabilities** on the machine's page shows every tool with its version and where it comes from: no note for
the `PATH`, "found outside the program's PATH", "installed by Kindevai", or "Not on the machine: it installs it by
itself when a step needs it".

### Where the runner looks { #sdk-find }

| Tool | Places, in this order |
|---|---|
| `go` | `/usr/local/go/bin`, `~/sdk/go*`, Homebrew, mise, asdf, `~/.local/bin`, `~/go/bin` |
| `node`, `npm` | nvm, fnm, Volta, mise, asdf, Homebrew, `~/.local/bin` |
| `python3` | pyenv, mise, asdf, Homebrew, `~/.local/bin` |
| `docker` | Homebrew, `~/.local/bin`, `~/.docker/bin` |
| `git`, `make` | Homebrew, `~/.local/bin` |
| all of them, last | `/usr/local/bin`, `/usr/bin` |

`~` is the home of the user the service runs as: a Linux system service runs as `kindevai-runner` and does not see the
version managers of your own account. Of a version manager the highest installed version is taken. Homebrew means
`/opt/homebrew` on macOS, `/home/linuxbrew/.linuxbrew` and `~/.linuxbrew` on Linux.

The list is fixed: no task, repository or panel setting adds a folder to it. A file is taken only when it is an
executable regular file, when its symbolic links stay inside the installation it was found in, and when the file and its
folders belong to root or to the runner's user and nobody else can write there. A tool that is found is used as it is,
whatever version the repository names.

Found tools are put on the `PATH` of the AI program **after** the service's own `PATH`. Inside the
[strict sandbox](#sandbox) only the system folders exist, so a tool from your home or from Homebrew does not count
there; the runner installs Go or Node.js for such a step instead.

The AI programs themselves (`claude`, `codex`) are not looked for this way: for them see
[A CLI the service cannot find](#cli-path).

### What the runner installs { #sdk-install }

| | Go | Node.js (with npm and npx) |
|---|---|---|
| Downloaded from | `go.dev`, `dl.google.com` | `nodejs.org` |
| Checked | SHA-256 from the official index | SHA-256 from `SHASUMS256.txt`, whose signature is checked with the Node.js release keys built into the runner |
| Versions | 1.21 and newer, below 2 | 20 and newer, below 40 |
| Without a version in the repository | the newest stable release | the newest LTS release |

Nothing else is installed. `python3`, `git`, `make` and `docker` have no official build that works without root: the
runner only looks for them, and a step that needs a missing one waits as before, until you install it.

**Which version.** The repository chooses only the version, and only inside the range of the table:

- Go: the `toolchain` line of `go.mod`, then `.go-version`, then the `go` line of `go.mod`. The `go` line names the
  oldest Go that builds the module, so the newest Go that satisfies it is taken.
- Node.js: `.nvmrc`, then `.node-version`, then `engines.node` of `package.json`.

`1.27.5` asks for exactly that version; `22`, `1.27`, `>=20 <23` or `^22.3.0` for the newest published one that fits.
Anything else in these files (an alias such as `lts/*`, a pre-release, an address, a command) says nothing, and the
default version is installed. A version outside the range, or one that was never published, is refused with the code
`version`. No file of the repository, no text of a task and no output of an AI program can name an address, a command
or a folder.

**How.** The download is `https` only and only from the hosts of the table; a redirect elsewhere is refused. It goes
through the proxy of the runner's default [network profile](network.md) (the profile's allowlist applies to agents, not
to this), and a strict profile without its proxy is refused. An archive that does not match its checksum or signature,
holds links or paths that lead out of it, or is larger than 400 MB (1 GB unpacked) is discarded and nothing is changed.
The release is unpacked into `<data dir>/sdks/<sdk>/<version>`, a folder of the runner's user that others cannot
write, without root; the system and your own installs are not touched. It is then started once (`go version`,
`node --version`) and made read-only. 1 GB must be free; one install takes 20 minutes at most.

**Afterwards.** The AI program gets the SDK's folder on its `PATH`; in the strict sandbox that folder is shown read-only.
The runner reports its capabilities again at once, without a restart, so tasks that waited for the tool start by
themselves. The next task reuses the same release and downloads nothing; two tasks that ask for the same release at
once cause one download. The three most recently used versions of an SDK stay; an older one is removed once nothing has
used it for 24 hours, and never while a task runs with it. A default version is compared with the official index again
after 30 days.

**What you see.** The task's chat says which machine installed what, which version, from where and with which SHA-256.
The audit log has the same under "Machine installed an SDK for a task". On the machine, every install and every reuse
is a line of `<data dir>/sdk-installs.jsonl`: time, SDK, version, source, file, SHA-256 and the task. To remove the
SDKs, stop the service and delete `<data dir>/sdks` (the folders are read-only: `chmod -R u+w` first).

Supported: Linux, WSL2 and macOS on x64 and arm64. On Alpine (musl) Node.js exists for x64 only, and not in every
version.

### When an install fails { #sdk-failed }

The AI program is not started, and the step does not use its retry budget. If another machine of the project has the
tool or can install it, the step goes there. Otherwise the task waits under **Waiting for you → Blockers** with "The machine could not
install an SDK", the reason and what to do; the same is written into the task's chat and the audit log. After you fixed it,
restart the service: the step goes on by itself once the machine reports its tools again, 10 minutes after the failure
at the earliest.

| Code | Reason | What to do |
|---|---|---|
| `disabled` | The install is off on this machine: `--sdk-install=off`, or the service runs as root | Install the SDK yourself, or [turn the install on](#sdk-off) |
| `platform` | There is no official build for the machine's system | Install the SDK yourself |
| `version` | The version the repository asks for is outside the range or is not published | Install that version yourself, or change the version in the repository |
| `source` | The download left the official hosts: a redirect, or a proxy that rewrites addresses | Check the machine's proxy and network profile |
| `network_profile` | The network profile cannot be applied to the download: a strict profile needs its proxy | Fix the profile on the machine's page |
| `proxy` | The profile's proxy refused the download or failed | Fix the proxy |
| `download` | The official site could not be reached | Check the network, and that the proxy lets `go.dev`, `dl.google.com` and `nodejs.org` through |
| `verification` | The archive did not match its official checksum or signature and was discarded | Check the network and the proxy: the download may have been replaced |
| `package` | The archive is not what the SDK looks like and was discarded | Check the network and the proxy |
| `no_space` | The disk is full | Free space on the machine |
| `directory` | The runner cannot write its SDK folder, or the folder is open to other users | Fix the owner and permissions of the data directory |
| `does_not_run` | The installed SDK does not start on this machine | Install the SDK yourself |
| `interrupted` | The service stopped during the install | Start it again |
| `timeout` | The download took too long | Check the network |
| `internal` | Anything else | The runner's log has the details |

The panel shows only these codes, never an error text: the details, with addresses and paths, stay in the runner's log.

### Turn the install off { #sdk-off }

The install is on by default: only Go and Node.js, only from their official sites, verified, without root. Looking for
installed tools cannot be turned off and installs nothing. There are two switches, and either one is enough:

- **For a project**, by the Owner: **Projects** → the project → **Autonomy** → **Missing SDKs** →
  **Stop installing SDKs**. See [What the agent may do alone](autonomy.md#sdk).
- **For a machine**, by whoever runs it: start the runner with `--sdk-install=off`, or set it for the service so that
  upgrades keep it (`systemctl --user edit kindevai-runner`, system service: `sudo systemctl edit kindevai-runner`),
  then restart the service:

    ```ini
    [Service]
    Environment=KINDEV_RUNNER_SDK_INSTALL=off
    ```

A runner that runs as root never installs an SDK, whatever is set. With the install off, the SDKs already installed
stay and are still used, and a step that needs a tool no machine has waits until you install it, as before.

A runner and a panel of different releases work together: an older panel ignores what the runner would install and
keeps waiting for a machine that has the tool; an older runner installs nothing.

## Strict egress sandbox (Linux, WSL2) { #sandbox }

The CLI permission bypass (`--dangerously-skip-permissions` and the like) is allowed with or without the sandbox (the sandbox is optional; a strict profile you assign must still verify).
The sandbox needs kernel 5.12+, `nft` and unprivileged user namespaces. Ubuntu 24.04 restricts those:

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
see [Upgrading → enable CI workloads](upgrading-reference.md#ci-workloads). Everything else: [GitHub Actions runners](github-runners.md).

## Updating runners { #update }

Keep runners on the Control Plane's release. **Machines** marks an older agent with
**The Kindevai program needs an update**; an action it does not implement is refused with `agent_update_required`.

=== "From the panel"

    **Update the program** on the server's page, or **Update the Kindevai program on N machines** on the list (Owner, confirmation and
    step-up, audited). The runner downloads the Control Plane's release from GitHub, checks the SHA-256, swaps the
    binary and rolls back if the new agent does not reconnect within 2 minutes. Needs a runner installed or upgraded
    by `install.sh` on Linux with systemd — details in [Upgrading → Update agents](upgrading-reference.md#update-agent).

=== "On the host"

    ```bash
    curl -fsSL https://raw.githubusercontent.com/tr1gl1de/kindevai/main/install.sh | sh -s -- runner --upgrade
    # system service: ... | sudo sh -s -- runner --upgrade   options: --version X.Y.Z --dry-run --yes --verify-attestation
    ```

## Useful `ai-runner run` flags

| Flag | Effect |
|---|---|
| `--projects <id,…>` | accept work only for these projects (checked by the runner itself) |
| `--max-parallel-steps N` | at most N workflow steps at once (default 6 when unset; capped by the platform's `--runner-slot-ceiling`) |
| `--cli-home <dir>` | a dedicated home for CLI logins, apart from yours |
| `--measure-space` | report space consumers to the Storage page (every 6 h) |
| `--usage-probe` | refresh Claude Code usage limits with a zero-token probe |
| `--repo-seed owner/name=/abs/path` | fill a large repository's first mirror from a local checkout |
| `--self-update=system\|user` | allow **Update the program** from the panel (set by `install.sh` with systemd; empty turns it off) |
| `--cli-install=on\|off` | let the Owner [install Claude Code or Codex](#cli-install) here from the panel (on by default) |
| `--sdk-install=on\|off` | let the runner [install a missing Go or Node.js](#sdk-install) for a step by itself (on by default; never as root) |
| `--allow-terminal` | let the Owner open a shell on this host from the panel (off by default; **outside the sandbox**) |
| `--ci-workloads`, `--allow-host-socket`, `--dind-image-repos` | GitHub Actions runners, see [GitHub Actions runners](github-runners.md) |

Full list: [Configuration reference](configuration.md#runner). A laptop that sleeps is fine: its attempts become
`UNKNOWN` and are reconciled when it returns.
