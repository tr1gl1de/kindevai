---
title: Kindevai
hide:
  - navigation
  - toc
---

# Kindevai { .kv-sr-only }

<div class="kv-hero" markdown>
![Kindevai](assets/lockup-light.svg#only-light)
![Kindevai](assets/lockup-dark.svg#only-dark)
<p class="kv-tagline">Collective intelligence. Individual care.</p>
</div>

**Kindevai** is a self-hosted platform that turns YouTrack tasks into code changes. AI CLIs (Claude Code, Codex) do
the work on **your own runners**, under **your approval rules**, and every change lands as a reviewed pull request
into `dev` — never into `main`.

[Quick start :material-rocket-launch:](quick-start.md){ .md-button .md-button--primary }
[How it works :material-cog-outline:](how-it-works.md){ .md-button }

## In 30 seconds

1. **Tag an issue** in YouTrack (`kindevai`) — or start a task from the Dashboard.
2. **An AI planner** reads the issue and the linked Knowledge Base articles and proposes a plan with a risk level.
3. **You approve** risky plans (L2/L3); low-risk ones (L0/L1) go straight on, by policy.
4. **An implementer** writes the code on a runner, in an isolated git worktree; the repository's tests run;
   **an independent reviewer** (preferably another CLI) checks the diff.
5. **A pull request into `dev`** is opened; red CI goes back to the agent; green CI is merged by policy or after your
   approval. Progress comes back to YouTrack and to Telegram.

## Architecture

```mermaid
flowchart LR
  subgraph you["You"]
    B["Browser / Telegram Mini App"]
  end
  subgraph cp["Control Plane — one Go process, 1 vCPU / 1 GB"]
    API["HTTP API + web UI"]
    DB[("SQLite (WAL)")]
    OB["Durable inbox / outbox"]
  end
  subgraph runners["Runners — your machines"]
    R1["ai-runner + AI CLIs<br/>git worktrees, sandbox"]
    R2["ai-runner --ci-workloads<br/>GitHub Actions runners"]
  end
  YT["YouTrack"]
  GH["GitHub (App)"]
  TG["Telegram"]
  B -- HTTPS --> API
  API --- DB
  API --- OB
  OB <--> YT
  OB <--> GH
  OB --> TG
  R1 -- "outbound WSS" --> API
  R2 -- "outbound WSS" --> API
  R1 -- "git push (short-lived token)" --> GH
```

<div class="grid cards" markdown>

-   :material-server:{ .lg } **Control Plane**

    One Go binary with the React UI embedded and SQLite in WAL mode. No PostgreSQL, Redis or queues.
    Runs on a 1 vCPU / 1 GB VPS.

-   :material-robot-outline:{ .lg } **Runners**

    A Go daemon on Linux, WSL2 or macOS. Dials **out** to the Control Plane over WSS — no inbound ports — and runs
    the AI CLIs in git worktrees, in a strict egress sandbox on Linux.

-   :material-shield-check-outline:{ .lg } **Guard rails**

    Approval policy, scope checks, independent review, CI gate, and a hard-coded ban on writes to `main`/`master`.

-   :material-cellphone:{ .lg } **Anywhere**

    The same web UI works as a Telegram Mini App; alerts and approvals reach you in Telegram. English and Russian.

</div>

## Where to go next

| I want to… | Read |
|---|---|
| Try it on my machine in 5 minutes | [Quick start](quick-start.md) |
| Put it on a server with HTTPS | [Installation](installation.md) |
| Add a machine that does the work | [Connecting runners](runners.md) |
| Understand the flow and the safety model | [How it works](how-it-works.md), [Security model](security.md) |
| Connect GitHub, YouTrack, Telegram | [GitHub App](github.md), [Installation → YouTrack](installation.md#connect-youtrack), [Telegram](telegram.md) |
| Track tasks on a board | [Kanban board](board.md) |
| See what is stuck and what runs next | [Blockers and agent queue](blockers.md) |
| Host GitHub Actions runners on my servers | [GitHub Actions runners](github-runners.md) |
| Look up a flag or variable | [Configuration reference](configuration.md) |
| Upgrade, back up, restore | [Upgrading and backups](upgrading.md) |
| Fix a problem | [Troubleshooting and FAQ](troubleshooting.md) |

!!! note "Status"
    Kindevai is under active development. The source and the full README are on
    [GitHub](https://github.com/tr1gl1de/kindevai); this site is the operator guide. It is built from the
    `dev` branch, so the newest features may reach a release a little later.
