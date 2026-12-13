# How it works inside

**In plain words:** a planner writes a plan, you approve it when it is risky, an agent changes the code in a separate folder,
your tests run, a second agent reviews, GitHub runs its checks, and the change is merged into `dev`. The
[first task](first-task.md) shows this with pictures. This page is for those who want the exact rules.

## The flow of a task

```mermaid
flowchart TD
  YT["YouTrack issue tagged <code>kindevai</code><br/>or a task created in the Dashboard"] --> PLAN
  PLAN["AI planner (read-only)<br/>issue + up to 3 KB articles → plan JSON"] --> POL{"Policy Evaluator<br/>risk can only go up"}
  POL -- "L0 / L1" --> READY["READY"]
  POL -- "L2 / L3" --> APPR["AWAITING_APPROVAL<br/>Owner approves the plan"]
  APPR --> READY
  READY --> IMPL["Implementer on a runner<br/>git worktree, branch feature/&lt;task&gt;--&lt;step&gt;"]
  IMPL --> TEST["Repository test command<br/>(evidence, not the model's claim)"]
  TEST -- fail --> IMPL
  TEST -- pass --> REV["Independent reviewer<br/>other CLI when possible, read-only"]
  REV -- "changes requested (≤ 2 rounds)" --> IMPL
  REV -- approve --> PR["Push + pull request into dev"]
  PR --> CI{"CI check runs"}
  CI -- "red (≤ 3 fix rounds)" --> IMPL
  CI -- green --> GATE{"Merge gate<br/>L0/L1: policy · L2/L3: Owner"}
  GATE --> MERGE["Merge commit into dev"] --> DONE["COMPLETED<br/>comment in YouTrack, Telegram notice"]
```

| Stage | What happens | Where you see it |
|---|---|---|
| **Intake** | Issues with the project's trigger tag are polled every 60 s (webhook optional). The task runs for the platform account linked to **whoever applied the tag**, if that account may start AI in the project. | Tasks, project page |
| **Plan** | The planner CLI runs read-only in a worktree. Its context (issue, KB articles) is fenced as **untrusted text** that cannot change rules, scope or permissions. An invalid plan gets one repeat, then the task fails. | Task page → plan revisions |
| **Approve** | A deterministic Policy Evaluator applies the project's rules (paths, migrations, auth, schema): it can only **raise** the AI's risk level. L2/L3 wait on **Approvals**. A newer revision supersedes pending approvals. | Approvals, Telegram |
| **Discuss** | Before approving, chat with the planner about the plan; a new JSON plan in its answer becomes the next revision (it cannot lower the risk). | Task page → plan chat |
| **Implement** | The step runs on an approved runner granted the project, with the needed CLI, on its own branch. Files outside the approved scope stop the step until you approve them. | Task page → attempts, output |
| **Test** | After the CLI, the runner runs the repository's test command itself and reports exit code and output. A missing or failing result fails the attempt. | Task page → test evidence |
| **Review** | A reviewer CLI (preferably not the author's) reads the bounded diff and answers `approve` or `changes_requested`. At most 2 fix rounds. | Task page → verdict |
| **PR + CI** | A pull request into the integration branch (`dev`). Red CI reopens the step with the failed checks' summaries; at most 3 CI fix rounds, then **BLOCKED** (`ci`). A repository without CI is never merged automatically. | PR card, Alert Center |
| **Merge** | A merge commit pinned to the expected head SHA. A moved head, conflict or protected base blocks the task instead. `main`/`master` are never a target. | Task page, YouTrack, Telegram |

## How much the agent does alone { #autonomy }

By default you approve L2/L3 plans and their merges. On the project's **Autonomy** tab the Owner can change that:

| Choice | What happens |
|---|---|
| **Ask me at every step** | You approve the plan and the merge into `dev`. Low-risk plans (L0/L1) go on by the risk policy. |
| **Work alone up to dev** | The agent starts and merges into `dev` by itself. |
| **Work alone and open a pull request into main** | The same, and one pull request from `dev` into `main` (or `master`) is kept open with the list of tasks. **You merge it**: the platform cannot. |
| **My own combination** | Each step on its own. |

- A merge always needs **green CI** and an **approving independent review**. A repository without any CI needs its own
  switch; failing CI is never merged. When the fix rounds run out, the task stops and asks.
- A repository can differ from the project; for a task that touches several, the strictest one decides.
- **Pause now** stops automatic starts and merges at once. **Ask me about this task** (task page → Details) does it for
  one task.
- Changes apply to running tasks too. Something you were already asked keeps waiting for your answer.
- The task page lists what ran without your approval, and who allowed it and when.

!!! warning "Public repositories and shared trackers"
    If other people can write issues, their text reaches the agent, and nobody looks at the work before `dev`. The
    panel warns you before you turn this on.

## Task states

```mermaid
stateDiagram-v2
  [*] --> CREATED
  CREATED --> ANALYZING: Plan with AI
  ANALYZING --> READY: L0/L1
  ANALYZING --> AWAITING_APPROVAL: L2/L3
  AWAITING_APPROVAL --> READY: approved
  READY --> RUNNING
  RUNNING --> VERIFYING: PR open, CI / merge gate
  VERIFYING --> COMPLETED: merged into dev
  RUNNING --> BLOCKED: runner, agent, cli_limit, ci…
  BLOCKED --> RUNNING: resumed (back to where it was)
  RUNNING --> FAILED
  FAILED --> ANALYZING: Retry
  RUNNING --> CANCELLED
  COMPLETED --> [*]
```

`BLOCKED` always carries a reason: `runner` (no eligible runner), `agent` (no permitted CLI), `cli_limit` (usage
limit or logout), `ci`, and so on. The task page says what unblocks it; once resolved, the task returns to the
state it was blocked in. A `FAILED` task can be retried: its plan becomes a new revision and goes through the
policy and approvals again.

## Agents and routing

On **Agents** the Owner enables or disables each CLI (Claude Code, Codex) globally and per project, and binds the
**planner**, **implementer** and **reviewer** roles to a CLI and model with an ordered fallback. The scheduler picks
the first permitted CLI an eligible runner has installed and is not cooling down on after a usage limit. **Emergency
stop** cancels running sessions too.

Runners report their CLIs' subscription windows (Claude Code's 5-hour and weekly, Codex's primary/secondary): a CLI
at 90%+ ranks lower; a used-up window holds the CLI until the reset and raises an alert.

## Where things live

```mermaid
flowchart LR
  subgraph CP["Control Plane"]
    direction TB
    S[("SQLite WAL<br/>tasks, plans, audit, outbox")]
    K["master.key<br/>(AES-256-GCM vault)"]
    A["artifacts/<br/>attachments, outputs"]
  end
  subgraph R["Runner data dir"]
    direction TB
    RK["keys/ed25519.pem"]
    RR["repos/ — bare mirrors"]
    RW["workspaces/ — one worktree per attempt"]
    RE["events/ — on-disk spool"]
  end
  CP <-- "commands / events<br/>acknowledged, replayed" --> R
```

- **Nothing is lost on disconnect**: commands are a per-runner transactional log re-sent until acknowledged; runner
  events go to an on-disk spool first and are deleted only after the Control Plane committed them.
- **External calls never block the UI**: YouTrack, GitHub and Telegram calls go through a durable outbox with
  retries; incoming webhooks are stored in an inbox and deduplicated.
- **Agent outputs**: files an agent returns are stored as task artifacts and shown in the task's **Files** panel;
  they can be sent to Telegram or shared once by a short-lived link.

## What you see in the Dashboard

| Page | Purpose |
|---|---|
| **Overview** | Tasks completed, PRs merged, agent hours, median time to merge; runners, approvals, alerts. |
| **Tasks** | Every task, its plan revisions, steps, attempts, output, files and agent time. |
| **Waiting for you** | Plans and merges waiting for the Owner, what blocks tasks, the agents' queue, alerts. |
| **Machines**, **GitHub runners** | Servers and the runners on them; GitHub Actions runners. |
| **Agents** | CLI routing, roles, limits. |
| **Settings** | Setup guide, integrations, Telegram, users, network, storage, maintenance, audit log. |

Next: [Security model](security.md).
