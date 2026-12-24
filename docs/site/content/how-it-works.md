# How it works inside

**In plain words:** a planner writes a plan, you approve it when it is risky, an agent changes the code in a separate folder,
your tests run, a second agent reviews, GitHub runs its checks, and the change is merged into `dev`. The
[first task](first-task.md) shows this with pictures. This page is for those who want the exact rules.

## The flow of a task

```mermaid
flowchart TD
  YT["YouTrack issue tagged <code>kindevai</code><br/>or a task created in the Dashboard"] --> PLAN
  PLAN["AI planner (read-only)<br/>issue + up to 3 KB articles → plan JSON"] --> POL{"Policy Evaluator<br/>risk can only go up"}
  POL --> READY["READY"]
  POL -- "Ask me / member's task" --> APPR["AWAITING_APPROVAL<br/>Owner approves the plan"]
  APPR --> READY
  READY --> IMPL["Implementer on a runner<br/>git worktree, branch feature/&lt;task&gt;--&lt;step&gt;"]
  IMPL --> TEST["Repository test command<br/>(evidence, not the model's claim)"]
  TEST -- fail --> IMPL
  TEST -- pass --> REV["Independent reviewer<br/>other CLI when possible, read-only"]
  REV -- "changes requested (≤ 2 rounds)" --> IMPL
  REV -- approve --> PR["Push + pull request into dev"]
  PR --> CI{"CI check runs"}
  CI -- "red (≤ 3 fix rounds)" --> IMPL
  CI -- green --> GATE{"Merge gate<br/>With review: Owner · Full: L0/L1 policy, L2/L3 Owner"}
  GATE --> MERGE["Merge commit into dev"] --> DONE["COMPLETED<br/>comment in YouTrack, Telegram notice"]
```

| Stage | What happens | Where you see it |
|---|---|---|
| **Intake** | Issues with the project's trigger tag are polled every 60 s (webhook optional). The task runs for the platform account linked to **whoever applied the tag**, if that account may start AI in the project. | Tasks, project page |
| **Plan** | The planner (an AI program) runs read-only in a worktree. Its context (issue, KB articles) is fenced as **untrusted text** that cannot change rules, scope or permissions. An invalid plan gets one repeat, then the task fails. | Task page → plan versions |
| **Approve** | A deterministic Policy Evaluator applies the project's rules (paths, migrations, auth, schema): it can only **raise** the AI's risk level. L2/L3 work starts too, but its merge waits under **Waiting for you → Decisions**. A newer plan version supersedes pending approvals. | Approvals, Telegram |
| **Discuss** | Before approving, chat with the planner about the plan; a new JSON plan in its answer becomes the next version (it cannot lower the risk). | Task page → plan chat |
| **Implement** | The step runs on an approved machine granted the project, with the needed AI program, on its own branch. Files changed outside the plan's list are shown to you when a merge waits for your review, but do not stop the step. A file in a switched-on risk category makes the merge wait. | Task page → attempts, output |
| **Test** | After the AI program, the machine runs the repository's test command itself and reports exit code and output. A missing or failing result fails the attempt. | Task page → test evidence |
| **Review** | A reviewer AI program (preferably not the author's) reads the bounded diff and answers `approve` or `changes_requested`. At most 2 fix rounds. | Task page → verdict |
| **PR + CI** | A pull request into the integration branch (`dev`). Red CI reopens the step with the failed checks' summaries; at most 3 CI fix rounds, then **BLOCKED** (`ci`). A repository without any CI is merged like after green CI, unless **Require CI** is on. | PR card, Alert Center |
| **Merge** | A merge commit pinned to the expected head SHA. A moved head or a protected base blocks the task instead. `main`/`master` are never a target. | Task page, YouTrack, Telegram |
| **Conflict** | When `dev` changed the same files meanwhile, the agent merges `dev` into the task's branch on the machine (a merge, never a rebase or force push), resolves the clash, runs the tests and gets a review, then pushes; CI and the merge run again. At most 3 rounds; a large conflict, protected or generated files, or a failed resolution stop and ask you. | Task conversation, Telegram, Decisions |

## How much the agent does alone { #autonomy }

Work starts without asking. By default (**With review**) every merge into `dev` waits for the Owner; with **Full**, chosen on
the project's **Autonomy** tab for the project or for one repository, only L2/L3 merges do: [What the agent may do alone](autonomy.md) shows the choices, the pause and where to see
what ran without approval. The exact rules:

- The setting is read at the moment of each start and merge, so a stricter one applies to running tasks too. A question
  the Owner was already asked stays the Owner's.
- Of several repositories in one task the strictest one decides.
- It never lifts green CI or the approving independent review. The sandbox and the address check are optional and set up separately.
- Into `main` or `master` the platform can only open a pull request, never merge or push, whatever the setting says.
- Allowing more needs a step-up; every change goes to the audit log with the old and the new value.

## Task states

These are the server's states. The screens show five of them in plain words: [Where a task stands](first-task.md#states).

```mermaid
stateDiagram-v2
  [*] --> CREATED
  CREATED --> ANALYZING: Make a plan
  ANALYZING --> READY
  ANALYZING --> AWAITING_APPROVAL: Ask me, member's task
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

`BLOCKED` always carries a reason: `runner` (no eligible machine), `agent` (no permitted AI program), `cli_limit` (usage
limit or logout), `ci`, and so on. The task page says what unblocks it; once resolved, the task returns to the
state it was blocked in. A `FAILED` task can be retried: its plan becomes a new version and goes through the
policy and approvals again.

## Agents and routing

On **Agents** the Owner enables or disables each AI program (Claude Code, Codex) globally and per project, and binds the
**planner**, **implementer** and **reviewer** roles to a program and model with an ordered fallback. The scheduler picks
the first permitted program an eligible machine has installed and is not cooling down on after a usage limit. **Emergency
stop** cancels running sessions too.

Machines report their AI programs' subscription windows (Claude Code's 5-hour and weekly, Codex's primary/secondary): a program
at 90%+ ranks lower; a used-up window holds the program until the reset and raises an alert.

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

- **Nothing is lost on disconnect**: commands are a per-machine transactional log re-sent until acknowledged; machine
  events go to an on-disk spool first and are deleted only after the Control Plane committed them.
- **External calls never block the UI**: YouTrack, GitHub and Telegram calls go through a durable outbox with
  retries; incoming webhooks are stored in an inbox and deduplicated.
- **Agent outputs**: files an agent returns are stored as task artifacts and shown in the task's **Files** panel;
  they can be sent to Telegram or shared once by a short-lived link.

## What you see in the Dashboard

On a computer the panel is laid out like an editor: the sections on the left edge, the list of what needs you, what the
agents do and what comes next beside it, the open tasks as tabs, the task's chat on the right. Panels change
their width and fold (`Alt+1`, `Alt+2`, `Alt+0`). On a phone and in the Telegram Mini App the same screens come one at a
time.

| Page | Purpose |
|---|---|
| **Overview** | What waits for you, what the agents work on now, the capacity of your machines, metrics, integrations, recent activity. |
| **Tasks** | The active tasks (choose **All states** for the finished ones). A task opens as a tab: first what it needs from you, then its **Steps** in plain words with their tests and review, and **About the task**; no code (the pull request on GitHub has it). Beside it the [**Task chat**](first-task.md#chat). |
| **Waiting for you** | Plans and merges waiting for the Owner (**Decisions**), what holds tasks (**Blockers**), **Alerts**, and the **Agent queue**. |
| **Machines**, **GitHub runners** | The machines that do the work, what each still needs, its load and limits; GitHub Actions runners. |
| **Agents** | Which AI program does what, roles, limits. |
| **Settings** | Step-by-step setup, integrations, Telegram, users, network, storage, maintenance, audit log. |

**Search** in the header (`Ctrl+K`, on a Mac `⌘K`) opens any of these pages, a project, a recent task or a machine by name, and
starts a new task or adding a machine. You find only what you may see, and nothing is approved or deleted from there.

Next: [Security model](security.md).
