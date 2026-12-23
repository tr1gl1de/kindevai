---
icon: kindevai/board
---
# Board

Every project has a board: its tasks as cards in columns, without an external tracker. Open it from **Board** in the
navigation (the last board you used) or with **Open board** on the project page.

![The board with its columns: 1 the menu item, 2 the Add card button](shot:board)

1. **Board** in the menu opens the last board you used.
2. **Add card** under a column creates a card there.

A task you create under **Tasks** → **New task** gets its card here too, in To do and assigned to the agent: the form is the same. In a project
with tasks from YouTrack it has no card.

## Columns

A new board has six columns: Backlog, To do, In progress, Review, Blocked and Done. The number next to a column's name
counts its cards. Done shows the newest 50. Any other column starts with 50 cards, and **Show 50 more** adds the next ones.

A column can have a **WIP limit** (work in progress). Over the limit it gets a strong outline and a warning. The limit
only warns: you can still move cards in. Columns and limits are set in [Task tracker](tracker.md#set-up-the-board).

## What a card shows

| Element | Meaning |
|---|---|
| Key, e.g. `PAY-3` | The card's permanent ID |
| Priority | Critical, High or Low; a normal priority is not shown |
| Blocked strip | What holds the card, and who can help when a person has to act |
| Labels, estimate | As set on the card |
| Blocks `PAY-4` | The unfinished cards that wait for this one |
| Agent task | The state of the agent's task, when the card has one, with the AI program and what it does now, or the card's place in the [agent queue](blockers.md) |
| Circle | The person's initials, or a spark for the agent |

Select a card's title to open [its page](card.md): description, comments, links, files and the agent.

## Moving cards

=== "Mouse or touch"

    Drag the card to its place. On a touch screen, press and hold it first.

=== "Keyboard"

    1. Go to the card's move button (six dots) and press ++space++ or ++enter++.
    2. Choose the place with the arrow keys: up and down in the column, left and right between columns.
    3. Press ++space++ or ++enter++ to drop the card, ++esc++ to cancel.

    Screen readers announce every step.

=== "Menu"

    Open the card's **…** menu: **Move to …** another column, to the top or to the bottom. On a phone this is the
    quickest way to another column, because the board shows one column at a time.

If a move is refused, for example because someone changed the card before you, the card goes back to its place and says
why until your next move. Cards that other people or agents change light up for a moment.

If the agent is working on the card, moving it to Backlog, To do or Done cancels that task. The board asks you first. The
Owner, project admins and the member who started that task can do this.

## Adding and finding cards

**Add card** at the foot of a column opens [the form of a new card](first-task.md): a title, what should be done, and files.
Only the title is required. **Open** in the message leads to the card just created.

Filter by text or key, assignee, label, priority, or **Blocked only**. The filters are part of the page address, so you
can bookmark a filtered board or send the link to a teammate. On a phone, **Filters** opens everything but the search.

The board updates itself every 5 seconds while its tab is visible.

## Who can do what

Every project member can create and move cards. People outside the project do not see its board.

## A read-only board { #archive }

If the project takes its tasks from YouTrack, **Board** shows [the issues of YouTrack](youtrack-issues.md). The cards of the built-in
board stay as an **archive** behind **Cards of the former built-in board**: the page says **This board is read-only**, and nobody can
change them. [Switch the source](tracker.md#switch-the-source) to work on them again.

## Limits { #limits }

| What | Limit |
|---|---|
| Cards in a project | 10,000 |
| Columns | 12 |
| Labels | 200 in a project, 20 on a card |
| New cards | About 60 a minute for one person. The board then says "Too many new cards in a minute" |
| Changes of any kind: moves, edits, comments, links | About 120 a minute for one person |

The limits of a single card are on [its own page](card.md#limits).
