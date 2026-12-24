# Project chat

**Run the project by writing to it.** Each project has a chat. You say what you want in plain words, and an AI assistant
(the orchestrator) answers and can act on the project's tasks: create, pause, interrupt or reorder them.

**Who can use it:** the Owner and the project's managers. Other members do not see the chat.
**Where it is:** on a computer, the right pane next to the task or queue page. On a phone and in the Telegram Mini App, the
**Chat** button opens it full screen. It is one conversation on every device.

## Who answers { #who-answers }

The assistant is an AI program (Claude Code or Codex) that runs on one of the project's machines, on your subscription or
key. So the chat needs a machine of the project that is **online**, with such a program **signed in** and switched on. It
gets a copy of the project's main repository to read and may not change it.

While nothing can answer, your message waits and the chat says why: no machine, all machines busy, or no AI program.
After 5 minutes of waiting it says that the orchestrator could not answer, and tries again by itself a few times; then
write again.

A project has one conversation with the program, not one per message: it goes on from the previous answer on the same
machine. After a failed answer it starts afresh; the history of the chat is sent along either way. To go on from the
previous answer, the machine needs the Kindevai program v0.6.5 or newer.

## What the assistant may do

The assistant can only ask for these actions, nothing else:

| Action | What happens |
|---|---|
| Answer | Replies about a task or the project. |
| Pause or resume a task | Same as the buttons on the task page. |
| Reorder tasks | Moves tasks to the front of the queue. |
| Note to a task | The agent reads it at its next attempt. |
| Cancel or interrupt a task | Stops it. |
| Revise the plan of a running task | Changes the steps that have not started. |
| Create a task | Adds a new task to the project. |

It works with **your** rights: you could do the same by hand, and nothing it writes can give it more.

## When it acts alone and when it asks you

Text in task titles or in repository files can try to steer the assistant. To lower that risk, the dangerous actions run at
once only when **your own message** asks for them (a safeguard, not a guarantee, see [Limits](#limits)):

- **Cancel, interrupt, revise a plan:** at once only for a task your message names, by task id, YouTrack key (`KIN-12`) or
  board key. For any other task you get a card.
- **Create a task:** at once only if your message asks for something new.
- **Answer, pause, resume, reorder, note:** at once.

A **card** in the chat says what the assistant wants to do. **Confirm** runs it with your rights. **Dismiss** drops it. A card
nobody decides expires after 24 hours.

Limits keep a mistake small: at most 3 cancel/interrupt/revise and 3 create actions run alone per answer, and at most 30
automatic actions per project per hour (more are refused, and the chat says so).

If the server restarts while the assistant is working, it picks up your unanswered messages again by itself. While it
works, the chat shows a live line with its steps.

An action that was interrupted (by a restart, for example) is finished only when repeating it is safe: creating a task, a note.
It runs with the rights of the person who asked for it or confirmed it, as they are now. Any other action is marked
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

Per project the chat keeps the newest 500 messages (50 to 100000), and an action record stays while it is younger than 90 days
(1 to 3650) or while its message is still in the chat. The Owner can change this with the settings
`orchestrator.keep_messages` and `orchestrator.keep_action_days`; a value out of range falls back to the default and logs a warning. Unanswered messages and cards waiting for you are never removed
early.

## Limits

- The assistant's AI program can read the repository checkout and may repeat some of it in a reply. Replies get only line-level
  redaction of secrets.
- "Names a task" means the task id or key appears in the text of the person who wrote the message.
- *Create a task* runs without a card only for an imperative at the start of a sentence or clause ("create a task ...",
  "please add a ticket ..."; a question, a negated clause, "issue" or "file" does not count): one automatic create per
  request. An auto-created task's title and description come from your own words, taken by the server from your message,
  never from the model; if the model proposes a different title or body, or anything else, it is a card to tap
  At most one task is created without a tap per message; fenced and quoted lines are not read as requests.
