---
icon: kindevai/tasks
---
# First task: from an idea to the merge

You write a card, the agent does the work, and you approve the risky parts. Take something small for the first time: a
text, a button, a fix with a clear result.

## Before you start

- [ ] The project has [a repository with a test command](first-project.md).
- [ ] [A machine](runners.md) is **Online**, approved for this project and
      the agent is [signed in](cli-login.md).
- [ ] The repository has automatic checks on pull requests.

!!! tip "The very first time"
    The [step-by-step setup](quick-start.md#sample) has a safe example ready: one click, and you see the whole way on your own
    repository.

Does the project take its tasks from YouTrack? Then [start the agent on an issue](youtrack-issues.md#run) and continue with
[step 3](#plan).

## 1. Write the card

1. In the menu open **Board**.
2. Under a column, for example **Backlog**, click **Add card**.

![The board: 1 the menu item, 2 the Add card button](shot:board)

![The form: 1 title, 2 what should be done, 3 files, 4 create](shot:card-new)

1. **Title**: what should change, in one sentence.
2. **What should be done**: the goal, how to check the result, and what to leave alone. The agent plans from this text and
   works by it. Markdown works; **Preview** shows how it will look.
3. **Files**: a mockup, a log, a document. Click **Attach files**, drop them on the form or paste a screenshot. The agent reads them but
   does not put them into the repository. The form says how many fit and when they are deleted.
4. Click **Create card**, or press ++ctrl+enter++ (++cmd+enter++ on a Mac) anywhere in the form.

Nothing starts yet. If you close the form or the connection breaks, your text and files stay on this device for a day; signing
out deletes them.

| A weak description | A good one |
|---|---|
| "Improve the payment page" | "After a successful payment the page shows a **Download receipt** link. The link opens the PDF. A failed payment shows no link." |

## 2. Start the agent

![The Agent panel of a card with the Run with agent button](shot:card-run)

1. On the card's page click **Run with agent** and confirm.

**You should see** the state of the agent's task in the same place. **Open agent task** shows every step.

**If the button is missing:** [A card](card.md#run-the-agent) lists the reasons.

## 3. Wait for the plan { #plan }

The agent reads the card and the repository and writes a plan. This takes a few minutes. The plan gets a risk level:

| Level | What it usually is | What happens |
|---|---|---|
| **L0, L1** | Text, a small fix, tests | Work starts by itself; with **Full**, it also merges by itself |
| **L2, L3** | Database, sign-in and security, automatic checks | Work starts by itself; the merge into `dev` waits for the Owner |

## 4. Approve { #approve }

The agent starts on its own. It asks you before starting only if you set "Ask me" on the task (or a member started it without permission). With review, the merge into dev waits for you. What waits shows up under **Waiting for you → Decisions**, and in [Telegram](telegram.md) if it is connected.

![Decisions: 1 the menu item with the number of things that wait, 2 a plan that waits](shot:approvals)

1. Open **Waiting for you → Decisions**.
2. Find the task and click **Review and decide** next to **Run the plan**. Read what the agent wants to change and in which files.

The first card says what you decide: what will be done, every file the plan may change, by repository, the risk and why, and
what happens after you approve. Beside it (on a phone, below it) stand what you asked for, the plan step by step and the plan
chat. If the plan is a new version, its changes come first, and files that were not in the last one are marked **new**.

![Your decision under what it applies to: 1 approve, 2 ask for changes, 3 reject](shot:approval)

Then answer:

1. **Approve version**: the agent starts to work.
2. **Ask for changes**: write in the comment what to change. The planner answers in the plan chat and may propose a new
   version; it comes back to you for a new decision.
3. **Reject**: write in the comment why. Nothing runs. A new plan has to be requested on the task page.

The same page decides the other requests. **Merge into dev** shows the pull requests, their checks and what the second agent
said. When a step stops because it changed files its plan does not name, the page lists these files; rejecting them cancels
the task. Only the Owner decides; a project admin can read the request and write in the plan chat.

A risky task asks twice: first **Run the plan**, later **Merge into dev**. Both are under the task; the second can be decided once CI and the review have passed. Should the agent not ask in this project? The
Owner can [let it work alone](autonomy.md).

## 5. Watch or do something else

The task moves by itself:

1. The agent changes the code on your machine, in a separate folder.
2. Your tests run. If they fail, the agent fixes its work.
3. A second agent reviews the change.
4. A pull request into `dev` opens on GitHub, and your automatic checks run.
5. The change is merged into `dev`: by you (**With review**, the usual setting) or by itself (**Full**, low-risk tasks only).

The **Steps** tab of the task fills in as it goes. When a merge waits for you, the task's page shows **Pull request ready
for your review** with **Merge into dev** and **Rework**.

## 6. Talk to the agent { #chat }

A task has one chat, **Task chat**: beside the task on a computer, behind the **Task chat** button on a phone. Everything said
and done about the task is there in one list. Choose what your message is above the field; the line by the field says what
it will do. Only what fits the task's stage can be chosen.

| Mode | When | What happens |
|---|---|---|
| **Ask** | Any time | The agent answers. The code and the plan stay as they are |
| **Discuss the plan** | A plan is ready and work has not started | The agent may change the plan. A new plan needs approval |
| **Instruct** | The agent works on the task | The agent reads it at the start of its next attempt |
| **Interrupt** | An agent is changing code right now | It names the steps that will stop; confirm with **Interrupt and pass it on**. The agent goes on with your message |

While a merge waits for your decision, ask for changes with **Rework**. Only the Owner, project admins and the task's
author, if the Owner lets members start agents, can use the last three.

- **Drafts.** Words you have not sent stay on this device for a day. Text that looks like a password or a key is not stored.
- **No network.** A message shows **Waiting for the network**, with **Cancel**, and goes once when the connection returns, as long as the page stays open. After
  a reload or closing the app the words are back in the field: send them again. If
  the plan or the work changed meanwhile, it asks you first. **Interrupt**, approvals, merges and cancelling do not wait:
  do them again when you are back.

While a step runs, the chat shows **Thinking**, [live only and never stored](security.md#thinking).

## 7. Look at the result

**You should see** the state **Done** and **Merged** next to the pull request.

![A finished task: its pull requests are merged, and the steps tell in plain words what the agent did](shot:task-done)

Each step under **Steps** says what the agent did, whether the tests passed, what the second agent's review said and how
many files changed. For the lines themselves open the pull request on GitHub. The change is in `dev`, not in `main`. You
decide when to release it.

## Where a task stands { #states }

Every screen shows one of these states. The exact server state is under **About the task**.

| State | What it asks of you |
|---|---|
| **Preparing** | Nothing while the agent reads and plans. A task from **Tasks → New task** that says "Work has not started yet" waits for **Make a plan** |
| **Waiting for you** | Decide, answer a question or remove what holds the task. The page says which. "Waiting for the Owner" or another name means somebody else has to |
| **In progress** | Nothing. You may ask, instruct or interrupt. If it waits for a machine, the network or a usage limit, the reason stands beside it and it goes on by itself |
| **Done** | Nothing. The change is in `dev`; releasing it to `main` is your decision |
| **Failed** | Read why, then **Retry task** on its page (**Retry with agent** on the card). If it failed before there was a plan, click **Make a plan** |
| **Closed** | Nothing: the task was cancelled |

## If the task stops

It says why. Open **Waiting for you → Blockers**: each entry names the reason, what to do and the button that leads there.
See [Blockers and queue](blockers.md).

| You want to | What to do |
|---|---|
| Try again after a failure | **Retry task** on the task, or **Retry with agent** on the card |
| Pause or stop the work | Open the task, then **More actions** → **Pause** or **Cancel task** |
| Change something in the result | Write a comment on the card and click **Run again** |
