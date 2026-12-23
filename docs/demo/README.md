# Kindevai presentation kit

[Русская версия](README.ru.md)

Screenshots, a screen recording and a demo script for showing Kindevai to investors. Everything here comes from
the fake demo dataset (`make demo`): no real secrets, hostnames, customers or user data. The talk track (key
messages, EN/RU) is in the YouTrack Knowledge Base, article `KIN-A-25`, section "Presentation kit — KIN-166".

![Overview](overview-light-en.png)

## What is in the kit

Every screen is captured in light and dark, English and Russian: `<screen>-<theme>-<lang>.png`, 3200×2480 px
(2x DPR), framed in the Kindevai Brand System (Cream or Charcoal ground, the lockup, the Honey accent).

| Screen | Files | What it shows |
|---|---|---|
| Overview | `overview-*.png` | Tasks completed, PRs merged, agent hours, lead time, the capacity of your machines and what waits for you |
| Task timeline | `task-merged-*.png` | A task from its plan to two merged pull requests, with the files the agent returned |
| Machine and AI limits | `runner-limits-*.png` | A machine's Claude Code and Codex subscription limits, with their reset times |
| Waiting for you: decisions | `approvals-*.png` | Plans and merges that wait for the Owner, as the risk policy asks |
| Telegram Mini App | `miniapp-*.png` | The Overview and a task inside Telegram, in phone frames |
| Core flow (video) | `core-flow-en.webm` | ~40 s: a new task, Make a plan, an approval, the merge, the Telegram message and the Mini App it opens |

The CI artifact also carries `raw/`: the same screens without a frame (2880×1800 px, Mini App 780×1440 px), for
your own slides.

## Regenerate

```bash
make demo-capture
```

It builds the binary, starts a fresh demo seed pinned to 2026-12-01 09:00 UTC on this worktree's port (in
`data/capture`, removed afterwards) and writes the kit into `docs/demo/` in a few minutes. The browser clock stands
still and live values are pinned, so a run without UI changes reproduces the same screenshots. PNGs are reduced to
a 256-colour palette (sharp/libimagequant), about 150 KB each.

On GitHub: **Actions → Demo capture → Run workflow** runs the same target and uploads `docs/demo/` as the artifact
`presentation-kit`. Commit the refreshed PNGs and video together with the change that moved the screens.

The Telegram message in the recording is the bot's own text: `internal/alerts/domain` renders it into
`testdata/demo-capture-notice.golden.json`, and the test fails when the bot's wording changes.

## Demo script (about 10 minutes)

Start: `make demo`, open the printed `http://localhost:<port>`, sign in as `demo` / `kindevai-demo`.

1. **Overview — "what did the AI team do?"** The KPIs for 7 or 30 days: tasks completed, pull requests merged,
   agent hours, median lead time; machines online and everything that waits for your decision. Three projects share the platform.
2. **A finished task — "how does work happen?"** Tasks → State **All states** → *Save cards for returning customers*. The
   header: state **Done**, project, YouTrack issue, agent time, then the two pull requests (API and web), CI passed and
   merged. The **Steps** tab tells each step in plain words with its tests and the second agent's review. On the right:
   **Task chat**, and under it the files the agent returned; each one previews and downloads.
3. **Live run — "give it a task".** Tasks → **New task**, a title such as *Show a receipt link after payment* →
   **Create task** → **Make a plan**. The demo plans, implements, reviews, opens the pull request, passes CI and
   merges, a few seconds per phase. The finished run leaves a report in **Files**.
4. **Control — "nothing risky ships on its own".** While it runs: **Waiting for you → Decisions** → *Drop the legacy CSV exporter* →
   *Run the plan* → **Approve version 1**. The plan runs; its merge then waits for a second approval, as the project's risk
   policy (L2) asks. Approve it too and the task completes.
5. **Your machines, your subscriptions.** Machines → `build-01` → Limits and policy: the Claude Code and Codex limits the machine reports
   (5-hour and weekly windows, reset times), the projects this machine may work on (one machine serves all three),
   repository mirrors. **Terminal** leads to the machine terminal (in the demo a simulated shell; the Owner
   confirms the step first and every session is audited).
6. **Telegram.** Play the end of `core-flow-en.webm` or show `miniapp-*.png`: the bot reports the merge and its
   **Open task** button opens the task in the Mini App. The local demo has no bot: Telegram needs a public HTTPS
   address.
7. **Sign-in.** User menu → **Security** → **Add a passkey**, sign out, sign back in with the passkey.

## Feature highlights

- **Tasks become merged code.** A task, from YouTrack or typed in, is planned by an AI program, implemented step by
  step, reviewed by a second agent, checked by CI and merged into `dev` through a pull request.
- **A workspace built for the job.** Navigation on the left, the task and its steps in the middle, the task chat
  and files on the right.
- **Approvals where they matter.** A per-project risk policy decides which plans and merges wait for a person;
  approvals are one click in the web app or the Mini App.
- **Files come back.** Reports and tables the agent returns show up in the task's Files panel and in the Telegram
  chat. A one-time, expiring share link gives a file to someone without an account (needs the public HTTPS address).
- **Runs on your machines.** Machines with Linux, WSL2 or macOS connect out to the panel and run the AI programs in git
  worktrees. One machine can serve several projects; the Owner approves each machine and picks its projects.
- **Uses the AI subscriptions you have.** Claude Code and Codex limits per machine, with reset times; the machine
  flags a subscription that is nearly used up.
- **Machine terminal.** The Owner can open a terminal on a machine from the browser, after a step-up confirmation;
  sessions are audited.
- **Telegram built in.** Notifications about merges, pull requests, approvals and returned files; each button opens
  the right page in the Mini App.
- **Sign-in without passwords.** Passkeys and Telegram sign-in; the password is optional.
- **Guided setup.** Six checked steps lead from an empty panel to the first finished task: GitHub, a repository, a
  machine, the sign-in of Claude Code or Codex, and a safe sample task.
- **Self-hosted and small.** One Go process with SQLite and the web app built in, designed for a 1 vCPU / 1 GB
  server.

## Demo-day checklist

- [ ] The day before: pull `dev`, `make build`, `make test-demo-flow` passes on the demo laptop.
- [ ] An hour before: `make demo` (a fresh dataset, dated relative to now); sign in once; keep the terminal open.
- [ ] Browser at 100% zoom, window about 1440×900, light theme; notifications and other tabs closed.
- [ ] Register the passkey on the presenter's laptop beforehand if you show passkey sign-in.
- [ ] Rehearse the live run once, then restart `make demo` so the dataset is clean again.
- [ ] Offline backup on the laptop: this folder (`*.png`, `core-flow-en.webm`).
- [ ] Russian audience: user menu → Language → Русский, and the `*-ru.png` shots.
- [ ] Afterwards: stop `make demo` (Ctrl+C), `make demo-clean`.
