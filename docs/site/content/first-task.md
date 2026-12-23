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
    The [setup guide](quick-start.md#sample) has a safe example ready: one click, and you see the whole way on your own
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
chat. If the plan is a new revision, its changes come first, and files that were not in the last one are marked **new**.

![Your decision under what it applies to: 1 approve, 2 ask for changes, 3 reject](shot:approval)

Then answer:

1. **Approve revision**: the agent starts to work.
2. **Ask for changes**: write in the comment what to change. The planner answers in the plan chat and may propose a new
   revision; it comes back to you for a new decision.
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
5. Everything is green: the change is merged into `dev`.

Want to look over the agent's shoulder? The **Task chat** beside the task (on a phone, the button of that
name) shows **Thinking** while a step runs. It is shown [live only and never stored](security.md#thinking). Something to
add? Write it in the same chat and press **Instruct**: the agent reads it at the start of its next attempt. The line over
the field always says what a message will do.

**You should see** the state **Completed** and the mark **Merged** next to the pull request.

![A finished task: the pull requests are merged, and "What was done" tells each step in plain words](shot:task-done)

## 6. Look at the result

**What was done** on the task's page tells each step in plain words, with the number of changed files, the tests and
the second agent's review. Whoever wants the lines themselves opens the link **PR #…**: GitHub shows every changed line. The change is in `dev`, not in `main`. You
decide when to release it.

## If the task stops

It says why. Open **Waiting for you → Blockers**: each entry names the reason, who has to act and the button that leads there. See
[Blockers and queue](blockers.md).

| You want to | What to do |
|---|---|
| Try again after a failure | **Retry with agent** on the card |
| Stop the work | Open the task and cancel it |
| Change something in the result | Write a comment on the card and click **Run again** |
