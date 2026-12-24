# YouTrack issues in the panel

When a project takes its tasks from YouTrack, **Board** shows the issues of its YouTrack project. You see what the agent
does with each of them, and you start the agent from there. YouTrack stays the place where issues live.

You need a project that is [linked to YouTrack](tracker.md#connect-youtrack).

![The board of a YouTrack project: 1 Board or List, 2 Refresh, 3 the switch for the members](shot:youtrack-board)

1. **Board** or **List**. Both have the same search and filters, and the page address keeps them.
2. **Refresh** reads the changes now. Otherwise they come by themselves about once a minute; the line beside the button
   says how old the issues are.
3. **Hide them from the members** leaves the issues to the Owner. See [who sees them](#who-sees).

The columns are those of the project's agile board in YouTrack. If the token may not read it, they are the values of the
State field. A column shows its 200 most recently changed issues, a finished one 50; the list has all of them.

## Start the agent { #run }

1. Open an issue and click **Run the agent**.
2. Choose a repository or a tool, if you want to. Nothing has to be chosen: the project's settings apply.
3. Click **Run the agent** in the form.

![The form: 1 the repository to start in, 2 as the project is set up, 3 the button](shot:youtrack-run)

| In the form | What it means |
|---|---|
| 1. **Start in repository** | Where the agent reads first. Shown when the project has several repositories |
| 2. **As the project is set up** | Or a tool of your choice. It goes first; if it reaches its limit, the project's fallback takes over. A tool that cannot be used now says why |
| 3. **Run the agent** | Makes one task, in your name. The project's approvals and autonomy apply |

The issue's page then shows what the agent does, who has to act, the task and its pull requests. Kindevai writes its comments
to the issue in YouTrack, and changes its state if you set that up for the project.

**Who may do it:** the Owner, the project's admins, and members if the Owner [lets members start agents](autonomy.md#members), at most 20 times
a day each. A member's task waits for the Owner as described there. If members may not start agents, the button still makes the
task, the form says so beforehand, and somebody who may start agents begins the planning.

The trigger tag `kindevai` still works. One issue has one task, whether the button or the tag came first. When the task is
finished or cancelled, **Run again** starts a new one.

## Move a card { #move }

Move a card as on the [built-in board](board.md#moving-cards): the issue gets the state of the new column in YouTrack. The card
says that it waits until YouTrack has answered.

If YouTrack does not take the move, the card goes back and a note on it names the column and says why:

| The note | What it means |
|---|---|
| "…YouTrack did not allow it." | A rule in YouTrack forbids this move. YouTrack's own words are under **Technical details** |
| "…the token may not change issues in YouTrack." | The token's user has no right to change the issue |
| "…the issue is no longer in YouTrack." | The issue was deleted or moved |
| "…YouTrack did not answer." | The move could not be sent. Move the card again later |
| "…this YouTrack field does not take it." | The state field does not accept the column's value |

You can close the note on the card. Otherwise it goes away by itself after 24 hours.

Everybody in the project who sees the board may move cards. YouTrack sees the change as made by the token's user. Who moved the card is in the panel's audit log.

Title, description, comments, files and the order in a column are changed in YouTrack: **Open in YouTrack** is on every issue.

## Who sees the issues { #who-sees }

!!! warning "The panel may show more than YouTrack does"
    Kindevai shows what the **token's user** sees in YouTrack. That may be more than a member of the project may see there.

The Owner decides, in the form that links the project and on the board:

| Choice | Who sees the issues |
|---|---|
| **The Owner and the project's members** | Everybody in the Kindevai project. Offered first for a new link |
| **Only the Owner** | Nobody else. Projects that were linked before this version start like this |

Issues and comments with limited visibility in YouTrack are shown to the Owner only, whatever the choice. A linked issue of another
YouTrack project is shown to members by its number, without its title.

Want the panel to see less? Give the token's user access to fewer projects in YouTrack.

## What the panel keeps { #kept }

| | Where | How long |
|---|---|---|
| Number, title, state, priority, assignee, tags, time of the last change, whether it is resolved or has limited visibility | The panel's database, also in its backups | Until the link goes |
| Description, comments, names of files, links | Memory only | About 10 minutes after somebody opened the issue |
| The files themselves | Not read: open them in YouTrack | — |

The copy is deleted when you unlink the project, link another one, change the YouTrack address or token, disconnect YouTrack, or
switch to the built-in board. It holds the 10,000 most recently changed issues. Deleted issues disappear within six hours, or when
somebody opens them.

## If something is wrong

| The board says | What to do |
|---|---|
| "YouTrack refused the token." | Create a new token and save it under **Settings → Integrations** |
| "YouTrack has no project…" | The project was renamed or deleted, or the token's user lost access. Check the link |
| "YouTrack asked to send fewer requests." | Nothing. Reading goes on by itself at the time shown |
| "YouTrack does not answer." | Nothing at first. The last issues stay in view and reading goes on by itself |
| "Not moved to …" or "Could not send the move to …" on a card | The note says why: see [Move a card](#move) |
| "The Owner has not opened these issues yet" | Ask the Owner to show them to the members |
