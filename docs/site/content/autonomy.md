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
    Kindevai itself never writes to `main` or `master`. But the access token GitHub gives the machine covers the whole
    repository, not one branch: technically it could push there too. Only a [branch rule on GitHub](installation.md#protect-main)
    rules that out. The tab names the repositories that have no such rule to the Owner.

## Change it

![The choice: 1 how far the agent goes, 2 the Save button](shot:project-autonomy-change)

1. Choose how far the agent goes, **With review** or **Full**. **What happens now** shows what your choice means.
2. Click **Save autonomy**. If the agent may now do more than before, confirm that it is you.

**You should see** "Agent autonomy saved."

| Choice | What the agent does | What you do |
|---|---|---|
| **With review** (the default) | Plans, writes the code and opens the pull request into `dev` | Review it and merge into `dev`; merge `main` yourself |
| **Full** | The same, merges into `dev` itself and keeps one pull request from `dev` into `main` (or `master`) open, with the list of tasks | Check that pull request and merge it |

At neither level does a plan wait for your approval before work starts; to be asked about one task, tick **Ask me about this task** on it.

A project set up before these two levels may show **Full (no release pull request)** or **Custom**: it works as stored until you pick one of the two and save.

Work starts without asking under both levels. **With review**, every merge into `dev` waits for you. **Full** still waits
for you before merging a change that touches a category switched on in the project's **Risk policy**, or a plan the agent
itself rated as risky (L2 or L3, see [the risk levels](first-task.md#plan)).

!!! info "The agent still has to be started"
    This setting begins to work when a plan is ready. Work itself starts as before: with **Run with agent** on a card, by a
    card moved into [the auto-run column](tracker.md#set-up-the-board), or from YouTrack.

## What always stays on

- **CI has to be green.** Failing checks are never merged.
- **A second agent has to approve** the change. When the attempts to fix it run out, the task stops and asks.
- **`main` and `master` are yours.** The platform can open a pull request there, but it cannot merge or push.
- Files changed outside the plan's list are shown to you when a merge waits for your review, but do not stop the agent. The [sandbox](security.md#sandbox) and the [address check](network.md#ipv4) are optional and set up separately.

??? info "A repository without any CI"
    The switch **Require CI** appears under both levels. On, a repository without any CI check is never merged: the task waits for you. Off (the default), a merge that is already allowed goes ahead if, for 3 minutes after the push, GitHub shows no check or commit status, the target branch has no checks or workflows either, and GitHub calls the pull request ready to merge.

## Missing SDKs { #sdk }

A step can need Go or Node.js on a machine that does not have it. By default the machine then installs it by itself
and goes on, instead of waiting for you: from `go.dev` or `nodejs.org` only, with the checksum verified, without root,
into Kindevai's own folder. The system is not touched. The repository chooses only the version, within the range
Kindevai allows. Each install is told in the task's chat and written to **Settings → Audit log**.

The card **Missing SDKs** on the tab says whether this is on and who set it. Only the Owner sees it.

1. Click **Stop installing SDKs** (or **Let machines install SDKs**).
2. Read what changes and confirm.

**You should see** "Machines no longer install SDKs." The SDKs already installed stay. From then on a step that needs
Go or Node.js on a machine without it waits until you install it there.

A machine has its own switch, the flag `--sdk-install`, and a Kindevai program that runs as root installs nothing: both
win over this card. Everything else, from the list of places a machine looks in to the reasons an install can fail:
[Machines: every option](runners-reference.md#sdk).

## One repository is different

Does the project have several repositories? Under **Repositories** click **Change** next to one of them and
choose another value, for example **With review** for the one with payments. If a task touches several repositories, the strictest value decides.

## Project members { #members }

The **Autonomy** tab has a block **Project members** with two decisions. Only the Owner makes them.

| Decision | What it means |
|---|---|
| **Let members start agents** | A member creates tasks, starts the agent on them, writes to it, cancels and retries their own tasks. This spends your Claude or Codex subscription and runs code on your machines. At most 20 starts of a member in a project within a day |
| **Stop asking about members' tasks** | Their tasks follow the setting above, like yours: with **Full**, their changes can reach `dev` without a question, except what the risk policy holds; with review, every merge still waits |

Until the second is on, **every task of a member waits for you twice**: before work begins and before the merge, even when the
risk is low and the project works alone. The task and the request say who started it. Members cannot approve their own tasks.

If a task changes after you approved it, for example it is retried or planned again, the agent asks you again.

You removed somebody from the project? Work already begun goes on, but you approve every next step of their tasks.

!!! info "New and older projects"
    In a new project members can start agents at once. In a project from before this setting everything stays as it was: the
    home page asks you once whether to allow it.

## Stop it { #pause }

| You want to | What to do |
|---|---|
| Stop everything automatic in the project | **Pause now** on the **Autonomy** tab. Running agents finish their step, and your own approvals still work. **Resume** asks you to confirm that it is you |
| Be asked about one task only | Open the task and tick **Ask me about this task** above its tabs |
| Go back to the default | Choose **With review** and save |

A stricter choice applies to running tasks too. If you were already asked about something, it keeps waiting for your answer.

## See what was done without you

The task's page has a list **Done without your approval**: each start, merge and pull request into `main`, with the name of the
person who allowed it and the time. The same is in **Settings → Audit log**.

!!! warning "Public repositories and YouTrack"
    Can other people write issues or change the repository? Then their text reaches the agent, and nobody looks at its work
    before `dev`. The panel names such repositories and asks **I understand, turn it on** before it saves.
