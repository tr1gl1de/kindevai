---
icon: kindevai/autonomy
---
# What the agent may do alone

By default the agent asks you before it starts a risky task and before it merges the result. Here you decide, for each
project, how far it goes without asking.

**Where it is:** menu **Projects** → the project's name → the tab **Autonomy**. Only the Owner can change it. Project admins can read
it, other members do not see the tab.

## See what is set

![The Autonomy tab: 1 Change, 2 Pause now](shot:project-autonomy)

The tab says in three lists what the agent does **without asking you**, when it **stops and asks**, and what it **never** does.

1. **Change** opens the choice, see the next picture.
2. **Pause now** is for emergencies: it stops automatic starts and merges at once, see [below](#pause).

!!! warning "Protect main and master on GitHub"
    Kindevai itself never writes to `main` or `master`. But the access token GitHub gives the runner covers the whole
    repository, not one branch: technically it could push there too. Only a [branch rule on GitHub](installation.md#protect-main)
    rules that out. The tab names the repositories that have no such rule to the Owner.

## Change it

![The choice: 1 how far the agent goes, 2 the Save button](shot:project-autonomy-change)

1. Choose how far the agent goes, for example **Work alone up to dev**. **What happens now** shows what your choice means.
2. Click **Save autonomy**. If the agent may now do more than before, confirm that it is you.

**You should see** "Agent autonomy saved."

| Choice | What the agent does | What you do |
|---|---|---|
| **Ask me at every step** (the default) | Writes a plan and waits | Approve the plan and the merge into `dev` |
| **Work alone up to dev** | Plans, codes and merges into `dev` | Merge into `main` |
| **Work alone and open a pull request into main** | The same, and keeps one pull request from `dev` into `main` (or `master`) open, with the list of tasks | Check that pull request and merge it |
| **My own combination** | Only the steps you tick | The rest |

Low-risk plans (L0 and L1) start and merge without asking under every choice, as [the risk levels](first-task.md#plan) say.

!!! info "The agent still has to be started"
    This setting begins to work when a plan is ready. Work itself starts as before: with **Run with agent** on a card, by a
    card moved into [the auto-run column](tracker.md#set-up-the-board), or from YouTrack.

## What always stays on

- **CI has to be green.** Failing checks are never merged.
- **A second agent has to approve** the change. When the attempts to fix it run out, the task stops and asks.
- **`main` and `master` are yours.** The platform can open a pull request there, but it cannot merge or push.
- The agent stays inside the files of the plan, the [sandbox](security.md#sandbox) and the [address check](network.md#ipv4).

??? info "A repository without any CI"
    Such a repository is normally not merged without you. The switch **Merge even if the repository has no CI** appears under
    every choice except the first one. It works only if, for 10 minutes, GitHub shows no check on the pull request, the target branch
    has no checks or workflows either, and GitHub calls the pull request ready to merge.

## One repository is different

Does the project have several repositories? Under **Repositories** click **Change** next to one of them and
choose another value, for example **Ask me at every step** for the one with payments. If a task touches several repositories, the strictest value decides.

## Stop it { #pause }

| You want to | What to do |
|---|---|
| Stop everything automatic in the project | **Pause now** on the **Autonomy** tab. Running agents finish their step, and your own approvals still work. **Resume** asks you to confirm that it is you |
| Be asked about one task only | Open the task and tick **Ask me about this task** above its tabs |
| Go back to the default | Choose **Ask me at every step** and save |

A stricter choice applies to running tasks too. If you were already asked about something, it keeps waiting for your answer.

## See what was done without you

The task's page has a list **Done without your approval**: each start, merge and pull request into `main`, with the name of the
person who allowed it and the time. The same is in **Settings → Audit log**.

!!! warning "Public repositories and YouTrack"
    Can other people write issues or change the repository? Then their text reaches the agent, and nobody looks at its work
    before `dev`. The panel names such repositories and asks **I understand, turn it on** before it saves.
