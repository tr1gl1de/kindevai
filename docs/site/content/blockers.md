# Blockers and agent queue

**Blockers & queue** in the navigation answers two questions: what is stuck and who can help, and what the agents do now
and next. The page has two views: **Blockers** and **Agent queue**. Both update every 5 seconds while the tab is visible.

## Blockers

Each entry is one thing that holds a task:

| On the entry | Meaning |
|---|---|
| Bold line | What holds the task, for example "The plan waits for approval" |
| The line below it | What to do |
| Who acts | You, the Owner, a project admin, a teammate, the AI agent, or nobody when it continues by itself |
| Blocked | Since when |
| Holds up | How many tasks wait: this one and every card behind it |
| Button | Opens the place to act: the approval, the pull request's CI, the card or the runner |

What waits for you comes first, then your cards that wait for someone else, then the rest. Entries under **Continues by
itself** need nothing: a busy runner becomes free, a usage limit resets.

### Cards that wait for cards

When a card is blocked by another card, the entry shows the **chain** up to the card that is not waiting for anything, and
who works on it. **Start with** names that card: finishing it moves the whole chain.

### Filters

Choose **For me**, a project, what holds the task, or who acts. Sort by the longest wait or by the number of tasks held
up. The filters are part of the page address, so you can bookmark them or send the link.

The **Blockers** tile on the Overview shows the total and how many wait for you.

## Agent queue

- **Running now**: the task, its phase (planning, coding, review, publishing), the AI CLI, the runner and how long it has
  been working.
- **Up next**: waiting work in the order it will start, with the reason it waits. Planning goes first, then the higher
  priority, then the longer wait. A full day of waiting counts as one priority level, so low-priority work is not forgotten.
  Running work is never interrupted.
- **On hold**: work that is not in the queue yet, for example until a plan is approved or CI passes.

Change a card's priority to move its waiting work up or down.

Group the same list by **Runner** or **AI CLI** to see who is busy. Work that several runners can take is listed under each
of them. The Owner also finds a runner's own part under **Work** on the runner's page.

!!! note "Estimates"

    The time to start and to finish is an estimate: the usual duration of the last runs of the same phase and CLI. It is
    not a promise. With fewer than 5 earlier runs, or when nobody knows how long the wait lasts, the page says
    **No estimate**.

## Who sees what

You see the blockers and the queue of your projects; the Owner sees every project. Only the Owner sees the runners' host
names, others see a short ID.
