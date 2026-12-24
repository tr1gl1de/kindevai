# Operating GitHub runners

[Русская версия](github-runners.ru.md) · [← README](../../README.md)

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
