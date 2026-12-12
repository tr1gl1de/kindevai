# Sign in to Claude Code and Codex

The agents use **your** subscription or API key. You sign in once on every machine, in its terminal. The panel never sees
this sign-in.

Is the program not installed yet? Install [Claude Code](https://code.claude.com/docs/en/setup) or
[Codex](https://developers.openai.com/codex/cli) on the machine first. One of them is enough. With both, one writes the
code and the other reviews it.

## Claude Code

1. On any computer with a browser run:

    ```bash
    claude setup-token
    ```

    The browser opens. Confirm, and the terminal prints a token. It works for about a year.

2. On the machine run:

    ```bash
    ai-runner cli-login claude
    ```

3. Paste the token and press ++enter++. Nothing appears while you paste.

**You should see** `Stored the Claude Code token in …`.

## Codex

=== "ChatGPT subscription"

    ```bash
    ai-runner cli-login codex -- --device-auth
    ```

    Open the link it prints and enter the code.

=== "API key"

    Create a key on the [OpenAI API keys page](https://platform.openai.com/api-keys). Then:

    ```bash
    read -rs OPENAI_API_KEY && export OPENAI_API_KEY      # paste the key, press Enter
    printenv OPENAI_API_KEY | ai-runner cli-login codex -- --with-api-key
    unset OPENAI_API_KEY
    ```

!!! warning "Prefer the API key with strict network control"
    In the [strict network mode](network.md) a ChatGPT sign-in cannot renew itself and stops working after a while.

## Is the machine a system service?

If you installed it with `sudo`, it has its own user and its own folder for sign-ins. The commands are then longer:

```bash
sudo -u kindevai-runner ai-runner cli-login claude --cli-home /var/lib/kindevai-runner-home
sudo -u kindevai-runner ai-runner cli-login codex --cli-home /var/lib/kindevai-runner-home -- --device-auth
sudo -u kindevai-runner ai-runner cli-login status --cli-home /var/lib/kindevai-runner-home
```

With an API key for Codex, end the second command with `-- --with-api-key` and put `printenv OPENAI_API_KEY |` before it. The
folder must stand **before** the two dashes `--`. Did the installer print another folder? Use that one.

## Check the result

```bash
ai-runner cli-login status
```

| It prints | What it means |
|---|---|
| `long-lived token, expires …` | Claude Code is ready |
| `logged in …` | Codex is ready |
| `interactive login …` | It works, but not for long. Run `ai-runner cli-login claude` |
| `long-lived token EXPIRED on …` | Create a new token and sign in again |
| `not logged in` | Do the steps above. For a system service check the folder after `--cli-home` |
| `(not installed)` | The program is not found. [What to do](troubleshooting.md#cli-missing) |

The panel learns about a new sign-in within about 15 seconds, without a restart. On a Mac it can take up to 5 minutes.

The panel shows what it found on the machine: **Runners** → the machine's name → **Capabilities**.

![The Capabilities card: versions of claude, codex, git and docker on the machine](shot:runner-tools)

## A task stopped with "The AI CLI cannot run: usage limit or sign-in"

1. Open **Machines → Runners** and the machine. Under **CLI limits** you see how much of the subscription is used and when it resets.
2. Is it a limit? Wait. The task continues by itself after the reset.
3. Did the sign-in end? Sign in again on the machine. Then open **Agents** in the panel and click the button "… is ready
   again" next to the program.
