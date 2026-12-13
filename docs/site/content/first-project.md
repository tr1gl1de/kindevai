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

## 2. Add a repository { #repository }

First [connect GitHub](github.md). Then, on the project's page, open the tab **Repositories & YouTrack** and
click **Add repository**.

![The repository form: 1 choose from GitHub, 2 the integration branch, 3 the Add button](shot:repository-add)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Choose from GitHub** | Your repository | `acme/online-shop` | The list shows what your GitHub App may reach. **Owner** and **Repository** are filled in from it |
| 2 | **Integration branch** | The branch that receives the agents' work | `dev` | It must exist on GitHub. `main` and `master` are refused |
| 3 | **Add repository** | Click it | | |

**You should see** the repository in the table.

**Is it not in the list?** The App is not installed on it. On **Settings → Integrations** use **Change repositories on GitHub**.

## 3. Say how to run the tests

After each change the machine runs your tests. If they fail, the agent has to fix its work.

![The repository table: 1 Change branch, 2 Refresh](shot:repository-list)

1. In the repository's row click **Change branch**. It opens the branch and the test command, see the next picture.
2. When the command is saved, click **Refresh**. The panel reads the repository from GitHub.

![The form of one repository: 1 the test command, 2 Save](shot:repository-command)

| | Field | What to enter | Example | Where to get it |
|---|---|---|---|---|
| 1 | **Test command** | The line a developer types to run the tests | `npm test`, `make test`, `go test ./...` | The repository's README, or ask a developer |
| 2 | **Save** | Click it | | |

**You should see** after **Refresh**: "App installed" and "main/master protected on GitHub."

| If you see | What to do |
|---|---|
| "Not protected on GitHub: main…" | [Protect the main branch](installation.md#protect-main) |
| "The App is not installed on this repository" | Install it on GitHub, then click **Refresh** again |

!!! warning "The tests need their tools on the machine"
    `npm test` works only if Node.js is installed on the machine where the agent works.

## 4. Invite people (optional)

1. In the menu open **Settings → Users** and click **Invite a person**.
2. Choose the project and the role, then click **Create invitation link**.
3. Send the link over a safe channel. It works once and is shown only now.

| Role | May do |
|---|---|
| **Member** | Create and move cards, write comments |
| **Project admin** | The same, and also start the agent and change the project's settings |
| **Owner** | Everything. The Owner also approves the risky plans and decides [what the agent may do alone](autonomy.md) |

## Next

- [Add a machine](runners.md), if there is none yet.
- [Choose the board or YouTrack](tracker.md). The built-in board is already on.
- [Give the agent its first task](first-task.md).
