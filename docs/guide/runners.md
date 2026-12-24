# Runners

[Русская версия](runners.ru.md) · [← README](../../README.md)

The Owner adds a machine on the **Machines** page: **Add machine** opens a dialog with the ready
`install.sh … runner --server <URL>` command (the first `--public-url` origin, else the browser's address; a release
build pins its own `--version`) and, apart from it, a one-time enrollment token (256 bits, valid 10 minutes, only its
SHA-256 is stored). The installer asks for the token on the terminal, so it never appears in argv or shell history.
The dialog follows the machine (registered → approve → online), replaces an expired token in place and warns when the
address is loopback or plain HTTP (KIN-266). With the binary already there, `ai-runner enroll --server <URL>` does the same. The runner generates an Ed25519 key pair and
registers its public key at the public, rate-limited `POST /api/runners/enroll`; it becomes **pending** and cannot
connect or receive work. The Owner compares the OpenSSH-style fingerprint (`SHA256:…`, the same as `ssh-keygen -lf`)
with `ai-runner fingerprint` on the machine and approves it for an explicit list of projects; later they can change the
projects, disable/enable or revoke it (revocation is final; re-enroll with a new key). Remote runners need HTTPS
(the Caddy profile); plain HTTP is for a runner on the same host only. Owner API: `POST/GET /api/runners/enrollment-tokens`,
`POST /api/runners/enrollment-tokens/{id}/revoke`, `GET /api/runners`, `GET /api/runners/{id}`,
`POST /api/runners/{id}/{approve|disable|enable|revoke}`, `PUT /api/runners/{id}/projects`.

**Runner version and command gating** (KIN-231). On every connect a runner reports its agent release and the command
kinds it implements. `GET /api/runners` returns `agentVersion`, `agentStatus` (`current`, `outdated` — older than the
Control Plane's release, or from before version reporting — `newer`, `unknown` for dev builds or a runner that never
connected) and `controlPlaneVersion`; **Machines** marks an outdated agent. The Control Plane never queues a command the
agent did not advertise (an older agent would silently ignore it): the action fails with `409 agent_update_required`
instead. Runners from before this release implement the commands that existed then.

**Update the program** (KIN-232). On **Machines**, an outdated agent that can update itself gets an **Update the program** action on
its page, and the list offers **Update the Kindevai program on N machines**. Owner only, after a confirmation and a step-up;
`runners.agent_update_requested` and `runners.agent_update_result` are audited. The Control Plane sends only its own
release version (`agent.update`), never a URL or a checksum. The runner opts in with `ai-runner run --self-update=system`
(or `user`; `install.sh` sets it, Linux with systemd only; `--self-update=` turns it off) and then may only start `kindevai-runner-update.service`
(for a system install a polkit rule allows the `kindevai-runner` user exactly that). The update unit downloads the
release only from `https://github.com/tr1gl1de/kindevai/releases`, over HTTPS, derives the asset name itself and checks
its SHA-256 against the release's `SHA256SUMS`; it refuses a version that is not newer than the installed one. It
keeps the previous binary as `ai-runner.prev`, swaps in the new one with a rename and restarts the runner; if the new
agent does not connect to the Control Plane within 2 minutes, the previous binary comes back and runs again. The
outcome (`updated`, `rolled_back`, `failed`) shows on the machine page. Build provenance is not checked here (that needs
`gh`): use `install.sh --verify-attestation` when you require it. An agent without the opt-in shows the `install.sh`
command instead (API: `POST /api/runners/{id}/agent-update`, `POST /api/runners/agent-update` with `runnerIds`; `409`
`agent_update_required`, `agent_current`, `agent_update_running`, or `no_release_version` for a development build of
the Control Plane). While a requested update has no outcome yet (at most 45 minutes), the server shows it as running and
a second request is refused with `409 agent_update_running` (KIN-257); a failure before anything is replaced (download,
checksum, missing release) is reported within seconds, without restarting the runner.
Hardening (KIN-259): redirects of a download are followed only to `github.com` and GitHub's release asset hosts
(`release-assets.githubusercontent.com`, `objects.githubusercontent.com`); leftovers of a killed download are removed;
`--timeout` is at most 10 minutes and the update unit has 45 minutes to finish and 5 minutes to roll back when it is
stopped. If the update unit is killed while it waits for the new agent (a reboot, the OOM killer), a marker in its state
directory survives and the runner starts the unit again when it comes up: the new agent is confirmed or rolled back.
Attempts are at least a minute apart. The runner's own user can ask its update unit for an update and write the files
the outcome is reported from, but it can only reach a newer official release; the Control Plane records every request
it sends and audits an outcome it never asked for, or one that contradicts the request or the reported agent version,
with `integrity` = `unsolicited`, `target_mismatch` or `agent_version_mismatch`. When `install.sh` adds
`--self-update` to an existing runner unit it says so.

## Provisioning a server over SSH

Instead of logging in yourself, the Owner can let the Control Plane prepare an **Ubuntu or Debian** server (x86_64 or
aarch64, systemd, apt, github.com reachable): **Machines → Add machine → Connect over SSH** walks through the steps
below, which are also available over the API. It needs `--public-url`, because the new runner connects back to it.

1. **Host key.** `POST /api/provisioning/hostkey {host, port}` connects without logging in and returns the server's key
   type and `SHA256:` fingerprint. Compare it with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server,
   then confirm it: `POST /api/provisioning/known-hosts {host, port, keyType, fingerprint}`. Every later connection
   accepts only that key; a different key fails the job and is never replaced silently (after a reinstall,
   `POST /api/provisioning/known-hosts/forget` and confirm again).
2. **Job.** `POST /api/provisioning/jobs` with the address (IPv4, IPv6 or a name), the port, the user and the login:
   `auth: "password"` with `password`, or `auth: "key"` with `privateKey` (and `passphrase`). Root, a user with
   passwordless sudo, or a user whose sudo asks for a password (`sudoPassword`, else the login password) all work.
   The credentials stay **only in the memory** of that job: they are never stored, logged, sent through the outbox or
   put on a command line (the sudo password and the enrollment token go over the encrypted session's stdin), and they
   are wiped when the job ends, after 15 minutes without a confirmation, or when the Control Plane restarts (the job then
   fails as `interrupted`; start it again). At most two jobs run at once.
3. **Preflight and plan.** The job runs a read-only check as root: OS and version, kernel, CPU, memory, swap, disk, load,
   disk and network throughput, Docker and Compose, cgroup v2, an existing Kindevai runner, GitHub and ghcr.io
   reachability, running and Kindevai-managed containers. It changes nothing on the server. The job then waits in
   `awaiting_confirmation` with the preflight and the plan: missing tools (`curl`, `git`, `tar`, `ca-certificates`),
   `docker.io` from the distribution's repository if Docker is missing, the runner, and its registration. Steps that
   change the system (packages, Docker) are marked dangerous.
4. **Install.** `POST /api/provisioning/jobs/{id}/confirm {confirmDangerous, confirmDockerAccess}` needs a
   step-up (scope `provision:<job id>`) and, when there are dangerous steps, `confirmDangerous: true`. When the runner
   gets access to Docker, new or already installed without it, the plan's `runner` step has `dockerAccess` and the
   server refuses without `confirmDockerAccess: true` (409 `confirm_docker_access`, KIN-317): that access is
   root-equivalent. If the service changed since the check, the install stops before it grants anything. The Control Plane issues a
   one-time enrollment token and runs its own `install.sh runner --ci-workloads --token-file <0600 file>`; the runner
   then appears on the Machines page for the usual fingerprint check and approval. Progress: `GET
   /api/provisioning/jobs/{id}` or the server-sent events of `GET /api/provisioning/jobs/{id}/events`; `POST
   /api/provisioning/jobs/{id}/cancel` stops a job before the install.

Running it again is safe: Docker is installed only if missing, an enrolled runner is upgraded but not registered again,
keeping the settings in its service file; a runner installed without CI workloads gets `--ci-workloads` merged into that
file (the plan says so, KIN-255). Provisioning never restarts or reconfigures an existing Docker daemon, never touches
other containers, volumes, networks or Compose projects, the firewall, routing, the SSH configuration, never upgrades
the OS and never reboots. With `--ci-workloads` the runner's service also joins the `docker` group, which is
root-equivalent on that server, and a polkit rule (`/etc/polkit-1/rules.d/50-kindevai-runner-slices.rules`) lets it
set limits on, start and stop only its own `kindevai-ghr*.slice` units.

**CI workloads (`ai-runner run --ci-workloads`).** The runner then runs GitHub Actions runners the Control Plane
describes, each in its own containers (restart policy `no`: the agent decides what runs) and systemd slice. It keeps
the last desired state in `<data dir>/workloads/state.json` and goes on without the Control Plane; registration
tokens are requested just in time and passed to `config.sh` only in its environment; the registration itself lives
in the runner's own Docker volume. Stopping a runner first removes its labels on GitHub and waits for the running
job (the drain timeout then kills it, logged as `job_force_terminated`). AI attempts on such a runner run only in the
strict egress sandbox; a host without Docker, manageable slices or the strict sandbox reports why and runs nothing.

**Docker modes of a CI runner and their risks.** Treat every workflow as code with high access to the server.
- `dind` (default, recommended): a per-runner privileged `docker:dind` sidecar in the runner's slice. The slice
  limits CPU and memory of everything the job starts (containers, `docker build` steps) — verified by integration
  tests. Privileged: it is not a security boundary against malicious workflows, which can become root on the server
  and escape the limits; use it for trusted private repositories only. **Persistent self-hosted runners are not safe
  for public repositories** (a pull request from a fork runs its workflow on your server): use `isolated` there, or
  keep the repository private. A `dind` deploy or start for a public repository answers `409 public_repository_dind`
  unless the Owner confirms the risk (`confirmPublicDind: true`, with a step-up); the deploy form offers private
  repositories only. When a `dind` runner's repository turns public it keeps running, but the Owner gets a
  `public_repository_dind` alert and an audit entry. Rootless dind and sysbox were considered and not adopted: rootless
  dind still needs a privileged container, and sysbox means installing a runtime into the host's Docker daemon, which
  the platform never changes. When the disk runs low the agent prunes only that sidecar's own daemon between jobs; removing the
  runner deletes its volumes. The host's Docker and other containers are never touched.
- `isolated`: no Docker in the job (no `container:`, `services:` or `docker build`); the safest mode.
- `host-socket` (trusted opt-in only): the host's Docker socket in the runner. The job is root on the node and
  containers it starts run outside the runner's limits — **no resource guarantee**. Needs the trusted flag and a
  step-up, is never allowed for a public repository, and on a server flagged as hosting critical applications or
  running other containers it needs an explicit confirmation. The server's owner must also allow it locally: the
  runner offers `host-socket` only when started with `ai-runner run --ci-workloads --allow-host-socket` (off by
  default; add the flag to `ExecStart` of the service file). Without it the agent refuses such runners and stops
  running ones (fail closed). Containers a job started on the host's daemon are not stopped with the runner. Files
  they leave as root in `<data dir>/ghr/<id>` are removed with the runner by a short-lived helper container from the
  runner's own pinned image (no network, only that directory mounted). The agent never follows a symlink there.

The agent checks the privileged `dind` sidecar image itself, whatever the Control Plane sends: only
`docker:<version>-dind@sha256:…`, from `docker.io/library/docker` by default. A mirror is allowed with
`--dind-image-repos registry.example.com/library/docker` (comma-separated; the list replaces the default). Any other
image fails the runner before anything is pulled.

**Resource Governor.** On such a runner the agent also watches the whole OS (CPU, MemAvailable, PSI, free disk on
Docker's filesystem) every check interval of the node's resource policy, without the Control Plane. Sustained load
over the policy's thresholds suspends managed runners one at a time — idle before busy, lower priority first; a busy
one finishes its job first and is killed only in a critical memory state when the policy allows `forceStop`. Once
the recovery thresholds have held for their window, suspended runners start again one at a time, `startupIntervalSec`
apart. On small nodes absolute memory minimums apply on top of the percentages. A runner stopped by hand, or held
for any other reason, is never started by the governor, and nothing starts without fresh metrics. Third-party
applications, AI sessions and the agent itself are never touched. Each decision is written to
`<data dir>/workloads/governor-decisions.jsonl` (reason, metrics, threshold, policy, outcome; 1000 lines, one rotated
file) and reported to the Control Plane.

**Schedules and reboots.** A node's schedule (`GET/PUT /api/runners/{id}/schedule`: IANA time zone, weekly windows
of days + start/stop, a window may cross midnight) or a runner's own (`PUT /api/ghrunners/{id}/schedule`) runs on the
node without the Control Plane. Outside its windows a runner is stopped (a busy one after its job); when a window
opens it starts only through the governor (fresh metrics, no overload, budget, one at a time). A manual stop and the
governor's protection always win over the schedule. After a host reboot the agent restores the last desired state
from disk, waits 120 s for the node to settle and starts the allowed runners one by one; `onBoot` chooses
`respect_policy` (default: what was running comes back), `resume` (every runner not stopped by hand) or `stay_off`
(until started by hand). A runner stopped by hand stays stopped. With `--ci-workloads` the service is
`Restart=always` with `TimeoutStopSec=90s`; on a host shutdown the agent stops its runners within 60 s.

**Deploying runners and using them in a workflow.** Infrastructure → GitHub runners → **Deploy runners** opens one
form: the server, a private repository the GitHub App reaches (the App needs the Repository permission
"Administration: Read and write"), the number of runners and the CPU (fractions allowed) and memory of each; labels,
Docker mode, swap, priority, drain timeout and an own schedule are folded under Advanced settings, with safe defaults
and a line that says what is chosen there. Beside the form (above the button on a phone) it says what the runners take
of the server's CI capacity and what is left, what to reduce when they do not fit, and what will happen on the server
and on GitHub. A plan over the capacity asks for an explicit confirmation (`409 oversubscribed` →
`confirmOversubscription`). After a lost answer the page reads the runners again before it offers another try, so
that what was created is shown instead of being started again (this is the browser's memory: after a reload or on
another device, check the runner list first). After the start the same page follows each runner until it runs on the server and is
registered on GitHub. A server's CI budget, its pause under load,
schedule and `onBoot` are edited at Machines → the machine → Limits and policy → **Edit policy, budget and schedule**; a runner's own
limits, priority and schedule on its page. The governor's thresholds have no fields: the page lists the ones that differ from
the standard values and can restore them. A minimal workflow that runs on the managed runners picks them by their
labels (the defaults are `self-hosted` and `kindevai`):

```yaml
# .github/workflows/ci.yml in the repository the runners were deployed for
name: CI
on: [push, pull_request]
jobs:
  test:
    runs-on: [self-hosted, kindevai]   # every label must match a runner's labels
    timeout-minutes: 30
    steps:
      - uses: actions/checkout@v4
      - run: make test
```

The official runner image (`ghcr.io/actions/actions-runner`, pinned by digest) has the Docker CLI and buildx but no
`docker compose` plugin: install it in a step if a job needs it. `container:`, `services:` and `docker build` need the
`dind` (or `host-socket`) mode. Runners register without GitHub's default labels, so a workflow matches only the
labels the runner was deployed with; `runs-on: self-hosted` alone matches the default set.

## Operating GitHub runners

**Required permissions.** Only the Owner manages servers and GitHub runners. Removing a runner, force-stopping one,
bulk remove/force-stop, a deploy in `host-socket` mode, a confirmed `dind` deploy or start for a public repository and confirming a provisioning job ask for a fresh step-up. The
GitHub App needs the Repository permission **Administration: Read and write** on top of the ones in
[GitHub App](integrations.md#github-app); after adding it to an existing App, the owner of each installation must **approve the new
permission** (GitHub → Settings → Applications → Installed GitHub Apps, or the organisation's
Settings → GitHub Apps → the App → review and accept the request), otherwise GitHub refuses runner
registration (`permission_missing`). The platform uses it in a separate token limited to `{administration: write,
metadata: read}` and to one repository, only for registration and remove tokens, runner labels and deleting a runner
registration; AI agents never get it. On the server, a CI-enabled runner service is in the `docker` group, which is
root-equivalent there.

**Manual control.** GitHub runners → a runner: **Start**, **Stop** (gives the running job up to the wait on stop to finish, then ends it and stops; the runner
stays registered and stays stopped across reboots until started by hand), **Drain** (takes no new jobs; the current one gets
the wait on stop, then is ended; the runner stays on and takes nothing, and **Restart** puts it back to work), **Restart**, **Update image**, **Re-register**, **Force stop** (kills a running job) and
**Remove**. One operation runs per runner at a time (`409 operation_in_progress` otherwise; the lock is released by
the agent's answer or after 15 minutes). The list has bulk Start/Stop and, with a step-up, bulk Force stop/Remove.
**Fetch latest log** asks the server for the last 500 lines of the runner's log (the server must be online). A
manual Start or Stop always wins over the governor and the schedule.

**Limits of graceful shutdown.** GitHub's runner has no "finish the job, then exit" mode: SIGTERM cancels a running
job. So Stop, Drain, a governor suspension, a schedule window closing and Update first remove the runner's labels on
GitHub (new and queued jobs then wait for another runner), wait until no job process is left in the container, and only
then stop it; after the drain timeout (the runner's `drainTimeoutSec`, default 1 h, at least 1 min; **Force stop** ends a job at once) the job is killed and the runner
shows `job_force_terminated`. A residual race remains: a job GitHub assigned just before the labels were removed, or
between the last check and the stop, is cancelled and must be re-run. Without the Control Plane the labels cannot be
removed, so the window is larger. On a host shutdown or reboot the agent stops its runners within 60 s (25 s with a
service file written before this release) and **running jobs are cancelled**; the shutdown is not delayed further.

**Updating.** Upgrade the Control Plane and the servers together (see
[Upgrading an existing installation](installation.md#upgrading-an-existing-installation)). A runner's image is pinned as
`repo:tag@sha256:…` (`latest` is refused) and GitHub's self-update is off. **Update image** drains the runner, pulls the
pinned image, recreates its containers and keeps its registration. To move a runner to a newer actions-runner release,
change its image over the API (`PATCH /api/ghrunners/{id} {"image": "ghcr.io/actions/actions-runner:<version>@sha256:<digest>"}`):
changing the image or the limits recreates the containers the same way. GitHub refuses runners that are too old, which
shows as a failed runner with its log.

**Removing.** **Remove** (step-up) drains the runner, unregisters it from GitHub and deletes its containers, volumes,
network and slice; the host's Docker and other containers are not touched. If the server is offline or the agent could
not unregister, the Control Plane deletes the registration through the GitHub API — only the id GitHub lists under that
runner's own name. To stop using a server for CI, remove its runners, then drop `--ci-workloads` from the service's
`ExecStart` and restart it.

**Error recovery.**
- The agent keeps working without the Control Plane (last desired state on disk, governor and schedules local); a
  status report sent when the connection returns brings the pages up to date.
- Every action carries an `expiresAt` 10 minutes after it was sent; an agent that receives it later than that (plus
  5 minutes of clock tolerance, so about 15 minutes) refuses it with code `expired` and does nothing — an old Stop or
  Remove never fires hours later. Repeat the action. An agent
  restarted in the middle of an action reports it as `interrupted`.
- `registration_lost` (deleted on GitHub, or removed by GitHub after 14 days offline, or a registration id that GitHub
  does not list under the runner's name): the Control Plane sends a re-register by itself (at most every 15 minutes);
  **Re-register** does it at once.
- `repo_unavailable`: the repository was deleted or the App lost access; its runners are disabled without deleting
  anything and come back when the repository is reachable again. `public_repository`: a `host-socket` runner's
  repository became public; it is disabled and is not turned back on automatically. `public_repository_dind` (an
  alert, the runner keeps running): a `dind` runner's repository became public — stop it and redeploy as `isolated`,
  or make the repository private (the alert then clears).
- `image_pull_failed`, `offline` (the runner exited) and `failed`: the agent retries with a backoff from 30 s to
  30 min; check the log and the server's network profile/proxy, then **Restart**.
- A corrupt `<data dir>/workloads/state.json` is moved aside as `state.json.corrupt`; the next desired state from the
  Control Plane takes over the runner's existing containers.

**Troubleshooting.**

| Symptom | Cause and fix |
|---|---|
| Deploy answers `409 workloads_unsupported` | The server's runner does not run with `--ci-workloads`, or the chosen Docker mode is not available there. See the audit entry "Machine refused CI workloads" and the runner's journal (`journalctl -u kindevai-runner`): `docker_unavailable` (no Docker socket), `cgroup_unsupported` (no root and no polkit rule for the `kindevai-ghr*.slice` units, or cgroups it cannot manage), `strict_sandbox_required` (the strict egress sandbox does not work on this host — see [Add a runner](installation.md#7-add-a-runner)). The agent checks Docker and slices again every minute. |
| The SSH wizard fails with "its service starts without --ci-workloads" | The installer merges the flag into the runner's service file, but a drop-in in `/etc/systemd/system/kindevai-runner.service.d/` sets its own `ExecStart` without it. Add the flag there (or remove the override) and run the wizard again. |
| `host_key_mismatch` | The server's SSH key changed. Verify it on the server; after a reinstall forget the stored key and confirm the new one. |
| `permission_missing` / no repositories in the deploy form | Add "Administration: Read and write" to the App and approve it on the installation; install the App on the repository. |
| `409 oversubscribed` | The runners' limits exceed the server's CI budget or hardware; lower them or confirm the oversubscription. |
| `host-socket` is "Not available on this machine", or a runner shows "host-socket runners are not allowed on this node" | The server's runner was not started with `--allow-host-socket`. Add the flag to `ExecStart` (next to `--ci-workloads`) and restart the service, or use `dind`. |
| A `dind` runner fails with "dind sidecar image not allowed" | The sidecar image is not `docker:<version>-dind@sha256:…` from an allowed repository; list a mirror with `--dind-image-repos`. |
| `409 public_repository` / `409 critical_apps` | `host-socket` is never allowed for a public repository; on a server with other containers or marked as hosting critical apps it needs an explicit confirmation. |
| `409 public_repository_dind` | `dind` for a public repository needs the Owner's explicit confirmation and a step-up (the runner page asks for both on **Start**; a bulk start never confirms). Prefer `isolated`. |
| Runner `suspended` with a pressure reason | The governor protects the server; the runner page names the threshold and what brings it back. Decisions: `<data dir>/workloads/governor-decisions.jsonl` and the runner page. |
| Runner `suspended` / `schedule` or `host_shutdown` | Outside its schedule window, or the server is shutting down or has just booted (120 s settle). No alert is raised. |
| A job waits in GitHub's queue | No online runner has **all** the `runs-on` labels; compare them with the runner's labels. A drained or stopped runner has no labels. |
| A labels change or drain answers `runner_not_found` | GitHub does not list the runner's registration under its own name (deleted on GitHub, or a tampered registration file); the runner is registered again. Each labels request costs one extra runner listing on GitHub. |
| Action failed with `expired` | It reached the server about 15 minutes or more after it was sent (server offline); repeat it. |
| `docker compose: command not found` in a job | The official image has no compose plugin; install it in a step. |
