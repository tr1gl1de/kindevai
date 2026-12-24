---
icon: kindevai/integrations
---
# Connect GitHub

Kindevai works on GitHub through its own **GitHub App**: a robot account that you create and that belongs to you. It opens
pull requests into `dev`, watches the checks and merges. It cannot write to `main`.

Choose one way:

- **[One click](#one-click)**: about 3 minutes. GitHub fills everything in.
- **[By hand](#by-hand)**: about 10 minutes. Take it when the panel is opened inside Telegram, with GitHub Enterprise
  Server, or when your version has no **Connect GitHub** button.

## Before you start

- [ ] You can sign in to GitHub as the owner of the repositories (or as an owner of the organisation).
- [ ] The repository has a branch `dev`. No such branch? On GitHub open the repository, click the branch name, type `dev`
      and choose **Create branch**.
- [ ] The repository runs automatic checks on pull requests (**Actions** tab). Without checks nothing is merged by itself.

## One click { #one-click }

In the panel open **Settings → Integrations** and click **Connect GitHub** on the **GitHub** card.

![The connection form: 1 who owns the repositories, 2 the permission for GitHub runners, 3 the Connect GitHub button](shot:github-connect)

1. **Who owns the repositories?** Choose your account or an organisation. For an organisation type its name as in
   `github.com/<name>`.
2. **Allow GitHub runners (Administration: read and write)**: off by default. Tick it only if you want
   [GitHub Actions runners](github-runners.md) on your servers. Everything else works without it, and you can
   [add it later](#administration).
    On a server you also see **GitHub reports events at once (webhook)**. Leave it ticked if the panel opens from the
    internet.

3. Click **Connect GitHub**. Confirm that it is you, with your password or passkey.
4. GitHub opens with a filled-in page. Click **Create GitHub App**. If the name is taken, change it: any name works.

**You should see** the panel again, with "Install the App on your repositories".

![The panel after GitHub created the App: 1 Install App, 2 Check again](shot:github-install)

1. Click **Install App**. On GitHub choose **Only select repositories**, tick yours and click **Install**.
2. Return to the panel. It checks by itself. If nothing changes, click **Check again**.

**You should see** your account with the mark **Ready** and the list of repositories.

Now [add a repository to your project](first-project.md#repository).

| If you see | What to do |
|---|---|
| "The App was not created within 30 minutes. Start again." | Click **Connect GitHub** once more |
| "GitHub did not accept the one-time code" | Delete the new App on GitHub (**Settings → Developer settings → GitHub Apps**) and start again |
| "Permissions not approved" | Open the installation on GitHub and accept the new permissions |
| "This panel has no public HTTPS address…" | This is fine for a trial: the panel asks GitHub once a minute |
| "One-click connection does not work inside Telegram" | Open the panel in a normal browser |

## By hand { #by-hand }

The pictures of GitHub below are sketches. GitHub's pages look a little different, but the names are the same.

### 1. Create the App

On GitHub click your photo, then **Settings → Developer settings → GitHub Apps → New GitHub App**.
For an organisation start from the organisation's **Settings**.

![Sketch of GitHub's New GitHub App page: 1 name, 2 homepage, 3 webhook address, 4 webhook secret](scheme:github-new-app)

| | Field on GitHub | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **GitHub App name** | Any free name | `acme-kindevai` | Make it up |
| 2 | **Homepage URL** | The panel's address | `https://ai.example.com` | The address in your browser |
| 3 | **Webhook URL** | The panel's address plus `/api/webhooks/github` | `https://ai.example.com/api/webhooks/github` | |
| 4 | **Webhook secret** | 16 or more random characters | | Run `openssl rand -hex 24`. Keep it: you need it again in step 4 |

The panel runs only on your computer? Then untick **Active** under **Webhook** and leave fields 3 and 4 empty on GitHub.

### 2. Give it permissions

On the same page, lower down:

![Sketch of the permissions and events to choose on GitHub](scheme:github-permissions)

1. Open **Repository permissions** and set only what the sketch shows: **Contents** and **Pull requests** to *Read and
   write*, **Checks** to *Read-only*. **Metadata** is set by itself.
2. Only for GitHub Actions runners on your servers: **Administration** to *Read and write*.
3. Under **Subscribe to events** tick **Check run**, **Check suite**, **Pull request** and **Push**.
4. Leave **Only on this account** selected and click **Create GitHub App**.

Never give it **Workflows**: agents must not change your checks.

### 3. Copy the App ID and create a key { #key }

![Sketch of the General page: the App ID is the number you need, not the Client ID](scheme:github-app-id)

1. On the **General** page copy the **App ID**. It is a number. The **Client ID** next to it does not fit.

![Sketch of the Credentials page: 1 the Key pairs tab, 2 the New key button](scheme:github-key)

1. In the menu on the left open **Credentials**, then the **Key pairs** tab. **Client secrets** opens first; it is not what
   you need.
2. Click **New key**. Your browser downloads a file that ends with `.pem`.

In the older menu there is no **Credentials**: scroll down on **General** and click **Generate a private key**.

### 4. Enter them in the panel

In the panel open **Settings → Integrations** and click **Connect by hand** on the **GitHub** card. Connected already and
the key has changed? Click **Set up** there.

![The form in the panel: 1 App ID, 2 private key, 3 webhook secret, 4 the Save button](shot:github-manual)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **App ID** | The number | `123456` | GitHub, **General** page of the App |
| 2 | **Private key** | The whole text of the `.pem` file, with the first and the last line | `-----BEGIN RSA PRIVATE KEY-----` … | Open the downloaded file in a text editor |
| 3 | **Webhook secret** | The secret from step 1 | | Without a webhook: any 16 random characters |
| 4 | **Save GitHub App** | Click it: the connection is tested at once | | |

**You should see** "Authenticated as …" with the App's name.

**If not:** [GitHub does not connect](troubleshooting.md#github).

### 5. Install it on your repositories { #connect }

![Sketch of Install App on GitHub: 1 only select repositories, 2 Install](scheme:github-install)

1. On GitHub open **Install App** in the App's menu and click **Install** next to your account.
2. Choose **Only select repositories**, tick yours and click **Install**.

**You should see** the repositories in the panel under **Integrations**.

Now [add a repository to your project](first-project.md#repository).

## Change the key or the App later { #change }

On the **GitHub** card click **Set up** and enter the new key, or the App ID and key of another App. Kindevai tests them first
and works with the old ones until GitHub accepts the new. If GitHub refuses, the card says why and nothing changes; enter the
key again.

Another App may reach fewer repositories. Then it does not take over at once: the card names every repository that would lose
access and the reason. You have 24 hours to choose:

- **Open the App on GitHub**, install it on these repositories or accept its permissions. It takes over by itself:
  Kindevai checks when you come back to the page, and every hour.
- **Use it anyway**: Kindevai tests the App once more and switches. Agents and GitHub runners then stop in the named repositories
  until you fix the access. If the test finds that more would be lost, nothing changes and the card marks what is new.
- **Discard the new App**: everything stays as it was.

Another App has its own webhook secret: enter it with the key. A new webhook secret alone works at once, so change it on
GitHub at the same time.

## Add the permission for GitHub runners later { #administration }

GitHub Actions runners need **Administration**; everything else works without it. The page **GitHub runners** says when it is
missing and links to the right pages on GitHub. To add it to an App you already have:

1. On GitHub open the App's settings → **Permissions & events** → **Repository permissions**.
2. Set **Administration** to *Read and write* and click **Save changes**.
3. Approve the change: **Settings → Applications → Installed GitHub Apps** → your App → **Review request**. In an
   organisation: its **Settings → GitHub Apps**.

Skip step 3, and GitHub runners fail with `permission_missing`.

## For administrators

??? info "Exact permissions, tokens and GitHub Enterprise Server"
    | Permission | Access | Why |
    |---|---|---|
    | Contents | Read and write | push work branches |
    | Pull requests | Read and write | open and merge pull requests into `dev` |
    | Checks | Read | follow CI |
    | Commit statuses | Read | follow CI that reports statuses instead of checks; without it such CI is not seen |
    | Metadata | Read | mandatory |
    | Administration | Read and write — **only** for [GitHub Actions runners](github-runners.md) | runner registration and labels |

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
      `--git-base-url https://<host>` on every machine.
