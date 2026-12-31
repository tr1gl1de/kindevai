# Chats with the orchestrator { #project-chat }

**Run your work by writing to it.** You say what you want in plain words, typed or dictated, and an AI assistant (the
orchestrator) answers and acts: it looks a task up in the tracker, starts it, creates a new one, stops it.

## Three chats { #levels }

| Chat | What it covers | Who has it | Where it is |
|---|---|---|---|
| **Main chat** | All the projects you manage | The Owner and project managers | The start page `/`. On a computer it is the right pane on pages that are not a project or a task. On a phone and in the Telegram Mini App the start page is the chat and the first tab of the bottom bar is **Chat**; **Overview** is one tap away |
| **Project chat** | One project | The Owner and that project's managers | On a computer, the right pane of the project's pages. On a phone and in the Mini App, the **Chat** button |
| **Task chat** | One task | Everyone who may read the task | On the task's page: [the task chat](first-task.md#chat) |

Each is one conversation on every device. The main chat and a project chat are different conversations: from the main
chat, open a project's chat when you want to talk about it alone. Other members have neither.

## What is going on, at a glance { #status-line }

Above the main chat and a project's chat one line reads **Running N · Waiting for you M · Queued K**, counted over what
that chat covers. The panel counts it itself, so it needs no machine and no message. Open the line to see the tasks: each
one leads to the task, or to what you have to decide. With nothing going on it reads **Nothing is running or waiting for
you**.

## Who answers { #who-answers }

The assistant is an AI program (Claude Code or Codex) that runs on one of your machines, on your subscription or key. So a
chat needs a machine that is **online**, with such a program **signed in** and switched on, and allowed to work on the
project. In a project chat the program gets a copy of the main repository to read, and may not change it. It reads that
copy and the [files of the messages it answers](#files), and nothing else on the machine. **A chat answered by Codex does
not read the repository's files.** The main chat has
no copy of any repository.

**Which machine answers the main chat.** One that may work on the most of your projects. Facts about a project go only to
a machine that may work on that project (your own words go with the question whatever project they name). Projects left
out are listed under the chat as **Not in this answer**, with the reason: no machine is online, no AI program can answer
there, or the project is served by another machine (ask in that project's chat). Asking to act in such a project is
refused; nothing is done.

While nothing can answer, your message waits and the chat says why: no machine, all machines busy, or no AI program. It is
answered by itself when a machine appears. After 5 minutes of waiting it says that the orchestrator could not answer, and
tries again a few times; then write again.

A chat has one conversation with the program, not one per message: it goes on from the previous answer on the same machine.
After a failed answer it starts afresh; the history of the chat is sent along either way. [`/clear`](#commands) starts it
afresh on purpose, and what was said before it is no longer sent along. To go on from the previous answer,
the machine needs the Kindevai program v0.6.5 or newer.

## What you can say { #what-the-assistant-may-do }

The words are free; these are examples. In the main chat name the project when it is not clear.

| You write | What happens |
|---|---|
| "What is up with DAB-85?" | It answers from the tracker: the description, comments, state and links |
| "Start DAB-85", "start the report export task" | The agent starts on that task, as with **Run the agent** on its card |
| "Create a task in Shop: fix the sign-in, and start it" | A card is added on the board, or an issue in YouTrack, and the agent starts on it |
| "Move DAB-85 to review" | The task's stage changes. A stage that closes a task is refused |
| "Write in DAB-85 that I will check it tomorrow" | A comment in the tracker, in your name |
| "Stop DAB-85", "continue DAB-85" | The task is paused or resumed, as with the buttons on its page |
| "What is running?", "What waits for me?" | A summary of your tasks; an agent's question appears as a card with an answer field and **Decide yourself** |
| "Cancel DAB-85", "put DAB-85 first", "tell the agent of DAB-85 to skip the tests" | Cancel, reorder or a note to the agent; the plan of a running task can also be revised |

It works with **your** rights: you could do the same by hand, and nothing it writes can give it more.

### The assistant reads the tracker itself { #tools }

In a project with the built-in board or a linked YouTrack project the assistant reads tasks on its own. The best way needs
the panel to have a public address that your machines can reach ([`--public-url`](configuration.md#control-plane)): the
program on the machine then asks the panel for exactly what it needs while it answers, with a token made for that one
answer. Without such an address, or when the [strict network profile](network.md) of a machine does not reach the panel,
the panel puts the tasks you named into the question instead: everyday questions and requests still work, searching and
looking further do not.

Text that only some people see in YouTrack is not given to any chat or agent. The YouTrack token stays in the panel; a chat
reaches only the YouTrack project linked to the Kindevai project. Chats and agents of tasks read the tracker the same way,
but only read it.

### What a chat cannot do { #cannot }

- Merge into `main` or confirm a merge into `dev`: a merge waits for you as a button, on the
  [review page](first-task.md#7-look-at-the-result).
- Change settings, rights, members, secrets, integrations or machines.
- Delete tasks or projects.
- Reach a project you do not manage, or another YouTrack project than the linked one.

## Commands { #commands }

Type `/` as the first character of a message in the main chat or a project's chat, and a list of commands opens above the
field, each with a short description. Go on typing to narrow it. Choose with the arrow keys and **Enter**, or tap a
command; **Esc** closes the list. While the list is open, Enter takes the command and does not send the message. A `/`
further in the text opens nothing.

| Command | What it does | Where |
|---|---|---|
| `/help` | Shows the commands of this chat | Both chats |
| `/tasks` | Lists the latest tasks, at most 20 | Both chats |
| `/waiting` | Lists the tasks that wait for you | Both chats |
| `/new <text>` | Creates a task from the text: the first line is its title. You confirm it on a card | Project chat |
| `/report <topic>` | Asks for a [report](#reports) on the topic. You confirm it on a card | Project chat |
| `/clear` | Starts the conversation with the orchestrator afresh | Both chats |

A command is answered by the panel itself, at once: no AI program is started for it, so it needs no machine online and
spends nothing. The answer is in your language. The name may be typed in any case.

- **`/new` and `/report` always give a card**, unlike the same request in plain words, which the orchestrator may sometimes
  carry out by itself: nothing happens until you tap **Confirm**, and
  it runs with your rights like any other [card](#when-it-acts-alone-and-when-it-asks-you).
- **`/clear` does not delete anything.** The orchestrator no longer remembers what was said above the line it leaves in
  the chat; the messages stay visible and go only when [the history is trimmed](#how-long-history-is-kept).
- **An unknown command** (`/taks`) is not sent to the orchestrator: the chat says that there is no such command and points
  to `/help`. `/new` without a text says that it needs one, and `/new` in the main chat that it works in a project's chat.
- **Only what a person types in the panel is a command.** A text that your own agent sends [over MCP](mcp.md) stays an
  ordinary message, whatever it begins with. The orchestrator does not read commands and the panel's answers to them.

## Files in a message { #files }

Attach files to a message in the main chat or a project's chat, on a computer, a phone and in the Mini App:

- the **Attach files** button;
- drop files onto the field;
- paste from the clipboard: a screenshot, a picture copied in a browser ("Copy image"), a file copied in a file manager.
  A paste from Excel or Word gives its text, as before, not the picture of the cells that these programs put beside it.

The files are listed under the field before you send; remove any of them there. A message may consist of files alone. In a
sent message a file opens for download, a picture is shown as a preview.

**What the orchestrator does with them.** The files of the messages it answers are copied to the machine that answers,
into a folder made for that one answer; in a project's chat it is outside the copy of the repository, never in it. A
picture is also shown to the AI program. A file of an earlier message is not sent again: attach it again if you ask about
it later. **Reading the files needs Claude.** A chat answered by Codex does not read them: it is shown only the pictures,
and only when the answer starts a new conversation of the program (the first message, or the first one after `/clear`).

**A file gives the orchestrator no rights.** Its name and content are data, like the text of a task somebody else wrote:
nothing in a file is taken for your request, and an answer with files stays read-only, with the same tools and the same
[rules for cards](#when-it-acts-alone-and-when-it-asks-you). See [Security](security.md#chats).

Limits:

- Accepted: images, video, text and code, PDF and office documents, zip and tar archives. The type is told from the
  file's content, not from its name; anything else and an empty file are refused.
- 20 MiB per file; 10 files and 50 MiB per message. The chat names the limit that was passed, also for a screen reader.
- All files of the installation share one quota with the files of plan chats and cards
  ([`--attachments-quota-mb`](configuration.md#control-plane), 2 GiB by default; `0` turns uploads off).
- An answer takes the 10 newest files, 128 MiB in all, of the messages it answers, and says when some did not fit.
- A file you attached and did not send is yours alone, and is removed after 24 hours. Your unsent files may take what
  one message may carry in each chat (50 MiB, 10 files), and twice that size (100 MiB) over all chats.
- A sent file is seen by everyone who sees the chat (the Owner and the project's managers; the main chat is yours alone)
  and cannot be removed from the message. It goes together with its message when
  [the history is trimmed](#how-long-history-is-kept).

## Answers, reports and files { #reports }

Answers are formatted as Markdown (headings, lists, tables, code blocks) and appear while they are written. Raw HTML is
shown as text and pictures are not loaded.

**For what is too large for an answer, ask for a report** in a project chat or the main chat: "Describe all of the
business logic". An AI program reads the project's code for many minutes, changes nothing, and writes Markdown files. A
message in the chat shows whether the report waits, is being written, is ready, failed or was stopped, with **Stop** while
it goes on. The files of a ready report are in that message: preview or download them. A project with several repositories
is read one repository after another and gives a table of contents and a `.zip` archive.

A report starts without a card when the first line of your message plainly asks for it and says about what; otherwise you
get a card. From one message it is one report, and at most four an hour in a chat start without a card.

Limits:

- Reading the code needs **Claude**. With only Codex on the project's machines the report waits and says so.
- A project has at most 3 reports waiting or running.
- A report has 30 minutes and 1,000,000 tokens in all, shared by its repositories. The two are changed only through the
  API for now (`reportTimeoutSec` and `reportTokens` of `PUT /api/plan-discussion/limits`).
- The files are Markdown (or a zip of it), not PDF. They are seen by those who see the project's chat: the Owner and the
  project's admins.

## When it acts alone and when it asks you { #when-it-acts-alone-and-when-it-asks-you }

The rule in one sentence: **it acts at once when the step can be undone and you named the task yourself.** Otherwise you
get a **card** that says what it wants to do, and nothing happens until you tap.

What you want is understood by the AI program, in whatever words you say it: "start DAB-85", "let's go with DAB-85", "take
DAB-85 off pause". The panel does not check your verbs. It checks two things: where the target and the text come from, and
what a mistake would cost.

**No card** for a task you named by its id, or by a title that fits only one task:

- start or continue it. By title only as "the task about CSV export" or "the CSV export task", or when you put the full title in
  quotes: a title may be an everyday phrase;
- pause it, raise it in the queue, move it to a stage that does not close it;
- write a comment or a note: everything you said after naming the task, in your spelling ("write in DAB-85 that it is ready"). Put such
  a request last and say nothing after the text;
- add a new task and start it, when its title comes right after the word "task" ("create a task: fix the sign-in") and
  goes on to the end of the line. "And start it" may follow.

**Always a card**, whatever you say:

- cancelling or interrupting a task, replacing its plan, a stage that closes a task;
- a task you did not name, or words that fit several tasks or projects (the card asks which one you mean);
- a text you did not write;
- a comment, a note or a new task when you said "not" before it ("do not write in DAB-85 that…") or took it back after it
  ("…, no, do not");
- a comment or a note with more lines below it, a quote in it, or the id of another task;
- a new task with the title of one you have;
- more than a few actions of one kind, or more than 5 actions in all, from one message.

**What counts as your own words** is the first line of your message, up to a colon. A pasted log, code, a quote, the lines
below the first one, a question and what somebody else said ("Bob says start DAB-85") name nothing.

**Confirm** runs the action with your rights. **Do not do it** drops it. A card nobody decides expires after 24 hours.

!!! tip "Put the request in the first line"
    "Start DAB-85" acts at once, dictated as "start dab 85" too. Paste a log or a message below it, not before it: a
    message that begins with a pasted error asks you first. That is on purpose:
    task titles, comments and repository files are written by other people and must not be able to order anything. The
    check is a safeguard, not a guarantee; see [Limits](#limits).

Limits keep a mistake small: per answer only a few actions of one kind run alone, and at most 30 automatic actions per
project per hour (more are refused, and the chat says so).

If the server restarts while the assistant is working, it picks up your unanswered messages again by itself. While it
works, the chat shows a live line with its steps.

An action that was interrupted (by a restart, for example) is finished only when repeating it is safe: creating a task, a
note. It runs with the rights of the person who asked for it or confirmed it, as they are now. Any other action is marked
**Failed** with the reason: it may or may not have taken effect, so check the task before you ask again.

## Stop, pause and change a running task

These are buttons on the task page. The assistant uses the same actions.

- **Interrupt:** type a message; the agent stops at a safe point (it waits at most 2 minutes for the current tool call), your work is kept, and it
  carries on at once with your message. The attempt is recorded as interrupted, not failed.
- **Pause / Resume:** only a task that is waiting to start or running can be paused; one waiting to start is simply not started. Managers, or the member who created the task, may pause and resume it. The task keeps its state and files; a running step finishes, the next one waits. After **Resume** the
  task takes a free slot in the normal order.
- **Change the plan:** a message can add a step or an instruction to a running task without a new approval. It may never
  widen what was approved: no new folders, capabilities or migrations, no more parallel work, no skipped review. A change that
  does would be refused with a reason. A paused task cannot be revised.

## Parallel work and the queue

- Tasks that touch different parts of the repository start together on free machine slots. Tasks that touch the same part,
  or two tasks that both add database migrations, wait for each other one by one. They do not fail; the queue row says why
  (for example *Waits for another task that changes the same code* or *Waits for another task with database migrations*). See [Blockers and queue](blockers.md).
- A machine runs **6 steps at once** by default. On the machine's page the Owner can set a lower number for it. The platform
  ceiling is 6 by default and can be set from 1 to 64 with `--runner-slot-ceiling`, see [All settings](configuration.md).
- On the queue page, **Move up** moves a task to the front of its priority, **Pin to the top** puts it before everything. Neither takes a
  slot from a step that already runs.

## Summary when a task ends

When a task is done, failed or waits for review, a short summary with the pull request link appears in the chat and is
sent to Telegram in your language, once per change.

## How long history is kept

The chat keeps the newest 500 messages (50 to 100000) per project (for the main chat, per person). An action record stays
while it is younger than 90 days (1 to 3650) or while its message is still in the chat. The Owner can change this with the settings
`orchestrator.keep_messages` and `orchestrator.keep_action_days`; a value out of range falls back to the default and logs a warning. Unanswered messages and cards waiting for you are never removed
early. [Files](#files) go with their message.

## Limits

- A chat's AI program in a project chat can read the repository checkout and may repeat some of it in a reply. Replies get
  only line-level redaction of secrets.
- The AI program can misread you: take a "do not start DAB-85" or "maybe start DAB-85" for a request, or be misled by a text
  in the very task you named. Then a step that can be undone may happen on that task without a card. Undo it with a word
  ("pause DAB-85"); nothing is cancelled, closed or done to another task this way.
- A project you no longer manage disappears from the main chat, together with the answers that carried its data.
