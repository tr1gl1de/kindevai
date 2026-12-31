---
icon: kindevai/blocked
---
# Blockers and queue

**Why does a task stand still, and what can I do?** This page answers both.

## Unblock a task in three clicks

![The Blockers page: 1 the menu item, 2 the filter For me, 3 the button that leads to the place to act](shot:blockers)

1. Open **Waiting for you → Blockers**.
2. Choose **For me**. Only what waits for you stays.
3. Read the bold line and click the button next to it, for example **Review and decide**.

Nothing under **For me**? Then somebody else has to act, or the task continues by itself.

### The most frequent reasons

| The page says | What to do |
|---|---|
| "The plan waits for approval" | [Read and approve it](first-task.md#approve) |
| "The merge waits for approval" | Look at the pull request, then approve |
| "All machines of the project are offline" | Turn the machine on. [More](troubleshooting.md#machine) |
| "No machine can do this work" | No machine is approved for the project, or it lacks the program. Check **Machines** |
| "The machine could not install an SDK" | The machine tried to install Go or Node.js for the step and failed. The line below says why and what to do; [all reasons](runners-reference.md#sdk-failed). Then restart the Kindevai program on the machine |
| "The AI program cannot run: usage limit or sign-in" | Wait for the reset or [sign in again](cli-login.md) |
| "CI failed on the pull request" | Open the pull request on GitHub and look at the red check. Fix it, then click **Resume** on the task |
| "The repository has no CI checks" | Add checks, or the Owner clicks **Merge without CI** on the task |
| "GitHub refused the merge" | Fix what GitHub says, then **Retry merge** |
| "The machine cannot reach the network" | [Test the network](network.md#test) |
| "Waits for another card" | Finish that card, or remove the link |

## What else is on the page

**Waiting for you** opens with **All**: everything you can act on, one entry per task. An alert has **Got it** right there
(it only marks that you saw it), with **Resolve** and **Dismiss** under **More actions**. The number in the menu counts these entries. The filters show one kind: **Decisions**,
**Blockers**, **Alerts**. **Blockers** also says what waits for others. **Agent queue** shows what the agents
do now and next. Blockers and the queue update every 5 seconds while the tab is visible.

## Blockers

Each entry is one thing that holds a task:

| On the entry | Meaning |
|---|---|
| Bold line | What holds the task, for example "The plan waits for approval" |
| The line below it | What to do |
| Who acts | You, the Owner, a project admin, a teammate, the agent, or nobody when it continues by itself |
| Blocked | Since when |
| Holds up | How many tasks wait: this one and every card behind it |
| Button | Opens the place to act: the approval, the pull request's CI, the card or the machine |

What waits for you comes first, then your cards that wait for someone else, then the rest. Entries under **Continues by
itself** need nothing: a busy machine becomes free, a usage limit resets.

### Cards that wait for cards

When a card is blocked by another card, the entry shows the **chain** up to the card that is not waiting for anything, and
who works on it. **Start with** names that card: finishing it moves the whole chain.

### Filters

Choose **For me**, a project, what holds the task, or who acts. Sort by the longest wait or by the number of tasks held
up. The filters are part of the page address, so you can bookmark them or send the link.
On a phone, **Filters** opens them.

The Overview lists what waits for you in **Waiting for you**; its **Blockers** link shows how many of them are yours.

## Agent queue

![The agent queue: what runs now and what starts next](shot:queues)

- **Running now**: the task, its phase (planning, coding, review, publishing), the AI program, the machine and how long it has
  been working.
- **Up next**: waiting work in the order it will start, with the reason it waits. Planning goes first, then the higher
  priority, then the longer wait. A full day of waiting counts as one priority level, so low-priority work is not forgotten.
  Running work is never interrupted.
- **Waiting**: work that is not in the queue yet, for example until a plan is approved or CI passes.

Change a card's priority to move its waiting work up or down.

Group the same list by machine, project or program to see who is busy. Work that several machines can take is listed under each
of them. The Owner also finds a machine's own part under **Work** on its page.

!!! note "Estimates"

    The time to start and to finish is an estimate: the usual duration of the last runs of the same phase and program. It is
    not a promise. With fewer than 5 earlier runs, or when nobody knows how long the wait lasts, the page says
    **No estimate**.

## Who sees what

You see the blockers and the queue of your projects; the Owner sees every project. Only the Owner sees the machines' host
names, others see a short ID.
