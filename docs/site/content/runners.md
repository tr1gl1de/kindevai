---
icon: kindevai/machines
---
# Add a machine

A **runner** is a computer where the agents work: your laptop, a workstation or a server. It connects to the panel by
itself, so you open no ports on it. One machine is enough to start.

## Before you start

- [ ] You have [a project](first-project.md). A machine is allowed to work only for the projects you choose.
- [ ] The machine runs Linux, WSL2 or macOS.
- [ ] `git --version` prints a version there.
- [ ] Claude Code or Codex is installed there. Not yet? The panel offers to install one after step 4.
- [ ] The panel's address opens from that machine. `127.0.0.1` works only when the panel runs on the same computer. For any
      other machine [the panel needs `https://`](installation.md).

## 1. Open the dialog

1. In the menu open **Machines**.
2. Click **Add machine**.

![The Machines page: 1 the menu item, 2 the Add machine button](shot:runners-list)

## 2. Run the command on the machine

![The Add machine dialog: 1 copy the command, 2 copy the one-time token](shot:runner-add)

1. Click **Copy command**. The panel's address is already in it.
2. Paste the command into a terminal on the machine and run it.
3. The installer asks for a token. Back in the panel, click **Copy token**.
4. Paste it into the terminal and press ++enter++. The terminal shows nothing while you paste: that is on purpose.

The token works once and for 10 minutes. Is it too late? Click **Create a new token** in the same dialog.

Open **Other system or options** when one of these is true:

| Your case | What to choose |
|---|---|
| Windows | **WSL2**. Run the command in the WSL2 terminal, not in PowerShell |
| Mac | **macOS**. Run it without `sudo` |
| The machine is a server that works day and night | **System service (sudo)**. It starts together with the machine |
| You also want [GitHub Actions runners](github-runners.md) there | **Also run GitHub Actions runners** |

**You should see** the machine's name in the dialog after a few seconds.

**If not:** [The machine does not appear](troubleshooting.md#machine).

## 3. Check and approve it

![The dialog with the new machine: 1 its fingerprint, 2 the projects, 3 the Approve button](shot:runner-approve)

1. **Fingerprint**: run the fingerprint command the installer printed, for example `ai-runner fingerprint`. Compare the line
   with the one in the dialog. They must be the same from the first to the last character.
2. **Projects this machine may work on**: tick at least one.
3. Click **Approve machine**.

Are the lines different? Do not approve: another machine is trying to connect. Close the dialog and start again.

**You should see** "… is online. Confirm its public IPv4 below so that it can start work."

## 4. Confirm its IP address

The machine gets no work for agents until you say which address they may use. The dialog shows a card called **Public IPv4
for AI**.

![The card Public IPv4 for AI: 1 confirm the current address, 2 enter addresses by hand, 3 skip the check](shot:runner-ipv4)

Do you use a VPN or a proxy there? Turn it on first. Then choose one of the three:

1. Click **Confirm** next to the address. From now on agents start only from it. This is the usual choice.
2. The address changes? Open **Enter addresses** and type a short list or a range.
3. No matter which address? Tick **Skip the IPv4 check on this machine** and confirm that it is you.

Closed the dialog too early? Open **Machines** and click the machine's name: its first tab lists what is still missing, with the
same card under it. Once you have chosen, the card is on the tab **Access and details**.

**You should see** "Confirmed" or "Check skipped". [More about the check](network.md#ipv4).

## 5. Install an agent, if there is none

One of the two is enough. The dialog shows a card called **AI CLIs**. It is on the machine's page too, see
[the picture](cli-login.md#install). If it says **Not installed**:

1. Click **Install Claude Code** or **Install Codex**.
2. Click **Install** and confirm that it is you.

It takes about a minute. Would you rather install it yourself? Open **Install … yourself** in the same card and run the command
on the machine.

**You should see** "Sign-in needed" next to its name.

**If not:** the card says what went wrong. No button there? Then this machine takes only the command.
[More about installing](runners-reference.md#cli-install).

## 6. Sign the agent in

The machine is ready, but Claude Code or Codex still needs its own sign-in there:
[sign in to Claude Code and Codex](cli-login.md#claude-code).

!!! tip "The machine goes offline when you log out?"
    Run `sudo loginctl enable-linger "$(id -un)"` once on it. Linux then keeps your services running.

## Change or remove a machine

Open **Machines** and click the machine's name.

| You want to | What to do |
|---|---|
| Give it other projects | **Access and details**: tick them and click **Save projects** |
| Stop it for a while | **Access and details** → **Disable**. **Enable** brings it back |
| Remove it for good | **Access and details** → **Revoke**. Its key never works again |
| Limit how much it does at once | **Limits and policy** → **Owner's limit**: a slider from 1 to 64 steps, saved when you let go; **Use the runner's flag** goes back to the machine's own setting |

??? info "Other ways and exact details"
    Prepare a server over SSH without signing in to it, install by hand, all the flags, the network sandbox:
    [Machine details](runners-reference.md).
