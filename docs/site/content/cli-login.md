---
icon: kindevai/agent
---
# Claude Code and Codex: install and sign in

The agents use **your** subscription or API key. You sign in once on every machine, in its terminal. The panel never sees
this sign-in. One of the two programs is enough. With both, one writes the code and the other reviews it.

## Check and install { #install }

**Where it is:** menu **Machines** → the machine's name → the card **AI programs**. The dialog **Add machine** shows it too.

![The card AI programs: 1 the state of each program, 2 the Install button, 3 the command to install it by hand](shot:runner-clis)

1. Look at the mark next to the program's name:

    | The card says | What to do |
    |---|---|
    | **Ready** | Nothing: agents can use it |
    | **Sign-in needed** | [Sign in](#claude-code) on the machine. The card shows the command |
    | **Not installed** | Install it, next point |
    | **Kindevai does not see it** | It is on the machine, but the Kindevai program's service does not see its folder. [Add the folder](runners-reference.md#cli-path) or click **Install a separate copy** |
    | **Sign-in unknown** | The machine could not tell. Sign in again if tasks ask for it |
    | **No data yet** | Wait until the machine is online |

2. Click **Install Claude Code** or **Install Codex**, then **Install**, and confirm that it is you. Only the Owner can do
   this. The machine downloads the vendor's official package and checks its signature. It takes about a minute.
3. Would you rather do it yourself? Open **Install … yourself** and run the command on the machine.

**You should see** "Sign-in needed" next to the name.

**If not:** the card says what went wrong. Without a button this machine takes only the command: its Kindevai program is older, or
installing is [switched off there](runners-reference.md#cli-install).

A program installed this way does not update itself: click **Update** in the same card. One you installed yourself is
never changed.

## Claude Code

1. On any computer with a browser run:

    ```bash
    claude setup-token
    ```

    The browser opens. Confirm, and the terminal prints a token. It works for about a year.

    Installed from the panel? Then your terminal does not know the word `claude`. Copy the full command from the card
    **AI programs**: `~/.local/share/kindevai-clis/bin/claude setup-token`.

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

The card **AI programs** then says **Ready**. Below it, **Capabilities** lists every program found on the machine,
also those [outside the program's `PATH`](runners-reference.md#sdk), and says which ones the machine would install by itself.

![The Capabilities card: versions of claude, codex, git and docker on the machine](shot:runner-tools)

## A task stopped with "The AI program cannot run: usage limit or sign-in"

1. Open **Machines**, the machine and the tab **Limits and policy**. Under **Limits of AI programs** you see how much of the subscription is used and when it resets.
2. Is it a limit? Wait. The task continues by itself after the reset.
3. Did the sign-in end? Sign in again on the machine. Then open **Agents** in the panel and click the button "… is ready
   again" next to the program.
