# Task tracker

Every project takes its tasks from **one** source:

| Source | How work starts | Where progress goes |
|---|---|---|
| **Built-in board** (default for new projects) | Run the agent from a card assigned to it, or move the card into the auto-run column | The card moves on the board; the plan and the outcome are comments on the card |
| **YouTrack** | Put the trigger tag on an issue of the linked YouTrack project | Comments and states are written back to the issue |

The source, the project key and the board are set on the **Tracker** tab of the project page
(`/projects/<id>/tracker`). The Owner and project admins change them; members see them read-only.

## Switch the source

1. Open the project → **Tracker** and choose **Switch to YouTrack** or **Switch to the built-in board**.
2. Kindevai checks that the project has **no active agent tasks**. If it has, it lists them and changes nothing:
   wait until they finish, or cancel them.
3. Read what will happen and confirm.

!!! warning "No data is transferred"
    Cards stay on the built-in board and issues stay in YouTrack; nothing is copied either way. You can switch back
    later. Open issues can be [imported](#import-open-issues-from-youtrack) afterwards, as a separate step.

| After switching to | What changes |
|---|---|
| **YouTrack** | Tagged issues become tasks. The agent no longer takes cards from the board, and the auto-run column stops working. |
| **Built-in board** | Tagged issues no longer start tasks, and nothing is written to YouTrack. The link is kept: issues tagged meanwhile become tasks if you switch back. |

Linking a YouTrack project ([Installation → Connect YouTrack](installation.md#connect-youtrack)) makes YouTrack the
project's source, so it needs a project without active tasks too. When a project is linked to YouTrack but uses the
built-in board, the **Tracker** tab says so and offers the switch.

## Import open issues from YouTrack

A project that uses the built-in board and is linked to a YouTrack project can copy its open issues. The Owner or a
project admin does it on the **Tracker** tab; YouTrack itself is only read, never changed.

1. Choose **Check open issues**. Kindevai lists them; nothing is created yet.
2. Check the column suggested for each YouTrack state and pick another one where needed. Read what is not imported.
3. Choose **Import**. You can leave the page: the import continues, also after a restart of Kindevai.

| Imported | Not imported |
|---|---|
| Title, description, state (as a column), priority, estimate | Attachments: they stay in YouTrack |
| Tags that the connected YouTrack user sees, as labels | Assignees: no accounts are matched |
| The newest 200 comments of an issue, with the author's name and the date as text | Closed issues, history, logged time |
| Links between imported issues: dependencies as “blocks”, the rest as “relates” | Issues and comments visible only to some people |
| A reference to the source issue | Later changes in YouTrack: a card is a copy |

Text that looks like a token or a password is masked. The agent never starts on its own on an imported card, whatever
its column.

**Importing again** adds only issues that are not on the board yet. Existing cards keep your changes, and a card you
deleted does not come back. If YouTrack stops answering, the import stops after several attempts and offers
**Continue the import**; an issue that YouTrack repeatedly fails to return is left out.

## Set up the board

A new board has six columns: Backlog, To do, In progress, Review, Blocked and Done.

- **Project key** — card numbers start with it (`WEB-1`). 2–10 characters: A–Z and digits, starting with a letter. It
  is fixed once the project has a card.
- **Columns** — add (up to 12), rename, reorder with the arrow buttons, delete. Only an empty column can be deleted.
    - **Category** tells the agent what a column means. At least one column must have the Done category.
    - **WIP limit** only warns when a column holds more cards.
- **Start the agent from a column** — when the Owner or a project admin moves a card assigned to the agent into this
  column, the agent starts, unless an open card blocks it.
- **Where cards go as the agent works** — the category for each task state. The card moves to the first column of that
  category; without such a column it stays.

If someone else saves the settings while you are editing, yours are not saved over theirs: your edits stay on the
page until you load the current settings.
