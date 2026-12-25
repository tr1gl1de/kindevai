---
icon: kindevai/tracker
---
# Board or YouTrack

Every project takes its tasks from **one** place. You can change it later.

| | **Built-in board** | **YouTrack** |
|---|---|---|
| Choose it when | You start from zero or want fewer tools | Your team already keeps its tasks there |
| What to set up | Nothing: it is on in every new project | The connection, about 10 minutes |
| How work starts | **Run with agent** on a card | Someone puts a tag on an issue |
| Where you see progress | The card moves on the board | Comments and states in the issue |

The choice is on the **Tracker** tab of the project's page. The Owner and project admins can change it.

![The Tracker tab: 1 the built-in board is in use, 2 the button that switches to YouTrack](shot:tracker-source)

1. **Built-in board** has the mark **In use** in a new project. Nothing else to do: [open the board](board.md).
2. **Switch to YouTrack** changes the source. Connect YouTrack first, as described below.

## Connect YouTrack { #connect-youtrack }

### 1. Create a user and a token in YouTrack

1. In YouTrack create a separate user for Kindevai, for example `kindevai-bot`. Its name then shows who wrote a comment.
2. Give it access to the project: read issues and articles, write comments, change the state.
3. Sign in as this user. Open **Profile → Account Security → Tokens** and create a permanent token. Copy it: YouTrack
   shows it once.

### 2. Enter them in the panel

In the panel open **Settings → Integrations** and click **Set up** on the **YouTrack** card.

![The YouTrack form: 1 address, 2 token, 3 Save](shot:youtrack-connect)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Base URL** | Your YouTrack address | `https://yourcompany.youtrack.cloud` | The address in your browser, without what follows the name |
| 2 | **Permanent token** | The token | `perm:…` | YouTrack, the previous step |
| 3 | **Save connection** | Click it, then **Test connection** | | |

**You should see** "Connected as …" with the user's name.

| If you see | What to do |
|---|---|
| "YouTrack rejected the token…" | Create a new token and save it |
| "No YouTrack API at this address. Check the base URL." | Some servers have `/youtrack` at the end of the address: add it |
| "Kindevai could not open this address…" | The panel's server has no way to YouTrack. Check the address and the firewall |

**Changing the address or the token later.** Open the same form. It names the projects that use the connection. Kindevai tests
the new settings first and works with the old ones until YouTrack accepts them. If YouTrack refuses, the card says why and
nothing changes; enter the address and the token again. The projects stay linked by their short names, and the boards are read
again. Comments and states not yet sent go to the new address; tasks already taken are not taken again. Is the new address a
**different** YouTrack, not the same one moved? Change the projects' links first, or updates may reach other issues with the
same number.

### 3. Link the project

On the project's page open **Tracker**. Under **YouTrack project** click **Choose** (or **Change**, if one is linked already).

![The project's YouTrack form: 1 the project to choose, 2 Refresh the list, 3 Save](shot:youtrack-project)

Say first who sees the issues in the panel: **The Owner and the project's members** or **Only the Owner**. Kindevai shows what the
token's user sees in YouTrack, which may be [more than a member may see there](youtrack-issues.md#who-sees).

1. Choose the project. The list holds the projects the user from step 1 can see. One that another Kindevai project
   already uses is shown with its name and cannot be chosen: a YouTrack project feeds one Kindevai project.
2. Your project is not there? Give the user access to it in YouTrack and click **Refresh the list**.
3. Click **Save YouTrack project**.

You can also click **Enter the short name instead** and type the letters before the number in an issue: `SHOP` for
`SHOP-12`. Kindevai refuses a name that YouTrack does not have. While YouTrack does not answer, the name is saved and the
message says that it was not checked.

Kindevai leads to the same place right after you create a project, and in the step-by-step setup under **Not needed right now**.
Both are optional. There, run the sample task first: it needs the built-in board.

This also makes YouTrack the project's source, so the project must have no active tasks.

### 4. Say who is who

If you start the agent [from the board](youtrack-issues.md#run), skip this step: the task is yours. An issue with a tag runs for the
person who **put the tag on it**, and Kindevai has to know this person.

1. On **Settings → Integrations**, on the **YouTrack** card, find **Who is who** and click **Link a person**.
2. Enter **YouTrack login** and **Login in Kindevai**, then click **Link**.

### 5. Try it

Open **Board**: within a minute it shows the issues. Open one and click **Run the agent** ([how it works](youtrack-issues.md)).

Or work from YouTrack: put the tag `kindevai` on an issue there. Within a minute a task appears under **Tasks**. Open it and click **Make a plan**, or turn on **Plan new tasks from YouTrack automatically** on the project's page.

**If not:** look at **Recent issues** on the project's page. It names the reason. The most frequent one: the person who put
the tag is not linked (step 4).

## The chats and agents read it too { #agents-read }

The [chats](orchestrator.md) and the agents of tasks read the tracker by themselves, the built-in board or the linked YouTrack
project alike. Ask "what is up with DAB-85" and the answer comes from the description and the comments. A chat can also
create a task, comment and move it to a stage; agents of tasks only read. Text that only some people see in YouTrack is not
given to them, and the YouTrack token stays in the panel. What this needs: [how the assistant reads the
tracker](orchestrator.md#tools). Your own coding agent can reach it through [MCP](mcp.md).

## Switch the source { #switch-the-source }

1. Open the project → **Tracker** and choose **Switch to YouTrack** or **Switch to the built-in board**.
2. Kindevai checks that the project has **no active agent tasks**. If it has, it lists them and changes nothing:
   wait until they finish, or cancel them.
3. Read what will happen and confirm.

!!! warning "No data is transferred"
    Cards stay on the built-in board and issues stay in YouTrack; nothing is copied either way. You can switch back
    later. Open issues can be [imported](#import-open-issues-from-youtrack) afterwards, as a separate step.

| After switching to | What changes |
|---|---|
| **YouTrack** | Tagged issues become tasks. The agent no longer takes cards from the board, and the auto-run column stops working. **Board** shows the [issues of YouTrack](youtrack-issues.md); your cards become a [read-only archive](board.md#archive). |
| **Built-in board** | Tagged issues no longer start tasks, and nothing is written to YouTrack. The link is kept: issues tagged meanwhile become tasks if you switch back. |

Linking a YouTrack project ([how](#connect-youtrack)) makes YouTrack the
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

## Set up the board { #set-up-the-board }

A new board has six columns: Backlog, To do, In progress, Review, Blocked and Done.

- **Project key** — card numbers start with it (`WEB-1`). 2–10 characters: A–Z and digits, starting with a letter. It
  is fixed once the project has a card.
- **Columns** — add (up to 12), rename, reorder with the arrow buttons, delete. Only an empty column can be deleted.
    - **Category** tells the agent what a column means. At least one column must have the Done category.
    - **WIP limit** only warns when a column holds more cards.
- **Start the agent from a column** — when somebody who [may start agents](autonomy.md#members) moves a card assigned to the agent into this
  column, the agent starts, unless an open card blocks it.
- **Where cards go as the agent works** — the category for each task state. The card moves to the first column of that
  category; without such a column it stays.

If someone else saves the settings while you are editing, yours are not saved over theirs: your edits stay on the
page until you load the current settings.
