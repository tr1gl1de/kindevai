---
icon: kindevai/gh-runners
---
# GitHub Actions runners

GitHub runs your automatic checks on its own computers and may charge for the minutes. With this page the checks run on
**your server** instead. It is optional: Kindevai works without it.

!!! danger "Only for private repositories"
    A check can run any command on your server. In a public repository a stranger could send one in a pull request. The
    form therefore hides public repositories.

## Before you start

- [ ] GitHub is connected, and the App has the permission **Administration**: [how to add it](github.md#administration).
- [ ] A Linux server with Docker is connected with the option **Also run GitHub Actions runners**:
      [Add a machine](runners.md). No server yet? **Machines → Add machine → Connect over SSH** prepares one for you
      ([details](runners-reference.md#ssh)).
- [ ] The repository is private.

!!! warning "The runner gets access to Docker"
    To run checks, the Kindevai program on that server uses Docker. Access to Docker is equivalent to root: whoever
    controls that program can do anything on the server. The SSH wizard also turns this on for a Kindevai program that already works
    there without it. Before it installs anything, it says so and asks for your separate permission and your sign-in
    again. Use a server where that is acceptable.

## 1. Keep something for the server's own work

Skip this when the server does nothing else. Otherwise set a budget: the most that all checks together may take.

Open **Machines** → your server → **Limits and policy** → **Edit policy, budget and schedule**.

![The CI budget: 1 processors, 2 memory](shot:server-budget)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **CPU** | Processors for all checks. `0` means no limit | `8` of 16 | The line **Machine** below the fields |
| 2 | **Memory, GB** | Memory for all checks. `0` means no limit | `32` of 64 | The same line |

Click **Save changes** at the bottom of the window: the button stays in view until you save.

**Pause under load** on the same page is on by default: while the server is busy it pauses checks one by one, giving a running one the time of **Wait on stop**,
and brings them back afterwards. There is nothing else to tune: [the values it goes by](github-runners-reference.md#governor) are listed under
**Advanced**, with a button that restores the standard ones if they were changed.

## 2. Deploy a runner

Open **GitHub runners** and click **Deploy runners**. One form opens: choose what only you can decide, the rest has safe
defaults.

![The form: 1 the machine, 2 the repository, 3 how many, 4 processors, 5 memory](shot:deploy-form)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Machine** | Where the checks run | `build-01` | [Add a machine](runners.md) if the list is empty |
| 2 | **Repository** | Whose checks. Is it missing? Click **Sync with GitHub** and wait a few seconds | your project | Only private repositories are listed |
| 3 | **Number of runners** | How many checks may run at once | `1` | Start with one, add more later |
| 4 | **CPU per runner** | Processors for each | `2` | A typical web project needs 2 |
| 5 | **Memory per runner** | Memory for each, at least 0.5 GiB | `4` | A check that stops with "out of memory" needs more |

??? info "Advanced settings"
    The line under **Advanced settings** always says what is chosen there.

    | Field | What it is for | Default |
    |---|---|---|
    | **Labels** | The names your workflow uses to find these runners | `self-hosted, kindevai` |
    | **Docker in jobs** | **Own Docker (dind)** for private repositories you trust. **No Docker** is the safest. **Machine's Docker (host socket)** gives a check full power over the server | Own Docker |
    | **Swap per runner** | Extra memory on the disk, slow | none |
    | **Priority** | Under load the lower numbers pause first, 0–100 | 50 |
    | **Drain timeout** | How long a stop waits for a running check | 60 min |
    | **When these runners may run** | As the machine's schedule, or their own | Machine's |

Beside the form (above the button on a phone) you see what will happen: what the runners take from the machine and what is
left, what appears on the machine and on GitHub. If the runners do not fit, it says what to reduce.

![What will happen: the resources taken and left, the machine, GitHub; 1 copy the line for the workflow](shot:deploy-review)

1. Click **Copy runs-on**. You need this line in part 3.
2. Click **Deploy N runners** under the form.

If the connection drops right then, the page checks what was created before it offers to try again.

### Then wait

**You should see** four marks: Created, Running on the machine, Registered on GitHub, Ready for jobs. This takes a minute or
two. On GitHub the runner is under the repository's **Settings → Actions → Runners**.

**If not:** [GitHub Actions runners do not start](troubleshooting.md#github-actions-runners).

## 3. Tell your checks to use it

In the repository open the file in `.github/workflows/` and replace the line `runs-on`:

```yaml
jobs:
  test:
    runs-on: [self-hosted, kindevai]   # was: ubuntu-latest
```

Commit it. **You should see** the next check run on your runner: in **GitHub runners** its state is "Running a job".

Two things differ from GitHub's computers: there is no `docker compose` command, and programs such as Node.js must be
installed by a step in the workflow.

## 4. Run only at certain times (optional)

Do the checks disturb the server's work in the daytime? Let them run at night. Open the same page as in part 1; **Schedule**
is right under the budget.

![The schedule: 1 only on a schedule, 2 Save](shot:server-schedule)

1. Choose **Only on a schedule**. Set **Time zone**, for example `Europe/Berlin`, tick the days and set **From** and
   **Until**. `22:00`–`06:00` runs over midnight.
2. Click **Save changes**.

A check that runs at the end of the window gets the time of **Wait on stop**, then is ended.

## Stop, pause, remove

Open **GitHub runners** and click a runner. The buttons at the top fit its state; the rest is under **More actions**.

| You want to | Click |
|---|---|
| Stop it | **Stop**. The running check gets the time of **Wait on stop** to finish, then is ended. It stays off until you press **Start** |
| Take no new checks; the current one gets the time of **Wait on stop**, then is ended | **More actions** → **Drain**. The runner then stays on and takes nothing; **Restart** puts it back to work |
| Remove it here and on GitHub | **More actions** → **Remove** |

Limits, priority, **Wait on stop** and the schedule of one runner are changed on the same page, each line saved by itself.
Everything else is in [GitHub Actions runner details](github-runners-reference.md).
