# Proxy, VPN and IP address

By default every machine goes to the internet directly. You need this page only in one of these cases:

- The internet works only through a **proxy**.
- The agents must always appear with **one known IP address**, for example the one of your VPN or your office.
- The agents must not reach anything except a few chosen addresses.

**Does a VPN already run on the machine itself?** Then you need no proxy: the agents use the VPN like every other program.
Leave **Proxy URL** empty, choose **Monitor** and enter the expected address. The panel then shows when the VPN is off.

!!! note "Being reworked"
    A separate check of the IPv4 address for every machine is being added (task KIN-289). It will be described here when it
    is available.

## 1. Find your IP address

On the machine run:

```bash
curl -4 https://api.ipify.org
```

With a proxy: `curl -4 -x http://proxy.example.com:3128 https://api.ipify.org`. Write the answer down: this is the address
the agents must have.

## 2. Create a profile

In the menu open **Network** and click **New profile**.

![The profile form with six numbered places](shot:network-profile)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Name** | Any name | `Office proxy` | Make it up |
| 2 | **Proxy URL** | The proxy's address. Empty: a direct connection | `http://kindevai@proxy.example.com:3128`, `socks5://10.0.0.5:1080` | Your network administrator or the VPN provider |
| 3 | **Proxy password** | Only if the proxy asks for one | | The same place. It is stored encrypted |
| 4 | **Enforcement** | How strict to be, see below | **Monitor** | |
| 5 | **Expected egress IPv4** | The address from step 1 | `203.0.113.10` | Step 1 |
| 6 | **Save profile** | Click it | | |

**Which enforcement?**

| Value | What it does | Take it when |
|---|---|---|
| **Off** | Agents get the proxy settings. Nothing is checked | You only need the proxy |
| **Monitor** | Proxy and address are checked before work, and problems are shown | A good start |
| **Strict egress** | Agents can leave only through the proxy. If a check fails, the work stops | The address must never be wrong |

**Strict egress** needs a proxy and a Linux or WSL2 machine. Set up the machine first:
[sandbox](runners-reference.md#sandbox).

??? info "The other fields"
    | Field | What it is for | Default |
    |---|---|---|
    | **DNS** | Who turns names into addresses: the machine's DNS server or the proxy | The machine's |
    | **Block the step when the proxy or the checks fail** | Stops the work in **Monitor** too | Off |
    | **Expected egress IPv6** | The same as IPv4, for IPv6 | Empty |
    | **IP check address** | The site that answers with your address | `https://api64.ipify.org` |
    | **Allowed destinations** | The only addresses the agents may open, one per line: `api.anthropic.com 443`. Empty: no limit | Empty |

    With **Strict egress** the list must contain `api.anthropic.com` for Claude Code and your GitHub and YouTrack hosts.

## 3. Switch it on

![The list of places a profile can apply to: 1 the whole installation](shot:network-assign)

1. Under **Where profiles apply** choose your profile for **Whole installation**.

Or choose it for one runner, one project or one program. The narrower choice wins for the proxy, but it can never make the
checks weaker.

**You should see** "Assignment saved; runners receive the new configuration."

## 4. Test it { #test }

![The network test: 1 the runner, 2 the test button, 3 the observed address in the result](shot:network-test)

1. **Runner**: choose a machine.
2. Click **Test the network**.
3. Compare **Observed egress IP** with the expected one.

**You should see** **Passed** and the same address twice.

| If you see | What to do |
|---|---|
| "the proxy cannot be reached" | Check the address and the port. Run the `curl -x` command from step 1 on the machine |
| "the proxy rejected the credentials" | Enter the user name in the address and the password again |
| "the egress IP is not the expected one" | The VPN is off or the address has changed. Repeat step 1 |
| "the egress IP could not be verified…" | The check saw only IPv6. Enter the expected IPv6 address too |
| "strict egress needs a proxy" | Fill in **Proxy URL** or choose **Monitor** |
| "a required endpoint is not reachable" | Add the address to **Allowed destinations** |
| "No answer (runner offline or busy)" | Check under **Runners** that the machine is **Online** |
