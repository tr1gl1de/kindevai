---
icon: kindevai/network
---
# Proxy, VPN and IP address

By default every machine goes to the internet directly. You need this page only in one of these cases:

- The internet works only through a **proxy**.
- The agents must always appear with **one known IP address**, for example the one of your VPN or your office.
- The agents must not reach anything except a few chosen addresses.

**Does a VPN or a proxy already run on the machine itself?** Then you need no profile. If the agents must start only from that
connection, [turn the address check on](#ipv4).

## The address check of a machine { #ipv4 }

Optional and off by default: agents work without it. When you turn it on, agents on the machine start only while it goes to
the internet from an address you confirmed.

**Where it is:** menu **Machines** → the machine's name → **Access and details** → the card **Public IPv4 for AI programs**. While the
check is on and does not pass, the card is also on the machine's first tab. Only the Owner sees and changes it.

![The card Public IPv4 for AI: 1 turn the check on for the current address, 2 enter addresses by hand](shot:runner-ipv4)

| | You want to | What to do |
|---|---|---|
| 1 | Allow the address the machine has now | Turn the VPN or proxy on, then click **Turn on for …** (**Confirm …** when the check is already on) |
| 2 | Allow a changing address | **Enter addresses**: up to 8 addresses or ranges up to `/24`, for example `203.0.113.0/24` |
| — | Stop checking a machine where it is on | Tick **Skip the IPv4 check on this machine** and confirm that it is you |

| The card says | What it means |
|---|---|
| **Off** | The default. Agents start from any address |
| **Confirmed** | Agents start |
| **Agents are paused** | The address is not the confirmed one or could not be measured. Turn the VPN or proxy on, or confirm the new address |
| **Check skipped** | Agents start from any address |
| **Not checked yet** | The machine was connected before this check existed and works without it. Please choose |
| **No fresh data** | The machine has not reported its address for 15 minutes. It still checks before every start |

**What happens when the VPN drops:** agents do not start, running ones are stopped, and the work waits. It continues by
itself when the address is back, at the latest half an hour later.

!!! warning "What the check cannot do"
    The address is measured once a minute, and within seconds when the machine's own network changes. In between, a little
    traffic can leave from the wrong address, for up to about three minutes if the address cannot be measured. Only
    **Strict egress** below rules that out. GitHub Actions runners and programs you start yourself are not checked.

??? info "Proxy on the machine, IPv6"
    - Set the proxy for the agents with `HTTPS_PROXY` in the environment of the Kindevai program's service (`http://` or `https://`).
      A password in it is visible to the agents.
    - If the machine also uses IPv6, **Confirm** allows its IPv6 network too. You can turn IPv6 off instead.

## 1. Find your IP address

On the machine run:

```bash
curl -4 https://api.ipify.org
```

With a proxy: `curl -4 -x http://proxy.example.com:3128 https://api.ipify.org`. Write the answer down: this is the address
the agents must have.

## 2. Create a profile

In the menu open **Settings → Network** and click **New profile**. A window with the form opens.

![The profile form with six numbered places](shot:network-profile)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Name** | Any name | `Office proxy` | Make it up |
| 2 | **Enforcement** | How strict to be, see below | **Monitor** | |
| 3 | **Proxy URL** | The proxy's address. Empty: a direct connection | `http://kindevai@proxy.example.com:3128`, `socks5://10.0.0.5:1080` | Your network administrator or the VPN provider |
| 4 | **Proxy password** | Only if the proxy asks for one | | The same place. It is stored encrypted |
| 5 | **Expected egress IPv4** | The address from step 1 | `203.0.113.10` | Step 1 |
| 6 | **Save profile** | Click it | | |

**Which enforcement?**

| Value | What it does | Take it when |
|---|---|---|
| **Off** | Only the [address check](#ipv4) of the machine. The proxy from the profile is not used by agents | The VPN or proxy runs on the machine |
| **Monitor** | The same, and the profile is marked as watched | A good start |
| **Strict egress** | Agents can leave only through the proxy. If a check fails, the work stops | The address must never be wrong |

**Strict egress** needs a proxy and a Linux or WSL2 machine. Set up the machine first:
[sandbox](runners-reference.md#sandbox).

??? info "The other fields, under More settings"
    | Field | What it is for | Default |
    |---|---|---|
    | **Expected egress IPv6** | The same as IPv4, for IPv6 | Empty |
    | **IP check address** | The site that answers with your address | `https://api64.ipify.org` |
    | **Allowed destinations** | The only addresses the agents may open, one per line: `api.anthropic.com 443`. Empty: no limit | Empty |
    | **DNS** | Who turns names into addresses: the machine's DNS server or the proxy. With **Strict egress** always the proxy | The machine's |
    | **Block the step when the proxy or the checks fail** | With **Strict egress** always on | Off |

    **Allowed destinations**, **DNS** and **Block the step…** act only with **Strict egress**. With **Off** and
    **Monitor** they are saved, but agents do not follow them.

    With **Strict egress** the list must contain `api.anthropic.com` for Claude Code and your GitHub and YouTrack hosts.

## 3. Switch it on

![Where profiles apply: 1 the whole installation, 2 Add rule](shot:network-assign)

1. Under **Where profiles apply** click **Edit** next to **Whole installation**, choose your profile and click **Apply**.

2. Only for one machine, project or program? Click **Add rule** instead. The narrower rule chooses the proxy, but it can
   never make the checks weaker. Places without a rule are not listed: they follow the whole installation.

**You should see** "Saved; the machines receive the new settings."

## 4. Test it { #test }

![The network test: 1 the machine, 2 the test button, 3 the observed address in the result](shot:network-test)

1. **Machine**: choose one.
2. Click **Test the network**.
3. Compare **Observed egress IP** with the expected one. **Checks** at the end of the row shows what else was
   reached.

**You should see** **Passed** and the address from step 1.

| If you see | What to do |
|---|---|
| "the proxy cannot be reached" | Check the address and the port. Run the `curl -x` command from step 1 on the machine |
| "the proxy rejected the credentials" | Enter the user name in the address and the password again |
| "the egress IP is not the expected one" | The VPN is off or the address has changed. Repeat step 1 |
| "the egress IP could not be verified…" | The check saw only IPv6. Enter the expected IPv6 address too |
| "strict egress needs a proxy" | Fill in **Proxy URL** or choose **Monitor** |
| "a required endpoint is not reachable" | Add the address to **Allowed destinations** |
| "No answer (machine offline or busy)" | Check under **Machines** that the machine is **Online** |
