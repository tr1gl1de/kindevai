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
| Column | Change it from the **…** menu. If the agent is working on the card, moving it to Backlog, To do or Done cancels that task; the page asks first. |
| Priority, assignee, labels | A new label becomes available to the whole project. |
| Estimate | `2h`, `1d 4h`, `30m`. A day is 8 hours, a week is 5 days. |
| Why it is blocked | Shown for a card in a Blocked column, and on the board. |

## Links

A card can **block** another one, **be blocked by** it, or **relate to** it. Enter the other card's key; a bare number
is enough.

Two cards cannot wait for each other, directly or through other cards. Such a link is refused, because neither card
could ever start.

## Run the agent { #run-the-agent }

![The Agent panel with the Run with agent button](shot:card-run)

**Run with agent** starts a task for the card. The page shows the task's state as it changes and links to the task
itself, with its plan, steps and pull requests.

| The button is not available because | What to do |
|---|---|
| You are a project member | Ask the Owner or a project admin |
| An open card blocks this one | Finish that card, or remove the link. The Owner can choose **Run anyway**; the audit log records it |
| The agent is already working on the card | Wait, or cancel the task on its page |
| The project takes its tasks from YouTrack | Start work from YouTrack, or [switch the source](tracker.md#switch-the-source) |

After a failed task the button is **Retry with agent** and continues the same task. After a finished or cancelled one
it is **Run again** and starts a new task. The old ones stay under **Previous runs**.

## Comments, files and history

Comments by the agent have an **Agent** badge and a link to their task. You can edit and delete your own comments; the
Owner and project admins can delete any.

Files are limited to 10 per card, 20 MiB each and 50 MiB together. They are removed some time after the work is done.

**History** lists who changed what, the agent included.

## Who can do what

| Action | Who |
|---|---|
| Edit, move, link, comment, attach files | Every project member |
| Run the agent, delete the card or any comment | Owner, project admin |
| Run a blocked card | Owner |
