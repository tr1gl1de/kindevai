# Access and first setup

[Русская версия](access.ru.md) · [← README](../../README.md)

## Data directory and encryption key

On first start `serve` creates `./data` (`--data-dir` to change it) with the SQLite database in WAL mode
(`data/db/platform.db`), applies schema migrations and generates the encryption key `data/secrets/master.key`
(mode 0600; `--key-file` keeps it elsewhere). Later starts reuse them. **Keep the key safe — backups need it (see Backup, restore and moving):**
if the database exists but the key is missing or different, the Control Plane refuses to start and never generates
a replacement. Only one process can use a data directory at a time.

## First-run setup

A new installation starts in setup mode. Creating the first Owner requires a one-time **setup token**, which is
never shown in logs or over HTTP: it is written to `data/secrets/setup-token` (mode 0600; the log only prints the
path). Read it on the host (`ai-platform setup-token`, or `docker compose exec cp ai-platform setup-token`),
then enter it in the Dashboard wizard together with the Owner login, password (12+ characters) and platform name.
The token expires after an hour and is renewed automatically; after setup it is deleted and setup can never be
run again, including after a restart.

Right after the Owner is created, the **step-by-step setup** (`/setup`, Owner only) leads to the first finished task in six
steps: the Owner, the GitHub App (one click, or by hand), a repository from the App's list with a project named after it,
a machine (the `install.sh runner` command and approval), the sign-in of Claude Code or Codex there, and a
sample task. Each step is done when the real state says so, and "Not working?" lists the usual causes. The setup checks
that the integration branch exists on GitHub. If it does not, the Owner creates it with one button
(`POST /api/projects/{id}/repositories/{repo}/branch`, KIN-308) or by hand: the platform makes it through the outbox from
the head of the default branch, only once per press and only if it is not there (an existing branch is never moved,
`main`/`master` are refused), and audits the request and its outcome. The sample task adds a short overview to the
README; `POST /api/setup/sample-task` creates it with "Ask me about this task" on, so it neither starts nor merges without
the Owner, whatever the risk level or the project's autonomy. The setup is finished once any task has a pull request.
Until then the menu shows "Setup: N of 6" and the Overview a checklist; "Hide the step-by-step setup" removes both, and the setup
stays in Settings. Telegram, YouTrack and invitations are optional and linked from there.

## Signing in

After setup, sign in with the Owner login and password. Sessions are server-side: the browser keeps an HttpOnly,
SameSite=Strict cookie (Secure over HTTPS), and the session ends after 12 hours of inactivity or 7 days at most,
or on sign-out. Every API endpoint except health, setup, login, invitation acceptance and runner enrollment requires a session; cross-origin state-changing
requests are rejected, and login attempts are rate-limited per address and per account.

### Signing in and the Security page

The sign-in page offers, in this order, a passkey, Telegram (when the bot and an HTTPS `--public-url` are set up)
and login + password; ways the server cannot offer are hidden. **User menu → Security** lists your passkeys (add,
rename, remove), links or unlinks Telegram, and changes, sets or removes your password. A password is optional:
you can remove it once a passkey or a linked Telegram account remains (`DELETE /api/auth/password` with the
current password). Notifications moved to **User menu → Notifications**.

### Lost access to the Owner account

Whoever can run commands on the host (or in the container) is trusted to recover the Owner. Run, while the
Control Plane keeps running:

```bash
ai-platform recover-owner --data-dir ./data --public-url https://kindevai.example.com
# Docker: docker compose exec cp ai-platform recover-owner --public-url https://kindevai.example.com
```

It prints a one-time link `<origin>/recover#token=…` and nothing else secret. The link works once, for 15 minutes;
running the command again cancels the previous link. Opening it lets you set a new Owner password and signs you
in; every other session of the Owner ends and step-up confirmations are cancelled. The page lists the Owner's
passkeys and linked Telegram account: recovery revokes the passkeys and unlinks Telegram unless you choose to keep
them, since whoever took over the account may have added their own. Telegram messages still queued for an unlinked
chat are dropped. The recovery is recorded in the
audit log (`auth.owner_recovered`) and raises a critical alert, sent over Telegram to the Owners who still have it
linked after the recovery — if you did not do it, treat the host as compromised. With several
Owners, add `--login <owner>`.

Instead of a new password you can add a new passkey on the recovery page; any current password is then removed in
the same step, so a leaked password never survives recovery. Passkey-only sign-in is opt-in: **Security → Use
passkeys only** removes the password once the account has at least two passkeys, and the server refuses removing
a passkey that would leave fewer than two. A password can be set again at any time after a step-up confirmation.

After recovery, open **Review what changed** (Settings → Audit log → *Review recent security changes*, `/audit/review`). It lists
the accounts, invitations, runner enrollment tokens, runners and artifact share links created since a time you choose
(the last 7 days by default; pick the last moment you are sure the account was yours), each with who created it and
whether it still grants access, plus other security changes (password resets, sign-in methods, roles, policies,
integrations) to check by hand. Revoke items one by one, or all at once after a step-up (`review:revoke_all`);
revoking one item asks for that item's own step-up, the same as on its own page (`user_disable`, `invitation_revoke`,
`enrollment_token_revoke` or `runner_revoke`; a share link needs none), so the review is no way around it. Every revocation goes
through the same action as on its own page and is recorded in the audit log (`audit.review_revoked` for the bulk
one). API: `GET /api/audit/review?since=<RFC 3339>`, `POST /api/audit/review/revoke`. A user can never remove their last way to sign in (password, passkey or linked
Telegram): the API answers `409 last_sign_in_method`.

**Step-up confirmation.** Dangerous and sensitive actions ask the Owner to confirm first, with a passkey, the
password or Telegram. The server enforces this (`403 step_up_required` with `scope`, `tier` and the available
`methods`), so no client can skip it. The request is checked before the prompt: a malformed or invalid request, an
unknown target or a caller without the right is refused without one, and the confirmation is kept for the next try.

Besides the actions named in their own sections, KIN-441 covers these:
- Runners: creating and revoking enrolment tokens, approving a runner, changing its projects and revoking it.
- Repositories: adding repositories to a project (one or a batch), changing one and removing one.
- Integrations: the YouTrack token and webhook secret, the GitHub App credentials, disconnecting YouTrack or GitHub, a
  new Telegram bot token.
- Accounts and members: creating, disabling and enabling an account, resetting its password, and adding, changing or
  removing a project member.
- Plans and merges: changing a project's risk policy, merging a task without CI, and approving an L2/L3 plan or merge.

These actions are *dangerous* (one confirmation allows one action), with three exceptions. L2 approvals, risk
policies and merging without CI are *sensitive*: one confirmation covers further actions of the same kind in that
session for 5 minutes. An L3 approval is dangerous and bound to that approval and plan hash, so a replanned or another
L3 plan always asks again. Rejecting a plan, and approving one at L0/L1, needs no confirmation.

KIN-452 adds the remaining security settings, asking only when a change loosens something:
- *Dangerous:* creating, changing or deleting a network profile and changing which profile applies; creating and
  revoking an invitation; linking a project to a YouTrack project, linking or unlinking a YouTrack login, showing a
  YouTrack board to all project members; clearing a machine's "critical applications" mark; switching maintenance
  mode off; unlinking Telegram from your account; turning an AI program on again for all projects (this is how an
  emergency stop is lifted).
- *Sensitive* (the autonomy family, so one confirmation also covers the risk policy and autonomy): turning an AI program
  on in a project, changing or resetting a role's CLI binding, a machine's resource policy that weakens its
  protection (a suspend or critical threshold raised or turned off), and a project's YouTrack trigger tag, automatic
  planning (when turned on) and state map.
- *Never asked:* the emergency stop (a safety brake), turning a CLI off, switching maintenance mode on, closing a
  board, turning automatic planning off, unlinking a project from YouTrack, a stricter resource policy, and capacity
  settings (the YouTrack poll interval, a runner's parallel steps).

`cmd/ai-platform/stepup_routes_test.go` lists every state-changing route as guarded or not. A new route fails the
tests until it is classified.

In the web panel (KIN-442) every such answer opens one confirmation window: a passkey first, then the password, then
Telegram, whichever the account has. After the confirmation the panel sends the original request again, once. Cancel
changes nothing and says so; it is not shown as an error.

**Passkeys, Telegram and the Telegram Mini App.** A confirmation is tied to the session that asked for it, works once
(*dangerous*) or for 5 minutes without sliding (*sensitive*), and a passkey assertion made for sign-in is never
accepted as a step-up. Passkeys do not work inside Telegram's built-in browser (the RP ID of your panel address is
refused there), so the Mini App never offers one: it confirms with Telegram first, then the password, and the sign-in
page offers **Open Kindevai in a browser**. Passkeys are added from a normal browser. The Mini App's own sign-in (its
signed launch data) is not a step-up, and removing a passkey from a Mini App session asks for one (`passkey:revoke`).

**Behind a proxy or Cloudflare.** `--public-url https://panel.example.com` is the only source of the passkey RP ID;
`Host` and `X-Forwarded-*` headers never change it. The proxy must pass the `Origin` header through untouched (and the
`Host` the browser used, or an origin listed in `--public-url`), otherwise sign-in and step-up are refused as
cross-origin. Set `--trusted-proxies` so rate limits see the real client address.

## On the phone's home screen

The Dashboard can be added to the home screen of an iPhone (Safari: Share, then **Add to Home Screen**) or an Android
phone (Chrome: menu, then **Install app** or **Add to Home screen**); it opens in its own window. This needs HTTPS. The app
needs the Control Plane. When the network goes while it is open, it says so and keeps what was loaded; a chat message waits
in its chat and goes when the network is back, unless you cancel it or things have changed there meanwhile. Decisions
(approve, merge, stop, deploy) never wait: repeat them yourself. Each browser tab is named after what is on screen.

## Projects and access

The Owner creates projects and grants memberships (`project_admin` or `member`); in the MVP only the Owner
manages memberships. Users see only projects they belong to — any other project answers `404`, exactly like a
missing one. API: `GET/POST /api/projects`, `GET /api/projects/{id}`, `GET /api/projects/{id}/members`,
`PUT/DELETE /api/projects/{id}/members/{login}`.

## MCP access

A user can connect their own coding agent to the panel with an MCP token: see [MCP access](mcp.md).
