---
icon: kindevai/projects
---
# First project

A **project** holds what belongs together: repositories, people, tasks and a board. One product is usually one project.

## 1. Create it

1. In the menu open **Projects** and click **New project**.

![The new project form: 1 name, 2 URL name, 3 the Create button](shot:project-new)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Name** | What your team calls the product | `Online shop` | Make it up |
| 2 | **URL name** | A short name for links. It is suggested for you | `online-shop` | a–z, digits and dashes, 2–40 characters |
| 3 | **Create project** | Click it | | |

**You should see** the project's page. It already has a board with six columns.

Is [a machine](runners.md) connected already? Then open **Machines** → its name → **Access and details**, tick the new project and click
**Save projects**. Otherwise no machine may work for it.

## 2. Add repositories { #repository }

First [connect GitHub](github.md). Then, on the project's page, open the tab **Repositories** and
click **Add repositories**.

![The form that adds repositories: 1 the App's list, 2 the integration branch, 3 the Add button](shot:repository-add)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Repositories the GitHub App can reach** | Tick one or several, up to 50 at once | `acme/online-shop` | The list shows what your GitHub App may reach |
| 2 | **Integration branch** | The branch that receives the agents' work, the same for all you tick | `dev` | It must exist on GitHub. `main` and `master` are refused |
| 3 | **Add repository** | Click it. With several ticked it says how many, for example **Add 3 repositories** | | |

**You should see** the repositories in the table. Either all of them are added or none: if one already belongs to a
project, the form names it.

**Is it not in the list?** The App is not installed on it. On **Settings → Integrations** use **Change repositories on GitHub**.

### One product, several repositories { #several }

Backend and frontend, or 5–20 services: keep them in **one project**. Then one task can change several of them, with a pull
request in each.

Tell them apart, so that people and the AI planner know which one to use:

1. In a repository's row click **Edit**. Choose its **Role** (Backend, Frontend, Service…) and write a **Description**: one
   or two sentences about what it does and who uses it. Until you write one, the description from GitHub is used.
2. In the row of the repository where most tasks start, open **…** and choose **Make it the main repository**.

How one task goes through several repositories:

- The plan says which repositories it changes and why, before you approve it. **Start in repository** on a card or a new
  task sets the one the agent reads first.
- Each repository gets its own pull request. They name each other and the order.
- Nothing is merged until CI is green on **all** of them. Then they are merged one after the other.
- GitHub cannot merge several repositories at once. If a later merge fails, the task's page says what is merged, what is not
  and what you can do.

**May an agent read the other repositories?** By default no (before v0.4.0 it [never can](v0-2-0.md#not-in-v0-3-0)): it knows them by name, role and description. The Owner can allow
it on the same tab, under **Reading other repositories** → **Let agents read them**. The agent, and so the AI provider (Claude
or Codex), then sees the code of **all** repositories of the project, including those added later. It still changes only the
repository of its step. The card shows what each of your machines enforces and which ones must be updated first. Details:
[Reading a project's other repositories](security.md#read-access).

A problem that stops the work, such as a missing integration branch, stands above the repositories. **Find a repository** appears
once there are more than eight.

## 3. Say how to run the tests

After each change the machine runs your tests. If they fail, the agent has to fix its work.

![The repositories: 1 Edit, 2 Details](shot:repository-list)

1. In the repository's row click **Edit**. It opens the role, the description, the branch and the test command.
2. When the command is saved, open **…** and choose **Refresh**. The panel reads the repository from GitHub.
   **Details**, the arrow at the end of the row, shows the command and what GitHub said. In a wide window the repositories
   are a table, and **Details** is written beside the arrow.

![The form of one repository: 1 the test command, 2 Save](shot:repository-command)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Test command** | The line a developer types to run the tests | `npm test`, `make test`, `go test ./...` | The repository's README, or ask a developer |
| 2 | **Save** | Click it | | |

**You should see** the state **Ready** after **Refresh**.

| If you see | What to do |
|---|---|
| "main not protected" | [Protect the main branch](installation.md#protect-main) |
| "GitHub does not offer branch rules…" above the repositories | A private repository on a free plan. Nothing to repair; the text says what it means |
| "No branch dev" | Create the branch on GitHub, then **Refresh** |
| "Cannot be read" | The text above the table names the reason, most often that the App is not installed on it |

!!! warning "The tests need their tools on the machine"
    `npm test` works only if Node.js is installed on the machine where the agent works.

## 4. Invite people (optional)

1. In the menu open **Settings → Users** and click **Invite a person**.
2. Choose the project and the role, then click **Create invitation link**.
3. Send the link over a safe channel. It works once and is shown only now.

| Role | May do |
|---|---|
| **Member** | Create tasks and cards, start the agent on them, write to it, cancel and retry their own tasks |
| **Project admin** | The same for every task of the project, and also change the board and the tracker settings |
| **Owner** | Everything. Only the Owner approves plans and merges and decides [what the agent does alone](autonomy.md) and [whether members may start agents](autonomy.md#members) |

## Next

- [Add a machine](runners.md), if there is none yet.
- [Choose the board or YouTrack](tracker.md). The built-in board is already on.
- [Give the agent its first task](first-task.md).
