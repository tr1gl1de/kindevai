# Integrations and external calls

[Русская версия](integrations.ru.md) · [← README](../../README.md)

Calls to YouTrack, GitHub, Telegram and runners never happen inside an API request. Outgoing changes are stored
in a durable outbox in the same SQLite transaction as the change that caused them and delivered in the background
with retries (exponential backoff with jitter, then `dead` after 10 attempts); incoming webhooks are stored in an
inbox, deduplicated by delivery id and processed asynchronously. A slow or unavailable service therefore never
blocks the dashboard. The Owner sees each adapter's state (`ok`, `degraded`, `circuit_open`) and the queue sizes
at `GET /api/integrations/status`, and dead messages at `GET /api/messaging/{outbox|inbox}/dead`
(`POST …/dead/{id}/retry` queues one again). Delivered messages are deleted after 7 days, dead ones after 30.

## Credentials and integration settings

The Owner manages integrations on the **Integrations** page. The YouTrack connection (one per installation) is a
base URL and a permanent token; each project is linked to a YouTrack project by short name and has a registry of
GitHub repositories (`owner/name`, integration branch `dev` by default; `main` and `master` are protected and can
never be an integration branch). Credentials are encrypted one by one with the installation key (AES-256-GCM, the
credential's name bound as associated data) and are write-only: the API only says whether a token is set and when it
changed, and leaving the token field empty keeps the stored one. **Test connection** queues the check in the outbox;
the page shows the result when the background delivery finishes. A new address or token does not replace a working
one unseen: it is stored apart, tested the same way and taken into use only when YouTrack accepts it; a refused or
unanswered one is deleted and the page says why. Writes still queued for the old address are delivered to the new one. Every change is audited without the secret. A project's YouTrack
(the link, the trigger tag, the states, the import) is set on one tab, **Project → Tracker**. Owner
API: `GET /api/integrations`, `PUT|DELETE /api/integrations/youtrack`, `POST /api/integrations/youtrack/check`,
`GET /api/projects/{id}/integrations`, `PUT /api/projects/{id}/integrations/youtrack`,
`POST /api/projects/{id}/repositories`, `PUT|DELETE /api/projects/{id}/repositories/{repoId}`.

## YouTrack intake

Issues of a linked YouTrack project become platform tasks when they carry the project's trigger tag (`kindevai` by
default, changeable per project). **Polling is the primary channel**: every 60 s (15–3600 s, set on the Integrations
page) the Control Plane asks YouTrack for the tagged issues updated since the project's cursor, hands each one to the
durable inbox (deduplicated by issue and `updated`) and then moves the cursor; duplicate or out-of-order deliveries
are harmless, and failures back off up to 15 minutes (honouring `Retry-After`) and show up as the integration status.
The **webhook is optional**: once the Owner sets a secret, a YouTrack workflow may `POST /api/webhooks/youtrack` with
the header `X-Kindevai-Webhook-Secret` and `{"issueId":"KIN-12","updated":<ms>}`; the platform keeps only the issue
ID and re-reads the issue through the REST API, so a webhook body never decides anything. An issue runs for the
platform account the Owner linked to the YouTrack login of **whoever applied the trigger tag** (read from the issue's
tag history, not the reporter), and only if that account may start AI in the project (the Owner or a project
member) — creating or tagging an issue in YouTrack grants nothing. If the history does not show clearly who applied
the tag, no task is created either (`tag_not_allowed`); members see the reason on the project page. Members can also **run by issue ID** (no tag needed; the member is
the initiator). API: `GET|PUT /api/integrations/youtrack/intake`, `PUT|DELETE /api/integrations/youtrack/webhook`,
`POST /api/integrations/youtrack/users`, `DELETE /api/integrations/youtrack/users/{userId}`,
`PUT /api/projects/{id}/integrations/youtrack/trigger` (Owner); `GET /api/projects/{id}/youtrack`,
`POST /api/projects/{id}/youtrack/runs` (members).

## YouTrack write-back

A task of a YouTrack issue reports back to the issue, as the integration user (the connection's token): a comment
with the accepted plan (summary, risk, steps) and the link to approve it on the task page (`--public-url`), every
state change if the project maps task states to YouTrack states, and a final comment with the pull requests, the
agent time (CLI process time) and the documentation decision. By default the map is empty, so only comments are
written; the Owner or the project's admin sets it under **YouTrack states** on the project page (one field per task
state; empty keeps the issue's state) or with `PUT /api/projects/{id}/integrations/youtrack/states`
(`{"states":{"RUNNING":"In Progress","COMPLETED":"Fixed"}}`). A task's writes reach YouTrack one at a time in the order
they were made, so the final comment never lands before the state change. Every write is an outbox message keyed by the change
(its correlation id): a comment carries a `kindev-…` marker, so a retry after a lost response never posts twice, and
the platform's own writes coming back through the webhook or the poller never create new tasks. While YouTrack is
unavailable the writes are retried and the task page shows **Awaiting publication to YouTrack**; writes given up
show as not published with the reason and raise a **YouTrack write-back failed** alert in the Alert Center, which
closes when the task's next write is published. The implementer may update Knowledge Base sections — only of articles the
approved plan names in its documentation impact — or state `docsNotApplicable` with a reason (`DOCS_NOT_APPLICABLE`);
the decision is stored and shown on the task page. A section is recomputed on the article as it is right before the
write, and a concurrent edit makes it re-read and recompute (after three conflicts the write fails visibly).

## GitHub App

The platform talks to GitHub only as a **GitHub App** (fine-grained PATs are post-MVP).

**One click:** **Settings → Integrations → Connect GitHub** (Owner, with a step-up) opens GitHub's "create a GitHub App" page with
the manifest filled in, for a personal account or an organisation. GitHub sends the Owner back with a one-time code, which
the platform exchanges through the outbox; the App ID, private key and webhook secret go straight into the encrypted
vault. The way back is accepted once, within 30 minutes, only in the session that started it. Without a public HTTPS
address (`--public-url`) the App is created without a webhook, because GitHub refuses one it cannot reach: CI is then
checked once a minute. A connected App is replaced only after a confirmation. GitHub Enterprise Server uses the manual way.

**Changing a working App:** a new App ID or key does not replace a working one unseen (KIN-613). It is stored apart, tested
through the outbox and taken into use only when GitHub accepts it; a refused or unanswered one is deleted and the page says
why. If repositories in use would lose access (not installed, suspended, a permission missing), the new App waits up to 24
hours: the page names them, and it takes over by itself once nothing is lost, or when the
Owner uses it anyway. The platform tests it again every hour, and once more before it is used anyway: if more would be lost
than the Owner agreed to, it goes on waiting. An App
created in one click waits the same way. A webhook secret alone applies at once, because GitHub offers no test for it.

**By hand:** on the **Integrations** page the Owner enters the App ID, the App's private key (`.pem`) and the webhook secret (16+ characters); both credentials
go into the encrypted vault and are write-only. Minimal App permissions — grant only these:

| Repository permission | Access |
|---|---|
| Contents | read and write |
| Pull requests | read and write |
| Checks | read |
| Commit statuses | read — tells a CI that reports commit statuses only from no CI (KIN-436); an App without it still works |
| Metadata | read |
| Administration | read and write — **only** if the platform deploys GitHub Actions runners ([Operating GitHub runners](runners.md#operating-github-runners)) |

Do **not** grant Workflows: agents must not change `.github/workflows`. Administration is used only by the Control
Plane, in a separate token for runner registration and labels; agents never receive it. Adding it to an existing App
takes effect only after it is approved on each installation.
Subscribe the App to the events Push, Pull request, Check suite and Check run, set the webhook URL to
`https://<your host>/api/webhooks/github`, and install it only on the repositories the platform works in.

- **Installation tokens** are minted on demand from the App's JWT, restricted to the one repository being worked on
  and to the minimal permissions above,
  cached in memory only (at most 50 minutes and never within 5 minutes of expiry) and never stored or logged.
  A project can only obtain a token for a repository registered to that project.
- **Repository state:** after the App is configured, a repository is registered, or **Refresh** is pressed, the
  platform reads (in the background, via the outbox) whether the App is installed, the default branch and whether
  `main`/`master` are protected by a ruleset or branch protection. Unprotected `main`/`master` show a warning — add a
  ruleset that only you can bypass (GitHub has none for a private repository on a Free plan, and the warning says so).
- **main/master guard:** independently of GitHub settings, every GitHub request passes a guard in code: only the
  platform's known writes are allowed (default deny — no GraphQL, settings or branch protection changes), and a write
  is refused when it targets `main` or `master` (ref update, pull request base, merge, file commit, including commits
  without an explicit branch). Only the Owner, by hand, promotes to `main`/`master`.
- **Webhooks** (`POST /api/webhooks/github`, no session) are verified with `X-Hub-Signature-256` (HMAC-SHA256,
  constant-time compare) before anything else — unsigned or forged deliveries get 401 —, scoped to registered
  repositories of the right installation (others are acknowledged and dropped), reduced to a small event and stored in
  the durable inbox, deduplicated by `X-GitHub-Delivery`. Bodies are limited to 5 MB, at most 4 are read at once.
- The GitHub API URL is `--github-api-url` / `KINDEV_GITHUB_API_URL` (default `https://api.github.com`; GitHub
  Enterprise Server: `https://<host>/api/v3`).

Owner API: `PUT|DELETE /api/integrations/github`, `POST /api/integrations/github/check`,
`GET|POST|DELETE /api/integrations/github/manifest`, `POST /api/integrations/github/manifest/return`,
`POST /api/projects/{id}/repositories/{repoId}/sync`.

## Telegram Bot API: update mode and proxy

The bot reaches the Bot API with outbound connections only: it sends messages, documents and decision buttons, and
reads button presses (`callback_query`) with the `getUpdates` long poll. There is no webhook mode, and messages and
commands sent to the bot are not read. The Owner sets the connection in **Settings → Telegram → Connection to
Telegram**; a saved change applies to the next call, without a restart.

- **Update mode.** `on_demand` (default): the poller calls `getUpdates` only while a confirmation or a decision waits
  for a press. `always`: it polls all the time. In both modes one `getUpdates` runs at a time, because Telegram
  answers 409 to a second reader. A failed poll, a 409 included, is repeated after 5 s.
- **Proxy.** `http://`, `https://` or `socks5://` with a host and a port (1–65535); a path, a query or credentials
  inside the address are refused. The login and password are optional and separate fields. With a proxy every Bot
  API call goes through it: `getUpdates`, `sendMessage`, `sendDocument`, `editMessageText`, `answerCallbackQuery` and
  `getMe`. Without one the calls go directly, as before. The proxy belongs to this client only: GitHub, YouTrack and
  the runners are not affected. SOCKS5 uses `golang.org/x/net/proxy`.
- **Change at runtime.** The poller, the sender and the connection check take their HTTP client from one provider,
  which compares the setting's generation before every call and builds a new transport when it changed. A save ends
  the open long poll. An interrupted `getUpdates` confirms nothing and the offset stays, so the next call asks from
  the same offset through the new transport: no update is lost, and the inbox drops a repeated one by its callback id.
- **Secrets.** The login and password are one entry of the encrypted vault (`telegram.proxy_credentials`) and are
  write-only: the API returns only `proxyCredentialsSet`. Empty fields keep the stored ones, `clearProxyCredentials`
  or an empty address deletes them. Errors and logs carry neither the proxy credentials nor the bot token. Only the
  Owner may change the setting, after the same step-up as for the bot token; the audit record
  `telegram.connection_updated` holds no secret.
- **Check connection.** `POST /api/telegram/connection-check` only queues an outbox message; the worker calls `getMe`
  (15 s timeout) through the saved settings and stores `ok` with the bot's username, or `failed` with a reason:
  `proxy_unreachable`, `proxy_auth_failed`, `timeout`, `conflict`, `bot_token_rejected`, `not_configured`, `network`,
  `expired`, `unknown`. `conflict` comes from the poller, since `getMe` cannot see a second reader: a 409 on
  `getUpdates` within the last 2 minutes fails the check although the bot answered. A check without a result after 2
  minutes is `expired`; while one runs, a second request returns the running one.

Owner API: `GET|PUT /api/telegram/connection` (`updateMode`, `proxyUrl`, `proxyUsername`, `proxyPassword`,
`clearProxyCredentials`), `GET|POST /api/telegram/connection-check`. What each reason means for the Owner:
[Telegram → Connection](../site/content/telegram.md#connection).
