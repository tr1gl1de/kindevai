---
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

You describe a change, and an AI agent (Claude Code or Codex) writes the code on your own machine.
A second agent reviews it, your tests run, and the result arrives as a pull request in the `dev` branch.
You approve the risky steps, and nothing ever goes to `main` without you.

[Start here: 10 minutes :material-rocket-launch:](quick-start.md){ .md-button .md-button--primary }
[Something isn't working :material-lifebuoy:](troubleshooting.md){ .md-button }

![The Overview page: what waits for you, running work and the state of your machines](shot:overview)

## What you need

- **A computer for the panel.** Your own Linux or WSL2 computer is enough for a trial. A small server works for a team.
- **A machine where the agents work.** It can be the same computer.
- **Claude Code or Codex** with your own subscription or API key.
- **A GitHub repository** with a `dev` branch and automatic checks (CI).

## What do you want to do?

| I want to… | Open |
|---|---|
| See it work on my computer | [Try it in 10 minutes](quick-start.md) |
| Run it on a server for my team | [Install on a server](installation.md) |
| Give the agent its first job | [First task](first-task.md) |
| Connect GitHub | [Connect GitHub](github.md) |
| Add one more machine | [Add a machine](runners.md) |
| Work through a proxy or VPN | [Proxy, VPN and IP address](network.md) |
| Install or update Claude Code or Codex on a machine | [Claude Code and Codex](cli-login.md) |
| Let the agent work without asking me | [What the agent may do alone](autonomy.md) |
| Plan the work on a board | [Board](board.md) |
| Keep using YouTrack | [Board or YouTrack](tracker.md) |
| Approve from my phone | [Telegram](telegram.md) |
| Understand why a task stands still | [Blockers and queue](blockers.md) |
| Fix a problem | [Something isn't working](troubleshooting.md) |
| Look up a flag or a limit | [All settings and flags](configuration.md) |

??? info "Five words you will meet"
    - **Panel**: the website you open in the browser. Its program is called the **Control Plane** in logs and commands.
    - **Machine**: a computer where the agents work. It runs the **Kindevai program** (`ai-runner` in commands).
    - **AI program**: Claude Code or Codex, the program that does the work.
    - **Pull request**: a proposed change on GitHub that can still be refused.
    - **CI**: the automatic checks GitHub runs on a pull request.

!!! note "This site is ahead of the latest release"
    It describes the `dev` branch: the latest release, v{{version}}, and what is not released yet. If you do not see a button
    from a picture, your version may be older: see [what differs there](v0-2-0.md), or [update](upgrading.md).
