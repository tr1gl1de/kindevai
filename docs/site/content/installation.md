# Install on a server

This guide puts the panel on a small server with its own address and a certificate. Your team and your machines can then
reach it. It takes about 20 minutes.

Only want to try it on your own computer? Read [Try it in 10 minutes](quick-start.md).

## Before you start

- [ ] **A server** with Linux. 1 processor and 1 GB of memory are enough: the agents do not work here.
- [ ] **Docker with Compose** on it. Check: `docker compose version` prints a version.
- [ ] **A domain name** that points to the server, for example `ai.example.com`. You set it at your domain provider: an
      `A` record with the server's IP address.
- [ ] **Open ports 80 and 443** in the server's firewall. The certificate needs both.

Caddy or nginx already runs on the server? Then take [another variant](installation-reference.md#variants).

## 1. Start the panel { #start }

1. Find the newest version on the [releases page](https://github.com/tr1gl1de/kindevai/releases), for example `{{version}}`.
2. Sign in to the server and set three values. Put in your own version and address:

    ```bash
    export KINDEV_IMAGE_TAG={{version}}
    export DOMAIN=ai.example.com
    export KINDEV_PUBLIC_URL=https://ai.example.com
    ```

3. Download and start it:

    ```bash
    git clone --branch v$KINDEV_IMAGE_TAG https://github.com/tr1gl1de/kindevai.git && cd kindevai
    docker compose --profile https pull
    docker compose --profile https up -d
    ```

4. Open `https://ai.example.com` in the browser.

| Value | What to enter | Example | Where to get it |
|---|---|---|---|
| `KINDEV_IMAGE_TAG` | Version without `v` | `{{version}}` | [Releases page](https://github.com/tr1gl1de/kindevai/releases) |
| `DOMAIN` | Your address without `https://` | `ai.example.com` | Your domain provider |
| `KINDEV_PUBLIC_URL` | The same address with `https://` | `https://ai.example.com` | Machines, links, the [chat's tools](orchestrator.md#tools) and [MCP](mcp.md) use exactly this address |

**You should see** the form "Set up Kindevai". The first time, the certificate can take a minute.

**If not:** [The address does not open](troubleshooting.md#https).

!!! tip "Keep the three values"
    Every later `docker compose` command needs them. Add the three `export` lines to the end of `~/.profile`.

## 2. Create the Owner account

1. On the server, print the one-time token: `docker compose exec cp ai-platform setup-token`.
2. Fill in the form. Every field is explained in [Try it in 10 minutes, step 2](quick-start.md#owner).

**You should see** the step-by-step setup.

## 3. Save the encryption key

The panel encrypts your tokens with one key file. Without the key a backup is useless. On the server:

```bash
docker compose cp cp:/data/secrets/master.key ./kindevai-master.key && chmod 600 ./kindevai-master.key
```

Copy the file to a safe place, for example a password manager. Do not keep it next to the backups.

## 4. Protect the main branch on GitHub { #protect-main }

Do this for **every repository** the agents will work in. Kindevai never writes to `main` or `master`. This rule makes
GitHub refuse it too, even if an access token leaks.

![GitHub: repository settings, Rules, Rulesets, New branch ruleset, with the values to set](scheme:github-ruleset)

In the repository on GitHub open **Settings → Rules → Rulesets → New ruleset → New branch ruleset**:

1. **Enforcement status**: choose **Active**.
2. **Bypass list**: add only yourself (or **Repository admin**). Never add the Kindevai App.
3. **Target branches**: add `main` and `master`.
4. Tick **Restrict updates**, **Restrict deletions**, **Require a pull request before merging** and **Block force pushes**.
5. Click **Create**.

**You should see** the rule marked Active. Later the repository in Kindevai shows "main/master protected on GitHub."

!!! warning "Private repository on GitHub Free"
    GitHub offers these rules for private repositories only on a paid plan (Pro, Team). On Free there is nothing to set
    up: Kindevai works as usual and still never writes to `main` or `master` itself, but nothing on GitHub stops a push
    there, whoever sends it. You can move to a paid plan, make the repository public, or accept the risk.

## 5. What comes next

1. [Connect GitHub](github.md).
2. [Create the first project](first-project.md).
3. [Add a machine](runners.md) where the agents will work. Use another computer, not this small server.
4. [Make a backup](upgrading.md#backup) and repeat it regularly.

??? info "Exact requirements and other ways to install"
    Requirements, installer options, nginx, Traefik, HAProxy and a checklist for production are in
    [Installation details](installation-reference.md).
