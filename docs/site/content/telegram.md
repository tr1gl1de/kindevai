# Telegram and Mini App

Telegram is optional but makes Kindevai pleasant on the go: alerts, approvals and agent files reach you in a chat,
and the full web UI opens inside Telegram as a **Mini App**.

!!! info "HTTPS is required"
    Telegram accepts only HTTPS. Start the Control Plane with `--public-url https://…` (the Compose HTTPS profile
    does this through `KINDEV_PUBLIC_URL`).

## Set up the bot

1. In [@BotFather](https://t.me/BotFather): `/newbot`, note the token.
2. `/newapp` → the Mini App with the site address `https://ai.example.com/` (BotFather asks for a 640×360 photo; use
   `docs/brand/telegram/miniapp-photo-640x360.png`).
3. Dashboard → **Settings → Telegram** (`/settings/telegram`, Owner): the bot username, the Mini App short name and
   the bot token. The token is stored encrypted.
4. Each user links their own Telegram account: **User menu → Security** (a one-time link plus a 6-digit code).
   Which notices arrive is chosen in **User menu → Notifications**.

```mermaid
sequenceDiagram
  actor U as User
  participant W as Dashboard
  participant B as Bot
  U->>W: User menu → Security → Link Telegram
  W-->>U: one-time link + 6-digit code
  U->>B: open the link, send the code
  B->>W: account linked
  W-->>U: alerts, approvals and files now reach you in Telegram
```

## Sign in with Telegram on the website

Run `/setdomain` in BotFather → your bot → the domain of the first `--public-url` origin (e.g. `ai.example.com`).
The sign-in page then offers Telegram — only when a bot token is set and `--public-url` is HTTPS, and only for
accounts that already have Telegram linked.

## What arrives in Telegram

Each user picks the types in **User menu → Notifications** and can mute single projects:

| Type | When |
|---|---|
| A plan needs approval | Owners only: a plan or step waits for your decision. |
| New or escalated alerts | Runner, disk, CI and integration problems you can see. |
| A task finished or failed | |
| A pull request was opened | |
| Work was merged into dev | |
| A task needs your input | |
| A task or card is blocked | An AI task stopped (runner, network, CLI limit, CI, approval or agent), or a card of the [built-in board](#tracker-mini-app) waits for you. |
| The agent returned files | The bot also sends the files: one as a document, several as an album; over 50 MiB as a "Download in the app" button (never a public link). |

!!! note
    Approvals are decided in the app after signing in, never from a chat message. Approvals and critical alerts
    arrive even for muted projects.

## Cards and boards in the Mini App {#tracker-mini-app}

The built-in board works in the Mini App as on a phone: one column at a time, cards moved by touch or with
**Move to…**. One message tells you about a card's new blocker:

- someone linked it as *blocked by* a card that is not done: whoever is assigned to either card is told;
- someone put it into a *Blocked* column: its assignee is told, or its author when no person is assigned.

If that names nobody, the Owners are told. You are never told about your own change (a card
that waits only for the person who blocked it sends nothing), other moves send nothing, and a
blocker lifted within a minute is not announced. The button opens the card where something has to be done.

Links you can share in Telegram (`https://t.me/<bot>/<app>?startapp=…`) open after sign-in and show only what your
account may see:

| `startapp` | Opens |
|---|---|
| `issue_<KEY-n>` | a card, for example `issue_PAY-12` |
| `board_<project id>` | the project's board |
| `blockers_all`, `blockers_<project id>` | everything that waits, or one project's blockers |

## Brand the bot (optional)

BotFather keeps these settings; the files are in `docs/brand/telegram/`:

- `/setuserpic` → send `bot-avatar-640.png` as a photo.
- `/setname`, `/setabouttext`, `/setdescription` → the `en.*` texts from `bot-profile.json`.
- Russian texts for users with Russian Telegram are set through the Bot API; the full snippet (the token goes to
  `curl` through stdin, never to the shell history) is in the repository README, section *Telegram*.
