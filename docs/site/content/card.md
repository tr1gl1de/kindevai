# A card

Select a card's title on the [board](board.md) to open its page. The address ends with the card's key
(`/issues/PAY-5`), so you can send the link to anyone in the project.

## Describe the task

**Edit title and description** opens the form. The description is Markdown; **Preview** shows how it will look. Raw HTML
and images are not shown, only text.

![The card form: 1 title, 2 description, 3 Save](shot:card-edit)

1. **Title**: what should change, in one sentence.
2. **Description**: the details and the expected result.
3. **Save**.

Write what should change and how you will know it is done: the agent plans from this text, the latest 20 comments by
people, the files and the links.

If someone saves another text while you are editing, nothing is overwritten. The form keeps your text, shows theirs,
and you choose which one stays.

## Details

| Field | Notes |
|---|---|
| Column | Change it from the **…** menu. If the agent is working on the card, moving it to Backlog, To do or Done cancels that task; the page asks first. The Owner, project admins and the member who started the task can do this. |
| Priority, assignee, labels | A new label becomes available to the whole project. |
| Estimate | `2h`, `1d 4h`, `30m`. A day is 8 hours, a week is 5 days. |
| Start in repository | Only in a project with [several repositories](first-project.md#several): the one the agent reads when it plans. Without a choice it is the project's main repository. The plan may still change the others. |
| Why it is blocked | Shown for a card in a Blocked column, and on the board. |

## Links

A card can **block** another one, **be blocked by** it, or **relate to** it. Enter the other card's key; a bare number
is enough.

Two cards cannot wait for each other, directly or through other cards. Such a link is refused, because neither card
could ever start.

Removing a link that blocks a card is recorded in the audit log, because the agent may start on the card afterwards.

## Run the agent { #run-the-agent }

![The Agent panel with the Run with agent button](shot:card-run)

**Run with agent** starts a task for the card. The page shows the task's state as it changes and links to the task
itself, with its plan, steps and pull requests.

| The button is not available because | What to do |
|---|---|
| You are a member, and the project does not allow it | Ask the Owner to [allow it](autonomy.md#members) or to start it |
| An open card blocks this one | Finish that card, or remove the link. The Owner can choose **Run anyway**; the audit log records it |
| The agent is already working on the card | Wait, or cancel the task on its page |
| The project takes its tasks from YouTrack | Start work from YouTrack, or [switch the source](tracker.md#switch-the-source) |

After a failed task the button is **Retry with agent** and continues the same task. After a finished or cancelled one
it is **Run again** and starts a new task. The old ones stay under **Previous runs**.

## Comments, files and history

Comments by the agent have an **Agent** badge and a link to their task. You can edit and delete your own comments; the
Owner and project admins can delete any.

**Files do not stay forever.** The card keeps the file's name, its size and the reason it was removed; the file itself goes:

| When | After |
|---|---|
| The agent's task is completed or cancelled, or the card is in Done and no task is running | 1 hour |
| The agent's task failed | 7 days |
| In any case, also on the read-only board of a YouTrack project | 30 days |

Keep the originals somewhere else. Whoever runs the server can [change these times](configuration.md).

**History** lists who changed what, the agent included.

To delete the card, open the **…** menu next to its title.

## Limits { #limits }

| What | Limit for one card |
|---|---|
| Title | 200 characters |
| Description | 64 KiB of text |
| Comments | 2,000, each up to 16 KiB. The agent reads the latest 20 by people |
| Links | 200, in both directions together |
| Labels | 20 |
| Files | 10 at a time, 20 MiB each, 50 MiB together |

At a limit the page says so and nothing is lost: write on in a new card and link it. How often you may change cards is under
[Board](board.md#limits).

## Who can do what

| Action | Who |
|---|---|
| Edit, move, link, comment, attach files | Every project member, unless [the board is an archive](board.md#archive) |
| Run or stop the agent, delete the card or any comment | Owner, project admin |
| Run a blocked card | Owner |
