---
icon: kindevai/telegram
---
# Telegram

Connect a bot, and Kindevai writes to you when a plan waits, a task is done or something breaks. You can also open the whole
panel inside Telegram and approve from your phone. It is optional and takes about 10 minutes.

## Before you start

- [ ] The panel has an address with `https://`. Telegram opens nothing else. On `127.0.0.1` this page does not work:
      [install on a server](installation.md) first.

## 1. Create the bot

In Telegram open a chat with [@BotFather](https://t.me/BotFather), the official bot that makes bots.

![Sketch of the chat with BotFather: the newbot command, the two names and the token](scheme:botfather)

1. Send `/newbot`.
2. Send a name people will see, for example `Acme Kindevai`.
3. Send a username that ends with `bot`, for example `acme_kindevai_bot`.
4. BotFather answers with a **token** like `123456789:AA…`. Copy it. Whoever has it controls the bot.

## 2. Create the Mini App

The Mini App is the panel inside Telegram. In the same chat:

1. Send `/newapp` and choose your bot.
2. Send a title and a short description.
3. Send a photo, 640×360. You can take
   [ours](https://github.com/tr1gl1de/kindevai/blob/dev/docs/brand/telegram/miniapp-photo-640x360.png). Skip the GIF with
   `/empty`.
4. Send the panel's address: `https://ai.example.com/`.
5. Send a short name, for example `panel`. Remember it.

## 3. Enter them in the panel

In the menu open **Settings → Telegram**.

![The Telegram settings: 1 bot username, 2 short name, 3 token, 4 Save](shot:telegram-settings)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Bot username** | The bot's username without `@` | `acme_kindevai_bot` | Step 1, third message |
| 2 | **Mini App short name** | The short name | `panel` | Step 2, last message |
| 3 | **Bot token** | The token | `123456789:AA…` | BotFather's answer in step 1. Lost it? Send `/mybots` → your bot → **API Token** |
| 4 | **Save Telegram settings** | Click it | | |

**You should see** "Telegram settings saved."

## 4. Link your own account

Everyone who wants messages does this once.

1. In the top right corner open the menu with your name → **Security**.
2. In the part **Telegram** click **Link Telegram**.

![The Telegram part of the Security page with the Link Telegram button](shot:telegram-link)

Then open the link on your phone and confirm. Telegram shows a code of 6 digits. Type it into **Code from Telegram** on the
website and click **Link this account**.

**You should see** "Telegram is linked."

## 5. Choose the messages

Open the menu with your name → **Notifications**, clear what you do not need and click **Save notifications**.

![The list of messages to receive in Telegram](shot:notifications)

## If something goes wrong

| If you see | What to do |
|---|---|
| "Enter the bot username from BotFather…" | It must end with `bot`. Write it without `@` and spaces |
| "Telegram opens Mini Apps only over HTTPS…" | The panel does not know its address. Set [`KINDEV_PUBLIC_URL`](installation.md#start) and restart it |
| "The last link expired. Create a new one." | Click **Link Telegram** again |
| "This Telegram account is already linked to another user…" | Unlink it in the other account first |
| No messages arrive | Open the bot's chat and press **Start**. Check step 5 and that the project is not muted |

## Sign in to the website with Telegram

To offer a Telegram button on the sign-in page, send `/setdomain` to BotFather, choose your bot and enter the domain of the
panel, for example `ai.example.com`. The button works for accounts that are already linked (step 4).

## What arrives in Telegram

Each user picks the types in **User menu → Notifications** and can mute single projects:

| Type | When |
|---|---|
| A plan needs approval | Owners only: a plan or step waits for your decision. |
| New or escalated alerts | Machine, disk, CI and integration problems you can see. |
| A task finished or failed | |
| A pull request was opened | |
| Work was merged into dev | |
| A task needs your input | |
| A task or card is blocked | An AI task stopped (machine, network, AI program limit, CI, approval or agent), or a card of the [built-in board](#tracker-mini-app) waits for you. |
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

??? info "For administrators: links into the app and the bot's look"

    Links you can share in Telegram (`https://t.me/<bot>/<app>?startapp=…`) open after sign-in and show only what your
    account may see:

    | `startapp` | Opens |
    |---|---|
    | `issue_<KEY-n>` | a card, for example `issue_PAY-12` |
    | `board_<project id>` | the project's board |
    | `blockers_all`, `blockers_<project id>` | everything that waits, or one project's blockers |

    BotFather keeps these settings; the files are in `docs/brand/telegram/`:

    - `/setuserpic` → send `bot-avatar-640.png` as a photo.
    - `/setname`, `/setabouttext`, `/setdescription` → the `en.*` texts from `bot-profile.json`.
    - Russian texts for users with Russian Telegram are set through the Bot API; the full snippet (the token goes to
      `curl` through stdin, never to the shell history) is in [docs/brand/telegram](https://github.com/tr1gl1de/kindevai/blob/dev/docs/brand/telegram/README.md).
