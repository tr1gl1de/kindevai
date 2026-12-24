# GitHub Actions runners: details

The [step-by-step guide](github-runners.md) deploys the first runner. This page explains the Docker modes, the resource
governor, schedules and every action.

```mermaid
flowchart LR
  subgraph CP["Control Plane"]
    W["Deploy form<br/>desired state"]
  end
  subgraph Node["Your server (ai-runner --ci-workloads)"]
    A["Agent<br/>state.json, governor, schedules"]
    subgraph S1["slice kindevai-ghr…"]
      G1["actions-runner"] --- D1["docker:dind sidecar"]
    end
    subgraph S2["slice kindevai-ghr…"]
      G2["actions-runner"]
    end
  end
  GH["GitHub"]
  W -- "desired state over WSS" --> A
  A --> S1
  A --> S2
  G1 <-- jobs --> GH
  G2 <-- jobs --> GH
```

## Use them in a workflow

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

- Runners register **without GitHub's default labels**; the defaults are `self-hosted` and `kindevai`.
- The image (`ghcr.io/actions/actions-runner`, pinned by digest) has the Docker CLI and buildx but **no
  `docker compose` plugin** — install it in a step if needed.
- `container:`, `services:` and `docker build` need the `dind` (or `host-socket`) mode.

## Docker modes and their risks

!!! danger "Treat every workflow as code with high access to the server"
    Persistent self-hosted runners are **not safe for public repositories**: a pull request from a fork runs its
    workflow on your server.

| Mode | Docker in jobs | Limits hold | Use for |
|---|---|---|---|
| `dind` *(default)* | privileged `docker:dind` sidecar per runner | yes — the slice limits everything the job starts | **trusted private repositories**. Privileged: a malicious workflow can become root on the server. For a public repository it needs the Owner's confirmation and a step-up. |
| `isolated` | none (no `container:`, `services:`, `docker build`) | yes | the safest mode; public repositories |
| `host-socket` | the host's Docker socket | **no** — containers run outside the limits | trusted opt-in only: the server owner must start the runner with `--allow-host-socket`; step-up; never for public repositories |

The agent accepts the `dind` sidecar image only as `docker:<version>-dind@sha256:…` from `docker.io/library/docker`
(a mirror: `--dind-image-repos registry.example.com/library/docker`).

## Resource governor { #governor }

The agent watches the whole server (CPU, available memory, PSI, free disk) every check interval of the node's
policy, **without the Control Plane**:

- sustained load over the thresholds **suspends** managed runners one at a time — idle before busy, lower priority
  first; a busy one gets **Wait on stop** to finish its job (force-stopped only in a critical memory state if the policy allows);
- after the recovery window, suspended runners start again one at a time, `startupIntervalSec` apart;
- a runner stopped by hand is never started by the governor; other applications are never touched;
- every decision is logged to `<data dir>/workloads/governor-decisions.jsonl` and shown on the runner page.

On the machine's policy page you set the CI budget, **Pause under load** and the schedule. The thresholds have no fields there: **Advanced**
lists the stored ones that differ from the standard values and can restore them; other values are set through
`PUT /api/runners/{id}/resource-policy`.

## Schedules and reboots

- A server schedule or a runner's own schedule (IANA time zone, weekly windows, may cross midnight) runs on the
  node. Outside its windows a runner is stopped (a busy one after its job); when a window opens it starts through the
  governor.
- After a host reboot the agent restores the last desired state, waits 120 s and starts runners one by one.
  `onBoot`: `respect_policy` (default), `resume` or `stay_off`.
- A manual **Stop** always wins over the governor and the schedule.

## Operating runners

| Action | Effect |
|---|---|
| **Start / Stop** | Stop gives the running job up to **Wait on stop** to finish, then ends it; the runner stays registered and stays stopped across reboots. |
| **Drain** | takes no new jobs; the running one gets **Wait on stop** (60 minutes by default) to finish, then is ended. The runner then stays on and takes nothing; **Restart** puts it back to work |
| **Restart**, **Update image**, **Re-register** | Update drains, pulls the pinned image and recreates the containers, keeping the registration |
| **Force stop** *(step-up)* | kills a running job |
| **Remove** *(step-up)* | drains, unregisters from GitHub, deletes containers, volumes, network and slice |
| **Fetch latest log** | last 500 lines from the server |

!!! note "Graceful stop has limits"
    GitHub's runner has no "finish the job, then exit" mode. Stop, Drain, governor suspensions and schedule windows
    first remove the runner's labels on GitHub and wait for the job; after the drain timeout (default 1 h, at least 1 min; **Force stop** ends a job at once) the job is
    killed (`job_force_terminated`). On a host shutdown running jobs are cancelled within 60 s.

Runner images are pinned as `repo:tag@sha256:…` (`latest` is refused) and GitHub's self-update is off. To move to a
newer actions-runner release, change the image over the API:
`PATCH /api/ghrunners/{id} {"image": "ghcr.io/actions/actions-runner:<version>@sha256:<digest>"}`.

To stop using a server for CI: remove its runners, drop `--ci-workloads` from the service's `ExecStart` and restart
it. Errors and fixes: [Troubleshooting](troubleshooting.md#github-actions-runners).
