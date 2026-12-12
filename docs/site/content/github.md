# GitHub App

The platform talks to GitHub **only as a GitHub App** you create. It opens pull requests into `dev`, follows CI
and merges — and is technically unable to write to `main`/`master`.

## Connect in one click { #one-click }

Dashboard → **Integrations** (or the setup guide) → **Connect GitHub**:

1. Say who owns the repositories: your personal account or an organisation. Decide whether the App gets
    *Administration* (only for [GitHub Actions runners](github-runners.md)); without it everything else works.
2. Confirm it is you (passkey, password or Telegram). GitHub opens with the name, addresses, permissions and events
    filled in. Is the name taken? Change it there. Click **Create GitHub App**.
3. You come back to the dashboard. The App ID, private key and webhook secret arrive by themselves and go to the encrypted
    vault; they are never shown.
4. Click **Install App**, choose the repositories on GitHub and return: the dashboard checks again and lists them.
5. On the project's page choose a repository from the list, as in step 5 of [Install it and connect](#connect).

| Situation | What happens |
|---|---|
| No public HTTPS address (localhost, a home network) | GitHub refuses a webhook it cannot reach, so the App is created **without one**. CI is checked once a minute; alerts about CI outside the platform's own tasks do not arrive. |
| Cancelled on GitHub, or longer than 30 minutes | Nothing changes. Start again. |
| "GitHub did not accept the one-time code" | The App may exist on GitHub without being connected. Delete it there and start again, or connect it by hand. |
| "Permissions not approved" | Open the installation on GitHub and accept the new permissions. |
| An App is connected already | **Replace with a new App** asks first. The old App works until the new one is confirmed and stays on GitHub; install the new one on the same repositories. |
| GitHub Enterprise Server, Telegram Mini App | One click does not work there: use the manual way below, or a browser. |

The manual way always works and gives the same result.

## 1. Create the App by hand

1. In the account or organisation that owns the repositories: **Settings → Developer settings → GitHub Apps → New
    GitHub App**. Fill in **GitHub App name** (any free name) and **Homepage URL** (your dashboard's address).
2. Webhook: **Active**, URL `https://ai.example.com/api/webhooks/github` and a random webhook secret of 16+ characters.
    Keep the secret: you enter it again in step 4 of the next section.
3. Repository permissions: only those in the table below.
4. Subscribe to the events **Push**, **Pull request**, **Check suite** and **Check run**.
5. Leave **Only on this account** selected and click **Create GitHub App**.

**Repository permissions — grant only these:**

| Permission | Access | Why |
|---|---|---|
| Contents | Read and write | push work branches |
| Pull requests | Read and write | open and merge pull requests into `dev` |
| Checks | Read | follow CI |
| Metadata | Read | mandatory |
| Administration | Read and write — **only** for [GitHub Actions runners](github-runners.md) | runner registration and labels |

!!! danger "Never grant *Workflows*"
    Agents must not change `.github/workflows`. *Administration* is used only by the Control Plane, in a separate
    token limited to one repository; agents never receive it.

## 2. Install it and connect { #connect }

1. Create the **private key**: in the App's settings ([github.com/settings/apps](https://github.com/settings/apps) →
    **Edit**; for an organisation: its **Settings → Developer settings → GitHub Apps**) open **Credentials → Key pairs** —
    not **Client secrets**, the tab that opens first — and click **New key**. GitHub downloads a `.pem` file; a client
    secret does not work instead of it. In the older menu (and older GitHub Enterprise Server) the button is **Generate a
    private key** at the bottom of **General**.
2. Copy the **App ID** from the App's **General** page (not the Client ID).
3. Install the App (**Install App** in the App's menu) **only on the repositories** the platform works in.
4. Dashboard → **Integrations**: enter the App ID, the private key and the webhook secret, click **Save GitHub App**, then
    **Test App**: it must answer "Authenticated as …". Both secrets go to the encrypted vault and are write-only.
5. Per project: register each repository as `owner/name`:
    - integration branch `dev` (it must exist; `main`/`master` can never be an integration branch);
    - the **test command**, e.g. `make test` — the runner runs it after every implementation;
    - CI that reports **check runs** on pull requests (GitHub Actions does; legacy commit statuses are not read).
6. Press **Refresh**: the platform reads (in the background) whether the App is installed, the default branch and
   whether `main`/`master` are protected.

!!! warning "Protect `main`/`master`"
    Add the ruleset described in [Installation](installation.md#protect-main). Until you do, the repository shows a
    "main/master not protected" warning.

## Adding *Administration* later { #administration }

When you start using [GitHub Actions runners](github-runners.md) on an existing App, add **Administration: Read and
write** (the App's settings → **Permissions & events**), then approve the new permission on **each installation**:
**Settings → Applications → Installed GitHub Apps** (in an organisation: its **Settings → GitHub Apps**) → the App →
review and accept the request. Until then runner registration fails with
`permission_missing`; everything else keeps working.

## How tokens are used

```mermaid
sequenceDiagram
  participant CP as Control Plane
  participant GH as GitHub
  participant R as Runner
  CP->>GH: JWT → installation token (one repo, minimal permissions)
  Note over CP: cached in memory ≤ 50 min, never stored or logged
  CP->>R: assignment + short-lived token (only when sent)
  R->>GH: git fetch / push via credential helper (never argv, env or files)
  GH-->>CP: webhook (HMAC-SHA256 verified) → inbox
  CP->>GH: open PR → dev, merge with expected head SHA
```

- Webhooks are verified with `X-Hub-Signature-256` before anything else; unsigned or forged deliveries get 401.
  Deliveries for repositories that are not registered are dropped.
- Without reachable webhooks (a local trial) CI status still arrives through a reconciliation every minute.
- **GitHub Enterprise Server**: `--github-api-url https://<host>/api/v3` on the Control Plane and
  `--git-base-url https://<host>` on runners.
