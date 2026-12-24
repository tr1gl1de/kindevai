import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http } from "msw";
import { act } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TelegramLaunch } from "../telegram/webapp";
import type { Approval, AttemptWorkspace, Blocker, Me, PlanningRun, Project, Step, TaskDetail, TaskList, TaskListItem } from "../../api/types";
import { apiError, heldAnswer, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, fill, renderApp } from "../../test/render";
import { boardKey } from "../tracker/board/api";
import { stages } from "./StepsSection";

const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const beta: Project = { ...alpha, id: "p2", slug: "beta", name: "Beta" };

const listItem = (over: Partial<TaskListItem>): TaskListItem => ({
  id: "t1",
  projectId: "p1",
  title: "Add login",
  state: "RUNNING",
  planRevision: 1,
  createdAt: "2026-11-24T10:00:00Z",
  updatedAt: "2026-11-24T10:05:00Z",
  time: { agentMs: 90_000, agentStatus: "running", calendarMs: 120_000, running: true, started: true },
  ...over,
});

const step = (over: Partial<Step>): Step => ({
  id: "s1",
  key: "backend",
  title: "API",
  repository: "acme/app",
  dependsOn: [],
  state: "SUCCEEDED",
  fence: 2,
  attempts: [],
  agentTime: { ms: 0, status: "none" },
  ...over,
});

const detail = (over: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "Add login", state: "VERIFYING", planRevision: 1,
    createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:05:00Z" },
  revision: { number: 1, hash: "a".repeat(64), risk: "L1", summary: "Login API and page", createdBy: "mock-planner",
    createdAt: "2026-11-24T10:00:00Z", maxParallel: 1, steps: [], contracts: [], migrations: [], tests: [], docs: [] },
  planning: null,
  execution: {
    id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "SUCCEEDED", createdAt: "2026-11-24T10:00:00Z",
    finishedAt: "2026-11-24T10:05:00Z", agentTime: { ms: 70_000, status: "incomplete" },
    steps: [
      step({
        agentTime: { ms: 70_000, status: "complete" },
        attempts: [
          { number: 1, runnerId: "runner-abcdef-123", fence: 1, state: "FAILED", error: "exit status 1",
            startedAt: "2026-11-24T10:00:00Z", finishedAt: "2026-11-24T10:00:30Z", agent: "mock",
            workStartedAt: "2026-11-24T10:00:01Z", workEndedAt: "2026-11-24T10:00:31Z", workStatus: "complete", workMs: 30_000 },
          { number: 2, runnerId: "runner-abcdef-123", fence: 2, state: "SUCCEEDED",
            startedAt: "2026-11-24T10:01:00Z", finishedAt: "2026-11-24T10:01:40Z", agent: "mock",
            workStartedAt: "2026-11-24T10:01:00Z", workEndedAt: "2026-11-24T10:01:40Z", workStatus: "complete", workMs: 40_000 },
        ],
      }),
      step({ id: "s2", key: "frontend", title: "UI", dependsOn: ["backend"], state: "CANCELLED",
        attempts: [{ number: 1, runnerId: "r2", fence: 1, state: "CANCELLED", startedAt: "2026-11-24T10:02:00Z",
          finishedAt: "2026-11-24T10:02:10Z", agent: "mock", workStartedAt: "2026-11-24T10:02:00Z", workEndedAt: null,
          workStatus: "incomplete", workMs: 0 }] }),
    ],
  },
  canManage: true,
  canMergeWithoutCI: false,
  pullRequests: [],
  time: { agentMs: 70_000, agentStatus: "incomplete", calendarMs: 300_000, running: false, started: true },
  ...over,
});

describe("task list", () => {
  it("filters by project and state, and shows agent time apart from the calendar duration", async () => {
    const asked: string[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha, beta])),
      http.get("/api/tasks", ({ request }) => {
        const q = new URL(request.url).searchParams;
        asked.push(q.toString());
        const body: TaskList = q.get("group") === "failed"
          ? { tasks: [], total: { ms: 0, status: "none" } }
          : { tasks: [listItem({}), listItem({ id: "t2", projectId: "p2", title: "Fix CI", state: "BLOCKED", blockReason: "runner",
              time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false } })],
              total: { ms: 90_000, status: "incomplete" } };
        return json(body);
      }),
    );
    const { container } = await renderApp("/tasks?projectId=p1");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Tasks" })).toBeInTheDocument();
    const row = (await screen.findByRole("link", { name: "Add login" })).closest("tr") as HTMLElement;
    expect(within(row).getByText("1 min 30 sec")).toBeInTheDocument(); // agent time
    expect(within(row).getByText("2 min")).toBeInTheDocument(); // calendar
    const other = screen.getByRole("link", { name: "Fix CI" }).closest("tr") as HTMLElement;
    expect(within(other).getByText("Waiting for a machine")).toBeInTheDocument();
    expect(within(other).getByText("Not started")).toBeInTheDocument();
    const total = screen.getByRole("region", { name: "Agent time for this filter" });
    expect(within(total).getByText("Accounting incomplete")).toBeInTheDocument();
    // KIN-277: what is over is left out until asked for.
    const active = "CREATED,ANALYZING,READY,AWAITING_APPROVAL,BLOCKED,RUNNING,VERIFYING,FAILED";
    expect(screen.getByLabelText("State")).toHaveDisplayValue("Active");
    expect(asked).toContain(`projectId=p1&state=${encodeURIComponent(active)}`);
    await expectAccessible(container);

    await user.selectOptions(screen.getByLabelText("State"), "Failed");
    expect(await screen.findByRole("heading", { name: "No tasks match this filter" })).toBeInTheDocument();
    expect(asked.at(-1)).toBe("projectId=p1&group=failed");
    await user.selectOptions(screen.getByLabelText("State"), "All states");
    await screen.findByRole("link", { name: "Add login" });
    expect(asked).toContain("projectId=p1");
  });

  // KIN-631: the reason a task waits is a second line in its row: added later, it pushes every row under it down.
  it("shows the rows together with what holds them", async () => {
    const listed = heldAnswer();
    const held: Blocker = { id: "b1", kind: "no_runner", title: "Add login", projectId: "p1", projectName: "Alpha", taskId: "t1", taskState: "BLOCKED",
      since: "2026-12-15T10:00:00Z", impact: 1, who: { kind: "owner" }, action: "install_tool", where: { href: "/runners" }, actionable: true, mine: true };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", () => {
        listed.open();
        return json<TaskList>({ tasks: [listItem({ state: "BLOCKED" })], total: { ms: 0, status: "none" } });
      }),
      http.get("/api/blockers", async () => {
        await listed.opened();
        await delay(100); // the list is there first
        return json({ generatedAt: "2026-12-15T10:00:00Z", blockers: [held], truncated: false, summary: { total: 1, mine: 1, byKind: {}, byWho: {} } });
      }),
    );
    await renderApp("/tasks");
    const row = (await screen.findByRole("link", { name: "Add login" })).closest("tr") as HTMLElement;
    expect(within(row).getByText("Waiting for you")).toBeInTheDocument();
  });

  // KIN-627: the server picks the group from every task and pages it.
  it("asks the server for a group, keeps old addresses, and shows older pages with the time of the whole filter", async () => {
    const asked: string[] = [];
    let failing = true;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/blockers", () => json({ generatedAt: "2026-12-15T10:00:00Z", blockers: [], truncated: false, summary: { total: 0, mine: 0, byKind: {}, byWho: {} } })),
      http.get("/api/tasks", ({ request }) => {
        const q = new URL(request.url).searchParams;
        asked.push(q.toString());
        const total = { ms: 9_000_000, status: "complete" } as const;
        if (!q.get("cursor")) return json<TaskList>({ tasks: [listItem({ state: "AWAITING_APPROVAL" })], total, truncated: true, next: "2026-12-01T10:00:00Z_t1" });
        if (failing) return apiError(500, "internal");
        // Held by something only the server has read: it is shown, whatever its state says here.
        return json<TaskList>({ tasks: [listItem({ id: "t2", title: "Old one", state: "RUNNING" })], total });
      }),
    );
    const { container } = await renderApp("/tasks?state=AWAITING_APPROVAL");
    const user = userEvent.setup();
    expect(await screen.findByRole("link", { name: "Add login" })).toBeInTheDocument();
    expect(screen.getByLabelText("State")).toHaveDisplayValue("Waiting for you");
    expect(asked).toEqual(["group=waiting"]);
    expect(within(screen.getByRole("region", { name: "Agent time for this filter" })).getByText("2 hr 30 min")).toBeInTheDocument();
    expect(screen.getByText("Only the newest tasks are shown: 1.")).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(screen.getByRole("button", { name: "Show older tasks" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Add login" })).toBeInTheDocument();
    expect(screen.queryByText("This may be out of date")).toBeNull();
    failing = false;
    await user.click(screen.getByRole("button", { name: "Show older tasks" }));
    expect(await screen.findByRole("link", { name: "Old one" })).toBeInTheDocument();
    // The button is gone with the last page: the focus goes on to what it brought, and the number is said.
    await waitFor(() => expect(screen.getByRole("link", { name: "Old one" })).toHaveFocus());
    expect(screen.getByText("1 older task added").tagName).toBe("OUTPUT"); // a polite status
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("link", { name: "Add login" })).toBeInTheDocument();
    expect(asked.at(-1)).toBe(`group=waiting&cursor=${encodeURIComponent("2026-12-01T10:00:00Z_t1")}`);
    expect(screen.queryByRole("button", { name: "Show older tasks" })).toBeNull();
    expect(screen.queryByText(/Only the newest tasks/)).toBeNull();
  });

  describe("polling", () => {
    afterEach(() => vi.useRealTimers());
    const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
    const base = () => [http.get("/api/auth/me", () => json(owner)), http.get("/api/projects", () => json([alpha]))];
    const list = (tasks: TaskListItem[], more: Partial<TaskList> = {}) => json<TaskList>({ tasks, total: { ms: 0, status: "none" }, ...more });

    it.each(["preparing", "waiting", "working"])("an empty %s group gains a task without focus or a remount", async (group) => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      let tasks: TaskListItem[] = [];
      server.use(...base(), http.get("/api/tasks", () => list(tasks)));
      await renderApp(`/tasks?state=${group}`);
      await screen.findByRole("heading", { name: "No tasks match this filter" });
      tasks = [listItem({ state: "BLOCKED", blockReason: "approval" })];
      await pass(15_100);
      expect(await screen.findByRole("link", { name: "Add login" })).toBeInTheDocument();
    });

    it("reads slower once more than one page is loaded, and keeps the next page's error until a retry succeeds", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      let failing = true;
      let first = 0;
      server.use(...base(), http.get("/api/tasks", ({ request }) => {
        if (!new URL(request.url).searchParams.get("cursor")) {
          first++;
          return list([listItem({})], { truncated: true, next: "c" });
        }
        return failing ? apiError(500, "internal") : list([listItem({ id: "t2", title: "Old one" })]);
      }));
      await renderApp("/tasks?state=working");
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
      await user.click(await screen.findByRole("button", { name: "Show older tasks" }));
      expect(await screen.findByRole("alert")).toBeInTheDocument();
      let seen = first;
      await pass(3_100);
      await waitFor(() => expect(first).toBeGreaterThan(seen)); // one page: as often as before
      expect(screen.getByRole("alert")).toBeInTheDocument(); // a read of the first page is no retry
      failing = false;
      await user.click(screen.getByRole("button", { name: "Show older tasks" }));
      await screen.findByRole("link", { name: "Old one" });
      expect(screen.queryByRole("alert")).toBeNull();
      seen = first;
      await pass(9_000);
      expect(first).toBe(seen);
      await pass(7_000);
      await waitFor(() => expect(first).toBeGreaterThan(seen));
    });
  });

  it("forgets the next page's error when the filter changes", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", ({ request }) =>
        new URL(request.url).searchParams.get("cursor") ? apiError(500, "internal") : json<TaskList>({ tasks: [listItem({})], total: { ms: 0, status: "none" }, truncated: true, next: "c" })),
    );
    await renderApp("/tasks?state=working");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Show older tasks" }));
    await screen.findByRole("alert");
    await user.selectOptions(screen.getByLabelText("State"), "All states");
    await screen.findByRole("button", { name: "Show older tasks" });
    expect(screen.queryByRole("alert")).toBeNull();
    await user.selectOptions(screen.getByLabelText("State"), "In progress"); // and back: it does not return
    await screen.findByRole("button", { name: "Show older tasks" });
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows the group the server gave a task where the holds read here do not tell it", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/blockers", () => apiError(500, "internal")),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [listItem({ state: "BLOCKED", blockReason: "runner", group: "waiting" })], total: { ms: 0, status: "none" } })),
    );
    await renderApp("/tasks?state=waiting");
    const row = (await screen.findByRole("link", { name: "Add login" })).closest("tr") as HTMLElement;
    expect(within(row).getByText("Waiting")).toBeInTheDocument();
    expect(within(row).queryByText("Waiting for you")).toBeNull();
  });

  it("says that a filter by who waits may miss tasks while the blockers cannot be read", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/blockers", () => apiError(500, "internal")),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [listItem({ state: "AWAITING_APPROVAL" })], total: { ms: 0, status: "none" } })),
    );
    await renderApp("/tasks?state=waiting");
    expect(await screen.findByText(/Not everything that holds the tasks is known/)).toBeInTheDocument();
  });

  it("tells finished work from no work at all (KIN-277)", async () => {
    const done = listItem({ title: "Old one", state: "COMPLETED" });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", ({ request }) =>
        json<TaskList>({ tasks: new URL(request.url).searchParams.has("state") ? [] : [done], total: { ms: 0, status: "none" } })),
    );
    const { container } = await renderApp("/tasks");
    expect(await screen.findByRole("heading", { name: "No active tasks" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New task" })).toHaveClass("primary");
    expect(container.querySelectorAll("main .button.primary")).toHaveLength(1);
    await userEvent.setup().click(screen.getByRole("button", { name: "Show all tasks" }));
    expect(await screen.findByRole("link", { name: "Old one" })).toBeInTheDocument();
    expect(screen.getByLabelText("State")).toHaveDisplayValue("All states");
  });

  it("creates a task in a project the user manages, validates the title and opens the new task (KIN-184)", async () => {
    let body: unknown;
    const created = detail({ task: { ...detail().task, title: "Try it", state: "CREATED" } });
    server.use(
      http.get(`/api/tasks/${created.task.id}`, () => json(created)),
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", () =>
        json<TaskList>(body ? { tasks: [listItem({ title: "Try it" })], total: { ms: 0, status: "none" } } : { tasks: [], total: { ms: 0, status: "none" } }),
      ),
      http.post("/api/tasks", async ({ request }) => {
        body = await request.json();
        return json(detail({ task: { ...detail().task, title: "Try it", state: "CREATED" } }), 201);
      }),
    );
    await renderApp("/tasks");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { name: "No tasks yet" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Title")).not.toBeInTheDocument(); // the form opens on demand (KIN-182)
    const open = await screen.findByRole("button", { name: "New task" });
    await user.click(open);
    expect(await screen.findByLabelText("Title")).toHaveFocus();
    await user.click(screen.getByRole("button", { name: "Create task" }));
    expect(screen.getByLabelText("Title")).toHaveAccessibleDescription("Enter a title.");
    expect(screen.getByLabelText("Title")).toHaveFocus();
    await fill(user, screen.getByLabelText("Title"), "Try it");
    await user.click(screen.getByRole("button", { name: "Create task" }));
    await expectStatus("Task “Try it” created.");
    expect(body).toEqual({ projectId: "p1", title: "Try it", requestKey: expect.stringMatching(/^[0-9a-f]{32}$/) });
    // KIN-184: the new task opens (its next step, Plan with AI, is there).
    expect(await screen.findByRole("heading", { level: 1, name: "Try it" })).toBeInTheDocument();
  });

  it("says that the project's board is full and keeps the form (KIN-296)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [], total: { ms: 0, status: "none" } })),
      http.post("/api/tasks", () => apiError(409, "too_many_issues")),
    );
    await renderApp("/tasks");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "New task" }));
    await fill(user, await screen.findByLabelText("Title"), "Try it");
    await user.click(screen.getByRole("button", { name: "Create task" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The project's board is full.");
    expect(screen.getByLabelText("Title")).toHaveValue("Try it");
  });

  it("offers the repository to start in only when the project has several, and sends the chosen one (KIN-325)", async () => {
    const second: Project = { ...alpha, id: "p2", slug: "beta", name: "Beta" };
    const sent: unknown[] = [];
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha, second])),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [], total: { ms: 0, status: "none" } })),
      http.get("/api/projects/:id/repositories", ({ params }) =>
        json({ repositories: params.id === "p1" ? [{ name: "acme/api", role: "backend" }, { name: "acme/web", role: "frontend", main: true }] : [{ name: "acme/one" }] })),
      http.post("/api/tasks", async ({ request }) => {
        sent.push(await request.json());
        return apiError(500, "internal");
      }),
    );
    await renderApp("/tasks");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "New task" }));
    const form = screen.getByRole("dialog", { name: "New task" });
    const field = await within(form).findByLabelText("Start in repository");
    // KIN-632: the closed list cannot wrap a long name, so the hint under it says which repository that is.
    expect(field).toHaveDisplayValue("Default");
    expect(field).toHaveAccessibleDescription(/The agent reads acme\/web when it plans/);
    await fill(user, within(form).getByLabelText("Title"), "Fix the footer");
    await user.selectOptions(field, "acme/api · Backend");
    expect(field).toHaveAccessibleDescription(/The agent reads acme\/api when/);
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent).toEqual([{ projectId: "p1", title: "Fix the footer", repository: "acme/api", requestKey: expect.any(String) }]));
    await user.selectOptions(within(form).getByLabelText("Project"), "Beta");
    await waitFor(() => expect(within(form).queryByLabelText("Start in repository")).not.toBeInTheDocument());
    await user.click(within(form).getByRole("button", { name: "Create task" }));
    await waitFor(() => expect(sent[1]).toEqual({ projectId: "p2", title: "Fix the footer", requestKey: expect.any(String) }));
  });

  it("invalidates the board by the key the board uses (KIN-296)", () => {
    expect(boardKey("p1")).toEqual(["board", "p1"]); // spelled out in useCreateTask to keep the board out of the first load
  });

  it("offers New task to a member where the project allows it, and says whom to ask where it does not (KIN-384)", async () => {
    const ivan = { id: "u2", login: "ivan", role: "user" as const, mustChangePassword: false };
    const p = (canStartAgent: boolean) => [{ id: "p1", slug: "web", name: "Web", createdAt: "2026-11-24T10:00:00Z", myRole: "member", canStartAgent }];
    server.use(http.get("/api/auth/me", () => json(ivan)), http.get("/api/projects", () => json(p(true))));
    const { unmount } = await renderApp("/tasks");
    expect(await screen.findByRole("button", { name: "New task" })).toBeInTheDocument();
    expect(screen.queryByText(/project admins create tasks here/)).toBeNull();
    unmount();
    server.use(http.get("/api/projects", () => json(p(false))));
    await renderApp("/tasks");
    expect(await screen.findByText(/project admins create tasks here/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "New task" })).toBeNull();
  });

  // KIN-182: with 25 tasks the form sat under the whole list; New task is the page header's primary action.
  it("offers New task in the page header, above the list, and opens the form over it", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha, beta])),
      http.get("/api/tasks", () =>
        json<TaskList>({ tasks: [listItem({}), listItem({ id: "t2", title: "Fix CI" })], total: { ms: 90_000, status: "running" } }),
      ),
    );
    const { container } = await renderApp("/tasks?projectId=p2");
    const user = userEvent.setup();
    const table = await screen.findByRole("table", { name: "Tasks" });
    const open = screen.getByRole("button", { name: "New task" });
    const before = (a: Node, b: Node) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0;
    expect(before(open, table)).toBe(true);
    expect(screen.queryByRole("dialog", { name: "New task" })).not.toBeInTheDocument();
    await user.click(open);
    const form = screen.getByRole("dialog", { name: "New task" });
    expect(await within(form).findByLabelText("Title")).toHaveFocus();
    expect(within(form).getByLabelText("Project")).toHaveDisplayValue("Beta"); // the filtered project
    await expectAccessible(container);
    await user.click(within(form).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog", { name: "New task" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "New task" })).toHaveFocus();
  });

  it("is translated to Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(member)),
      http.get("/api/projects", () => json([{ ...alpha, myRole: "member" }])),
      http.get("/api/tasks", () => json<TaskList>({ tasks: [listItem({ state: "FAILED", time: { agentMs: 3_600_000,
        agentStatus: "complete", calendarMs: 3_600_000, running: false, started: true } })], total: { ms: 3_600_000, status: "complete" } })),
    );
    const { container } = await renderApp("/tasks", "ru");
    expect(await screen.findByRole("heading", { level: 1, name: "Задачи" })).toBeInTheDocument();
    expect(await screen.findByText("Не получилось")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Создать задачу" })).not.toBeInTheDocument(); // members cannot create
    await expectAccessible(container);
  });
});

describe("task detail", () => {
  it("shows the plan, steps by stage, attempts with agent and runner, agent vs calendar time, and the log as text", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail())),
      // The task's approvals; the shell's pending-approvals badge (?state=pending) falls through to the default handler.
      // Asserting inside the handler threw on that request (KIN-228); the link to a1 below proves the taskId query.
      http.get("/api/approvals", ({ request }) => {
        if (new URL(request.url).searchParams.get("taskId") !== "t1") return undefined;
        return json<Partial<Approval>[]>([{ id: "a1", scope: "execute", planRevision: 1, state: "approved" }]);
      }),
      http.get("/api/tasks/t1/steps/s1/attempts/2/events", ({ request }) => {
        const after = new URL(request.url).searchParams.get("after");
        if (after === "0")
          return json({ events: [{ seq: 1, kind: "execution.started", at: "2026-11-24T10:01:00Z" },
            { seq: 2, kind: "execution.output", at: "2026-11-24T10:01:01Z", stream: "stdout", data: "<b>mock agent: done</b>\n" }],
          next: 2, more: true });
        return json({ events: [{ seq: 3, kind: "execution.completed", at: "2026-11-24T10:01:40Z" }], next: 3, more: false });
      }),
    );
    const { container } = await renderApp("/tasks/t1?tab=plan");
    const user = userEvent.setup();
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
    expect(screen.getByText("Login API and page")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Version details" })).toHaveAttribute("href", "/tasks/t1/plan/revisions/1");
    await user.click(screen.getByRole("tab", { name: "Steps" }));
    expect(screen.getByRole("heading", { name: "Stage 1" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Stage 2" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Stage 1" }).nextElementSibling).toHaveClass("card-list", "card-rows"); // step cards are rows in compact density (KIN-467)
    expect(screen.getByText(/After: backend/)).toBeInTheDocument();
    const attempts = screen.getByRole("list", { name: "Attempts of step backend" });
    // KIN-277: an attempt is one line with its agent, time and state; a failure's reason needs no opening.
    expect([...attempts.querySelectorAll("summary")].map((x) => x.textContent)).toEqual([
      "Attempt 1 · Simulated agent30 secFailed", "Attempt 2 · Simulated agent40 secSucceeded"]);
    expect(within(attempts).getByText("exit status 1")).toBeVisible();

    await user.click(within(attempts).getByText("Attempt 2"));
    expect(within(attempts).getByRole("link", { name: "runner" })).toHaveAttribute("href", "/machines/runner-abcdef-123");
    const log = await screen.findByLabelText("Log of attempt 2");
    await waitFor(() => expect(log).toHaveTextContent("Process completed"));
    expect(log).toHaveTextContent("<b>mock agent: done</b>"); // shown as text, never as markup
    expect(log.querySelector("b")).toBeNull();
    await expectAccessible(container);

    await user.click(screen.getByRole("tab", { name: "Details" }));
    const time = screen.getByRole("region", { name: "Time" });
    expect(within(time).getByText("1 min 10 sec")).toBeInTheDocument();
    expect(within(time).getByText("5 min")).toBeInTheDocument();
    expect(within(time).getAllByText("Accounting incomplete").length).toBeGreaterThan(0);
    expect(await screen.findByRole("link", { name: "Run the plan, version 1" })).toHaveAttribute("href", "/approvals/a1");
  });

  it("shows the AI CLI's usage, session and version per attempt and in total, and its events in the log", async () => {
    const usage = { inputTokens: 1200, outputTokens: 300, cacheReadTokens: 400, cacheWriteTokens: 100, costUsd: 0.125, turns: 4 };
    const base = detail();
    const cli = detail({
      execution: { ...base.execution!, usage,
        steps: [step({ attempts: [{ number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: "2026-11-24T10:00:00Z",
          finishedAt: "2026-11-24T10:00:30Z", agent: "claude", workStartedAt: "2026-11-24T10:00:01Z",
          workEndedAt: "2026-11-24T10:00:31Z", workStatus: "complete", workMs: 30_000, session: "sess-1",
          cliVersion: "2.1.0", usage }] })] },
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(cli)),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1/steps/s1/attempts/1/events", () =>
        json({ events: [{ seq: 1, kind: "workspace.preparing", at: "2026-11-24T10:00:01Z", reason: "fetching" },
          { seq: 2, kind: "execution.agent", at: "2026-11-24T10:00:02Z", reason: "tool_use · Edit · <b>x</b>" }],
          next: 2, more: false })),
    );
    const { container } = await renderApp("/tasks/t1?tab=steps");
    const user = userEvent.setup();
    const attempts = await screen.findByRole("list", { name: "Attempts of step backend" });
    await user.click(within(attempts).getByText("Attempt 1"));
    expect(within(attempts).getByText("2,000 tokens · $0.125 · 4 turns")).toHaveAttribute("title",
      "1,200 input, 300 output, 400 cache read, 100 cache write tokens");
    expect(within(attempts).getByText("session sess-1 · version 2.1.0")).toBeInTheDocument();
    expect(screen.getAllByText("2,000 tokens · $0.125 · 4 turns")).toHaveLength(2); // the execution's total too
    const log = await screen.findByLabelText("Log of attempt 1");
    await waitFor(() => expect(log).toHaveTextContent("Agent: tool_use · Edit · <b>x</b>"));
    expect(log).toHaveTextContent("Preparing the workspace: fetching the base branch"); // KIN-71
    expect(log.querySelector("b")).toBeNull();
    await expectAccessible(container);
  });

  it("lists the rule files the attempt's CLI loaded, by source, kind and path, without their content (KIN-437)", async () => {
    const base = detail();
    const sha = "ab".repeat(32);
    const ruled = detail({
      execution: { ...base.execution!,
        steps: [step({ attempts: [{ number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: "2026-11-24T10:00:00Z",
          finishedAt: "2026-11-24T10:00:30Z", agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "none", workMs: 0,
          session: "sess-1", rules: [
            { source: "repository", kind: "memory", path: "CLAUDE.md", sha256: sha },
            { source: "machine", kind: "skill", path: "~/.claude/skills/review/SKILL.md" },
            { source: "repository", kind: "rule", path: ".claude/rules/aws.md", status: "not_regular" },
            { source: "repository", kind: "agent", path: ".claude/agents/reviewer.md", sha256: sha },
            { source: "repository", kind: "agent", path: ".claude/agents/long.md", sha256: sha, status: "truncated" },
          ], rulesMore: 2, machineRulesHidden: 1 }] })] },
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(ruled)),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1/steps/s1/attempts/1/events", () => json({ events: [], next: 0, more: false })),
    );
    const { container } = await renderApp("/tasks/t1?tab=steps");
    const user = userEvent.setup();
    const attempts = await screen.findByRole("list", { name: "Attempts of step backend" });
    await user.click(within(attempts).getByText("Attempt 1"));
    const list = within(attempts).getByRole("list", { name: "Rule files" });
    const items = within(list).getAllByRole("listitem");
    expect(items[0]).toHaveTextContent("Repository · memory · CLAUDE.md");
    expect(within(items[0]!).getByText("CLAUDE.md")).toHaveAttribute("title", `SHA-256 ${sha}`);
    expect(items[1]).toHaveTextContent("Machine · skill · ~/.claude/skills/review/SKILL.md");
    expect(items[2]).toHaveTextContent("Repository · rule · .claude/rules/aws.md · not applied: a link or not a plain file, never read");
    expect(items[3]).toHaveTextContent("Repository · subagent · .claude/agents/reviewer.md"); // KIN-449
    expect(items[4]).toHaveTextContent("Repository · subagent · .claude/agents/long.md · applied, its description cut to 1 KiB");
    // KIN-573: a status is part of its line, not a field's error block on a line of its own.
    const status = within(items[4]!).getByText("· applied, its description cut to 1 KiB");
    expect(status.tagName).toBe("SPAN");
    expect(status).toHaveClass("rule-status");
    expect(status).not.toHaveClass("field-error");
    expect(within(attempts).getByText("and 2 more")).toBeInTheDocument();
    expect(within(attempts).getByText("and 1 from the machine, shown to the project's managers")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows a step's implementation and review loop: phase, handoff, test evidence and the verdict's findings (KIN-35)", async () => {
    const base = detail();
    const reviewed = detail({
      execution: { ...base.execution!,
        steps: [step({
          attempts: [
            { number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: "2026-11-24T10:00:00Z", finishedAt: "2026-11-24T10:00:30Z",
              agent: "codex", workStartedAt: null, workEndedAt: null, workStatus: "none", workMs: 0, role: "implementer", round: 0,
              testStatus: "failed" },
            { number: 2, runnerId: "r1", fence: 2, state: "SUCCEEDED", startedAt: "2026-11-24T10:01:00Z", finishedAt: "2026-11-24T10:01:30Z",
              agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "none", workMs: 0, role: "reviewer", round: 0 },
          ],
          review: { phase: "implement", round: 1, maxRounds: 2, pinnedRunner: "r1",
            handoff: { attempt: 1, agent: "codex", summary: "Added the <b>endpoint</b>", docs: ["README: login"], openQuestions: ["Rate limit?"],
              baseSha: "aaaaaaaaaaaa", headSha: "bbbbbbbbbbbb", files: ["api/login.go"], filesTotal: 1, testStatus: "passed",
              tests: { command: "make test", exitCode: 0, timedOut: false, durationMs: 1500, output: "ok" } },
            verdict: { attempt: 2, agent: "claude", round: 0, verdict: "changes_requested", summary: "Almost",
              findings: [{ severity: "major", file: "api/login.go", line: 12, message: "Check the error" }] } },
        })] },
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(reviewed)),
      http.get("/api/runners", () => json([{ id: "r1", hostname: "build-01" }])),
      http.get("/api/approvals", () => json([])),
    );
    const { container } = await renderApp("/tasks/t1?tab=steps");
    const loop = await screen.findByRole("region", { name: "Implementation and review" });
    expect(await within(loop).findByText("Runs on machine build-01, which holds the step's branch.")).toBeInTheDocument(); // its name, not an ID (KIN-284)
    expect(within(loop).getByText("Fixing review findings (round 1 of 2)")).toBeInTheDocument();
    expect(within(loop).getByText("Added the <b>endpoint</b>")).toBeInTheDocument(); // untrusted: text, never markup
    expect(within(loop).getByText("Commits aaaaaaaaaa…bbbbbbbbbb")).toBeInTheDocument();
    expect(within(loop).getByText("Passed")).toBeInTheDocument();
    expect(within(loop).getByText("make test · exit code 0 · 1.5 s")).toBeInTheDocument();
    expect(within(loop).getByText("Rate limit?")).toBeInTheDocument();
    expect(within(loop).getByText("Changes requested")).toBeInTheDocument();
    const findings = within(loop).getByRole("table", { name: "Review findings (backend)" });
    expect(within(findings).getByText("api/login.go:12")).toBeInTheDocument();
    expect(within(findings).getByText("Major")).toBeInTheDocument();
    const attempts = screen.getByRole("list", { name: "Attempts of step backend" });
    expect(within(attempts).getByText(/Review round 1/).closest("summary")).toHaveTextContent("Changes requested");
    await expectAccessible(container);
  });

  it("links the task's pull requests and shows the publish phase (KIN-36)", async () => {
    const base = detail();
    const published = detail({
      execution: { ...base.execution!, state: "RUNNING",
        steps: [step({ state: "READY",
          attempts: [{ number: 3, runnerId: "r1", fence: 3, state: "FAILED", error: "push: rejected", startedAt: "2026-11-24T10:00:00Z",
            finishedAt: "2026-11-24T10:00:30Z", agent: "publish", workStartedAt: null, workEndedAt: null, workStatus: "none",
            workMs: 0, role: "publisher", round: 0 }],
          review: { phase: "publish", round: 0, maxRounds: 2, handoff: null, verdict: null } })] },
      pullRequests: [
        { repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbbbbbb", state: "open", number: 7,
          url: "https://github.com/acme/app/pull/7", base: "dev", updatedAt: "2026-11-24T10:06:00Z" },
        { repository: "acme/web", branch: "feature/t1--s2", headSha: "cccccccccccccccc", state: "opening", updatedAt: "2026-11-24T10:06:00Z" },
        { repository: "acme/docs", branch: "feature/t1--s3", headSha: "dddddddddddddddd", state: "failed",
          error: "the App is not installed", updatedAt: "2026-11-24T10:06:00Z" },
      ],
    });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(published)),
      http.get("/api/approvals", () => json([])),
    );
    const { container } = await renderApp("/tasks/t1?tab=steps");
    const prs = await screen.findByRole("region", { name: "Pull requests" });
    const link = within(prs).getByRole("link", { name: "acme/app #7" });
    expect(link).toHaveAttribute("href", "https://github.com/acme/app/pull/7");
    expect(link.closest("ul")).toHaveClass("card-list", "card-rows"); // pull requests are rows in compact density (KIN-467)
    expect(within(prs).getByText("feature/t1--s1 → dev · bbbbbbbbbb")).toBeInTheDocument();
    expect(within(prs).getByText("Opening the pull request…")).toBeInTheDocument();
    expect(within(prs).getByText("Not opened: the App is not installed")).toBeInTheDocument();
    const loop = screen.getByRole("region", { name: "Implementation and review" });
    expect(within(loop).getByText("Publishing the approved work")).toBeInTheDocument();
    const attempts = screen.getByRole("list", { name: "Attempts of step backend" });
    expect(within(attempts).getByText(/publisher/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows CI, the CI fix rounds and the merge of each pull request (KIN-37)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ pullRequests: [
        { repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open", number: 7,
          url: "https://github.com/acme/app/pull/7", base: "dev", ci: "failed", ciDetail: "failed checks: test (failure)",
          ciRound: 2, ciMaxRounds: 3, updatedAt: "2026-11-24T10:06:00Z" },
        { repository: "acme/web", branch: "feature/t1--s2", headSha: "cccccccccccc", state: "open", number: 8,
          url: "https://github.com/acme/web/pull/8", base: "dev", ci: "passed", ciRound: 0, ciMaxRounds: 3, merge: "waiting",
          mergeError: "integrate_dev is not approved", updatedAt: "2026-11-24T10:06:00Z" },
        { repository: "acme/docs", branch: "feature/t1--s3", headSha: "dddddddddddd", state: "open", number: 9,
          url: "https://github.com/acme/docs/pull/9", base: "dev", ci: "passed", ciRound: 0, ciMaxRounds: 3, merge: "merged",
          mergeSha: "eeeeeeeeeeeeeeee", mergedHead: "ffffffffffffffff", updatedAt: "2026-11-24T10:06:00Z" },
      ] }))),
      http.get("/api/approvals", () => json([])),
    );
    const { container } = await renderApp("/tasks/t1?tab=steps");
    const prs = await screen.findByRole("region", { name: "Pull requests" });
    expect(within(prs).getByText("CI failed")).toBeInTheDocument();
    expect(within(prs).getByText(/CI fix round 2 of 3/)).toBeInTheDocument();
    expect(within(prs).getByText("failed checks: test (failure)")).toBeInTheDocument();
    expect(within(prs).getByText("Merge waiting")).toBeInTheDocument();
    expect(within(prs).getByText("integrate_dev is not approved")).toBeInTheDocument();
    expect(within(prs).getByText("Merged into dev as eeeeeeeeee")).toBeInTheDocument();
    // KIN-611: merged on GitHub at another commit than the checked one.
    expect(within(prs).getByText("Merged on GitHub at commit ffffffffff. Kindevai checked dddddddddd; commits after it were not checked by Kindevai.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows CI and the merge in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "BLOCKED", blockReason: "ci" },
        pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open", number: 7,
          url: "https://github.com/acme/app/pull/7", base: "dev", ci: "passed", ciRound: 1, ciMaxRounds: 3, merge: "failed",
          mergeError: "head moved", updatedAt: "2026-11-24T10:06:00Z" }] }))),
      http.get("/api/approvals", () => json([])),
    );
    await renderApp("/tasks/t1?tab=steps", "ru");
    const prs = await screen.findByRole("region", { name: "Пул-реквесты" });
    expect(within(prs).getByText("CI пройден")).toBeInTheDocument();
    expect(within(prs).getByText("Слияние отклонено")).toBeInTheDocument();
    expect(within(prs).getByText(/Раунд исправления CI 1 из 3/)).toBeInTheDocument();
    expect(screen.getByText(/Нужно решение по CI или слиянию в dev/)).toBeInTheDocument();
  });

  it("resumes a task blocked on CI and retries its refused merge (KIN-105)", async () => {
    let state: TaskDetail["task"]["state"] = "BLOCKED";
    const calls: string[] = [];
    const blocked = () => detail({ task: { ...detail().task, state, blockReason: state === "BLOCKED" ? "ci" : undefined },
      pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open", number: 7,
        url: "https://github.com/acme/app/pull/7", base: "dev", ci: "passed", ciRound: 0, ciMaxRounds: 3, merge: "failed",
        mergeError: "head moved", ciNoChecksBlockMinutes: 30, updatedAt: "2026-11-24T10:06:00Z" }] });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(blocked())),
      http.post("/api/tasks/t1/resume", () => {
        calls.push("resume");
        return json(blocked());
      }),
      http.post("/api/tasks/t1/retry-merge", () => {
        calls.push("retry-merge");
        state = "VERIFYING";
        return json(blocked());
      }),
    );
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    // CI is green and only the merge was refused: that is the next step; another look at CI is in the menu (KIN-277).
    await user.click(await screen.findByRole("button", { name: "More actions" }));
    await user.click(screen.getByRole("menuitem", { name: "Resume" }));
    await user.click(within(await screen.findByRole("alertdialog", { name: "Resume the task?" })).getByRole("button", { name: "Resume" }));
    await expectStatus("Task resumed: CI is checked again.");
    expect(screen.getByRole("button", { name: "Retry merge" })).toHaveClass("primary");
    await user.click(screen.getByRole("button", { name: "Retry merge" }));
    await user.click(within(await screen.findByRole("alertdialog", { name: "Retry the merge?" })).getByRole("button", { name: "Retry merge" }));
    await expectStatus("Merge retried.");
    expect(calls).toEqual(["resume", "retry-merge"]);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Retry merge" })).not.toBeInTheDocument());
    expect(screen.queryByRole("button", { name: "More actions" })).not.toBeInTheDocument(); // Cancel stands on its own
    await expectAccessible(container);
  });

  it("merges a pull request without CI checks only after the Owner confirms (KIN-113)", async () => {
    let body: unknown;
    let ci: "pending" | "failed" = "pending";
    const noCI = () => detail({ canMergeWithoutCI: true, task: { ...detail().task, state: "BLOCKED", blockReason: "ci" },
      pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open", number: 7,
        url: "https://github.com/acme/app/pull/7", base: "dev", ci, ciRound: 0, ciMaxRounds: 3,
        ciNoChecksSince: ci === "pending" ? "2026-11-24T10:06:00Z" : undefined, ciNoChecksBlockMinutes: 30,
        updatedAt: "2026-11-24T10:06:00Z" }] });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(noCI())),
      http.post("/api/tasks/t1/merge-without-ci", async ({ request }) => {
        body = await request.json();
        return json(noCI());
      }),
    );
    const { container, unmount } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    const openMenu = async () => user.click(await screen.findByRole("button", { name: "More actions" }));
    await openMenu();
    await user.click(screen.getByRole("menuitem", { name: "Merge without CI" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Merge without CI?" });
    expect(body).toBeUndefined();
    await user.click(within(dialog).getByRole("button", { name: "Keep waiting for CI" }));
    expect(body).toBeUndefined();
    await openMenu();
    await user.click(screen.getByRole("menuitem", { name: "Merge without CI" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Merge without CI" }));
    await expectStatus("Merging without CI: the merge gate runs now.");
    expect(body).toEqual({ confirm: true });
    await expectAccessible(container);
    unmount();
    const ru = await renderApp("/tasks/t1", "ru");
    await user.click(await screen.findByRole("button", { name: "Другие действия" }));
    expect(screen.getByRole("menuitem", { name: "Слияние без CI" })).toBeInTheDocument();
    ru.unmount();
    ci = "failed";
    await renderApp("/tasks/t1");
    await screen.findByRole("button", { name: "Resume" });
    expect(screen.queryByRole("button", { name: "More actions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Merge without CI" })).not.toBeInTheDocument();
  });

  it("offers no merge without CI to a project admin (KIN-113)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail({ canMergeWithoutCI: false,
        task: { ...detail().task, state: "BLOCKED", blockReason: "ci" },
        pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open",
          number: 7, base: "dev", ci: "pending", ciNoChecksSince: "2026-11-24T10:06:00Z", ciNoChecksBlockMinutes: 30,
          updatedAt: "2026-11-24T10:06:00Z" }] }))),
    );
    await renderApp("/tasks/t1");
    await screen.findByRole("button", { name: "Resume" });
    expect(screen.queryByRole("button", { name: "More actions" })).not.toBeInTheDocument();
  });

  it("shows a head without CI check runs, in English and Russian (KIN-105)", async () => {
    const noCI = detail({ pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb",
      state: "open", number: 7, url: "https://github.com/acme/app/pull/7", base: "dev", ci: "pending", ciRound: 0,
      ciMaxRounds: 3, ciNoChecksSince: "2026-11-24T10:06:00Z", ciNoChecksBlockMinutes: 30, ciNoChecksMergeMinutes: 3,
      updatedAt: "2026-11-24T10:06:00Z" }] });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(noCI)),
      http.get("/api/approvals", () => json([])),
    );
    const { unmount } = await renderApp("/tasks/t1?tab=steps");
    let prs = await screen.findByRole("region", { name: "Pull requests" });
    expect(within(prs).getByText("No CI checks")).toBeInTheDocument();
    expect(within(prs).getByText(/No check run on this commit yet\. If none appears within 3 minutes, it is merged like after a passed CI once the merge is allowed\. If the project requires CI, the task waits for you after 30 minutes\./)).toBeInTheDocument();
    unmount();
    await renderApp("/tasks/t1?tab=steps", "ru");
    prs = await screen.findByRole("region", { name: "Пул-реквесты" });
    expect(within(prs).getByText("Нет проверок CI")).toBeInTheDocument();
    expect(within(prs).getByText(/Если за 3 мин ни одна не появится.*через 30 мин задача ждёт вас\./)).toBeInTheDocument();
  });

  it("says why a head is merged without CI: no CI checks configured (KIN-436)", async () => {
    const pr = { repository: "acme/app", branch: "feature/t1--s1", headSha: "bbbbbbbbbbbb", state: "open", number: 7,
      url: "https://github.com/acme/app/pull/7", base: "dev", ci: "pending", ciRound: 0, ciMaxRounds: 3,
      ciNoChecksSince: "2026-11-24T10:06:00Z", ciNoChecksBlockMinutes: 30, ciNoChecksMergeMinutes: 3, ciWaived: true,
      ciWaivedReason: "no_ci_checks", updatedAt: "2026-11-24T10:06:00Z" } as const;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ pullRequests: [pr] }))),
      http.get("/api/approvals", () => json([])),
    );
    const { unmount } = await renderApp("/tasks/t1?tab=steps");
    let prs = await screen.findByRole("region", { name: "Pull requests" });
    expect(within(prs).getByText(/^No CI checks configured: this commit is merged like after a passed CI\./)).toBeInTheDocument();
    unmount();
    await renderApp("/tasks/t1?tab=steps", "ru");
    prs = await screen.findByRole("region", { name: "Пул-реквесты" });
    expect(within(prs).getByText(/^Проверки CI не настроены: коммит сливается, как после пройденного CI\./)).toBeInTheDocument();
  });

  it("names the pull requests in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ pullRequests: [{ repository: "acme/app", branch: "feature/t1--s1",
        headSha: "bbbbbbbbbbbb", state: "opening", updatedAt: "2026-11-24T10:06:00Z" }] }))),
      http.get("/api/approvals", () => json([])),
    );
    await renderApp("/tasks/t1?tab=steps", "ru");
    const prs = await screen.findByRole("region", { name: "Пул-реквесты" });
    expect(within(prs).getByText("Пул-реквест открывается…")).toBeInTheDocument();
  });

  it("shows the YouTrack write-back awaiting publication and the documentation decision (KIN-38)", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "COMPLETED", youtrackIssue: "KIN-7" },
        publication: { pending: 2, failed: 0, published: 3, lastError: "http_503" },
        docs: { status: "updated", articles: [{ article: "KIN-A-19", section: "KIN-38" }], rejected: ["KIN-A-12"] } }))),
      http.get("/api/approvals", () => json([])),
    );
    const { container } = await renderApp("/tasks/t1?tab=details");
    const details = await screen.findByRole("region", { name: "Details" });
    expect(within(details).getByText(/Awaiting publication to YouTrack \(2\)/)).toBeInTheDocument();
    expect(within(details).getByText(/YouTrack unavailable: http_503/)).toBeInTheDocument();
    const docs = screen.getByRole("region", { name: "Knowledge Base" });
    expect(within(docs).getByText("KIN-A-19")).toBeInTheDocument();
    expect(within(docs).getByText(/KIN-38/)).toBeInTheDocument();
    expect(within(docs).getByText(/Not written \(outside the approved scope\): KIN-A-12/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows a failed write-back and DOCS_NOT_APPLICABLE with its reason in Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "COMPLETED", youtrackIssue: "KIN-7" },
        publication: { pending: 0, failed: 1, published: 2, lastError: "conflict" },
        docs: { status: "not_applicable", reason: "внутренний рефакторинг", articles: [], rejected: [] } }))),
      http.get("/api/approvals", () => json([])),
    );
    await renderApp("/tasks/t1?tab=details", "ru");
    const details = await screen.findByRole("region", { name: "Сведения" });
    expect(within(details).getByText(/Не опубликовано в YouTrack \(1\)/)).toBeInTheDocument();
    expect(within(details).getByText(/статья изменилась во время записи/)).toBeInTheDocument();
    const docs = screen.getByRole("region", { name: "База знаний" });
    expect(within(docs).getByText(/DOCS_NOT_APPLICABLE — внутренний рефакторинг/)).toBeInTheDocument();
  });

  it("counts writes skipped as superseded by newer ones (KIN-117) in English and Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "COMPLETED", youtrackIssue: "KIN-7" },
        publication: { pending: 0, failed: 0, published: 2, superseded: 1 } }))),
      http.get("/api/approvals", () => json([])),
    );
    const { unmount, container } = await renderApp("/tasks/t1?tab=details");
    const details = await screen.findByRole("region", { name: "Details" });
    expect(within(details).getByText("Published to YouTrack")).toBeInTheDocument();
    expect(within(details).getByText(/Outdated writes skipped: 1 \(newer ones replaced them\)/)).toBeInTheDocument();
    await expectAccessible(container);
    unmount();
    await renderApp("/tasks/t1?tab=details", "ru");
    const ru = await screen.findByRole("region", { name: "Сведения" });
    expect(within(ru).getByText(/Пропущено устаревших записей: 1 — их заменили более новые/)).toBeInTheDocument();
  });

  it("names a write whose delivery died outside the write-back (KIN-108) in English and Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "COMPLETED", youtrackIssue: "KIN-7" },
        publication: { pending: 0, failed: 1, published: 2, lastError: "dead" } }))),
      http.get("/api/approvals", () => json([])),
    );
    const { unmount } = await renderApp("/tasks/t1?tab=details");
    const details = await screen.findByRole("region", { name: "Details" });
    expect(within(details).getByText(/delivery stopped by an internal error/)).toBeInTheDocument();
    unmount();
    await renderApp("/tasks/t1?tab=details", "ru");
    const ru = await screen.findByRole("region", { name: "Сведения" });
    expect(within(ru).getByText(/доставка прервана внутренней ошибкой/)).toBeInTheDocument();
  });

  it.each([
    ["other_project", "the article is not in the YouTrack project linked to this project, so it was not written", "статья не из проекта YouTrack, привязанного к этому проекту, запись в неё не выполнена"],
    ["invalid_section", "the section heading is empty, too long or looks like a secret, so the section was not written", "заголовок раздела пуст, слишком длинный или похож на секрет, раздел не записан"],
  ])("says in words why a Knowledge Base section was refused (%s, KIN-635) in English and Russian", async (lastError, en, ruText) => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "COMPLETED", youtrackIssue: "KIN-7" },
        publication: { pending: 0, failed: 1, published: 2, lastError } }))),
      http.get("/api/approvals", () => json([])),
    );
    const { unmount } = await renderApp("/tasks/t1?tab=details");
    const details = await screen.findByRole("region", { name: "Details" });
    expect(within(details).getByText(new RegExp(en))).toBeInTheDocument();
    expect(within(details).queryByText(new RegExp(lastError))).not.toBeInTheDocument();
    unmount();
    await renderApp("/tasks/t1?tab=details", "ru");
    const ru = await screen.findByRole("region", { name: "Сведения" });
    expect(within(ru).getByText(new RegExp(ruText))).toBeInTheDocument();
  });

  it("cancels after naming the task, and retries a failed task (Owner / project admin only)", async () => {
    let state: TaskDetail["task"]["state"] = "RUNNING";
    let cancelBody: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state } }))),
      http.post("/api/tasks/t1/cancel", async ({ request }) => {
        cancelBody = await request.json();
        state = "FAILED"; // then retry it
        return json(detail({ task: { ...detail().task, state } }));
      }),
      http.post("/api/tasks/t1/retry", () => {
        state = "READY";
        return json(detail({ task: { ...detail().task, state, planRevision: 2 } }));
      }),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    expect(screen.queryByRole("button", { name: "Retry task" })).not.toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Cancel task" }));
    const dialog = screen.getByRole("alertdialog", { name: "Cancel “Add login”?" });
    await user.click(within(dialog).getByRole("button", { name: "Cancel task" }));
    await expectStatus("Task cancelled.");
    expect(cancelBody).toEqual({ reason: "Cancelled in the web UI" });
    await user.click(await screen.findByRole("button", { name: "Retry task" }));
    await expectStatus("Task planned again.");
  });

  it("plans a new task with the mock planner; members see no actions", async () => {
    let scenario: unknown;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail({ task: { ...detail().task, state: "CREATED", planRevision: 0 }, revision: null, execution: null,
        time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false } }))),
      http.post("/api/tasks/t1/mock-run", async ({ request }) => {
        scenario = await request.json();
        return json(detail({ task: { ...detail().task, state: "READY" } }), 202);
      }),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Demo" })); // a developer build
    const dialog = await screen.findByRole("alertdialog");
    await user.selectOptions(within(dialog).getByLabelText("How the run goes"), "Flaky step, then a retry");
    await user.click(within(dialog).getByRole("button", { name: "Run the demo" }));
    await expectStatus("Plan created; the task starts when a machine is free.");
    expect(scenario).toEqual({ scenario: "flaky" });
  });

  it("hides actions and approvals from members and says when a task is not found", async () => {
    server.use(
      http.get("/api/auth/me", () => json(member)),
      http.get("/api/projects", () => json([{ ...alpha, myRole: "member" }])),
      http.get("/api/tasks/t1", () => json(detail({ canManage: false, task: { ...detail().task, state: "RUNNING" } }))),
      http.get("/api/tasks/nope", () => apiError(404, "not_found")),
    );
    const { unmount } = await renderApp("/tasks/t1?tab=steps");
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "More actions" })).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Approvals" })).not.toBeInTheDocument();
    await userEvent.setup().click(within(screen.getByRole("list", { name: "Attempts of step backend" })).getByText("Attempt 1"));
    expect(screen.getByText("runner").tagName).toBe("CODE"); // machine pages are Owner-only
    unmount();
    await renderApp("/tasks/nope");
    expect(await screen.findByRole("heading", { level: 1, name: "Task not found" })).toBeInTheDocument();
  });
});

describe("Telegram deep link", () => {
  it("opens the task page from a task notification (startapp=task_<id>)", async () => {
    const launch: TelegramLaunch = { initData: "query_id=x&hash=abc", startParam: "task_t1", languageCode: "en" };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail())),
    );
    await renderApp("/", "en", launch);
    expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
  });

  // KIN-145: the notification opens the task with its plan chat, scrolled to the latest message, which gets focus.
  const chat = {
    messages: [
      { id: "m1", role: "user", author: "u1", planRevision: 1, text: "Split the API step", status: "ANSWERED",
        createdAt: "2026-11-24T10:01:00Z", updatedAt: "2026-11-24T10:01:00Z" },
      { id: "m2", role: "assistant", author: "", planRevision: 1, text: "Done: two steps now.", status: "ANSWERED",
        createdAt: "2026-11-24T10:02:00Z", updatedAt: "2026-11-24T10:02:00Z" },
    ],
    limits: { maxMessageChars: 4000, maxMessagesPerPlan: 20, maxMessagesPerHour: 30, answerTimeoutSec: 600 },
    canWrite: true, inFlight: false, used: 1, hasSession: true,
  };

  async function withScroll(run: (scrolled: Element[]) => Promise<void>) {
    const scrolled: Element[] = [];
    const before = Object.getOwnPropertyDescriptor(Element.prototype, "scrollIntoView");
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this);
    };
    try {
      await run(scrolled);
    } finally {
      if (before) Object.defineProperty(Element.prototype, "scrollIntoView", before);
      else delete (Element.prototype as { scrollIntoView?: unknown }).scrollIntoView;
    }
  }

  it("opens the task's chat after the Mini App sign-in", async () => {
    await withScroll(async (scrolled) => {
      const launch: TelegramLaunch = { initData: "query_id=x&hash=abc", startParam: "task_t1", languageCode: "en" };
      server.use(
        http.get("/api/auth/me", () => json(owner)),
        http.get("/api/projects", () => json([alpha])),
        http.get("/api/approvals", () => json([])),
        http.get("/api/tasks/t1", () => json(detail())),
        http.get("/api/tasks/t1/discussion", () => json(chat)),
      );
      const { container } = await renderApp("/", "en", launch);
      expect(await screen.findByText("Done: two steps now.", {}, { timeout: 15_000 })).toBeInTheDocument();
      const chatTab = screen.getByRole("region", { name: "Task chat" });
      await waitFor(() => expect(chatTab).toHaveFocus());
      expect(scrolled).toContain(chatTab);
      await expectAccessible(container);
    });
  });

  it("opens the chat of a task without a plan too", async () => {
    await withScroll(async () => {
      const launch: TelegramLaunch = { initData: "query_id=x&hash=abc", startParam: "task_t1", languageCode: "en" };
      server.use(
        http.get("/api/auth/me", () => json(owner)),
        http.get("/api/projects", () => json([alpha])),
        http.get("/api/approvals", () => json([])),
        http.get("/api/tasks/t1", () => json(detail({ revision: null }))),
      );
      await renderApp("/", "en", launch);
      await waitFor(() => expect(screen.getByRole("region", { name: "Task chat" })).toHaveFocus(), { timeout: 15_000 });
    });
  });

  it("shows a friendly not-found page for an unknown or foreign task", async () => {
    for (const [id, res] of [["nope", () => apiError(404, "not_found")], ["theirs", () => apiError(403, "forbidden")]] as const) {
      const launch: TelegramLaunch = { initData: "query_id=x&hash=abc", startParam: `task_${id}`, languageCode: "en" };
      server.use(http.get("/api/auth/me", () => json(member)), http.get(`/api/tasks/${id}`, res));
      const { container, unmount } = await renderApp("/", "en", launch);
      expect(await screen.findByRole("heading", { level: 1, name: "Task not found" })).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Open the task list" })).toHaveAttribute("href", "/tasks");
      await expectAccessible(container);
      unmount();
    }
  });

  it("opens the same view from the web link after signing in (return-to kept)", async () => {
    await withScroll(async () => {
      let signedIn = false;
      server.use(
        http.post("/api/auth/login", () => {
          signedIn = true;
          return json({ user: owner });
        }),
        http.get("/api/auth/me", () => (signedIn ? json(owner) : apiError(401, "unauthenticated"))),
        http.get("/api/projects", () => json([alpha])),
        http.get("/api/approvals", () => json([])),
        http.get("/api/tasks/t1", () => json(detail())),
        http.get("/api/tasks/t1/discussion", () => json(chat)),
      );
      await renderApp("/tasks/t1#chat");
      const user = userEvent.setup();
      expect(await screen.findByRole("heading", { level: 1, name: "Sign in" })).toBeInTheDocument();
      await fill(user, screen.getByLabelText("Login"), "owner");
      await fill(user, screen.getByLabelText("Password"), "correct horse battery");
      await user.click(screen.getByRole("button", { name: "Sign in" }));
      expect(await screen.findByRole("heading", { level: 1, name: "Add login" })).toBeInTheDocument();
      expect(await screen.findByRole("tab", { name: "Task chat" })).toHaveAttribute("aria-selected", "true");
      expect(await screen.findByText("Done: two steps now.", {}, { timeout: 15_000 })).toBeInTheDocument();
    });
  });
});

describe("stages", () => {
  it("groups steps by dependency depth", () => {
    const s = (key: string, dependsOn: string[] = []) => step({ id: key, key, dependsOn });
    const got = stages([s("a"), s("b", ["a"]), s("c"), s("d", ["b", "c"])]).map((g) => g.map((x) => x.key));
    expect(got).toEqual([["a", "c"], ["b"], ["d"]]);
  });
});

describe("attempt workspace", () => {
  const sha = (c: string) => c.repeat(40);
  const ws: AttemptWorkspace = {
    prepared: {
      at: "2026-11-24T10:01:00Z", repository: "acme/app", branch: "feature/t1--s1", base: "dev", baseSha: sha("b"),
      instructions: [
        { path: "AGENTS.md", sha256: "a".repeat(64), size: 2048 },
        { path: "<img src=x onerror=alert(1)>/CLAUDE.md", sha256: "c".repeat(64), size: 10, symlink: true },
        { path: ".claude/rules/old.md", sha256: "d".repeat(64), size: 5 },
      ],
      reads: [
        { repository: "acme/lib", branch: "dev", sha: sha("9"), leftOut: 3 },
        { repository: "acme/huge", missing: "too_large" },
        { repository: "acme/odd", missing: "from-the-future" },
      ],
    },
    changes: {
      at: "2026-11-24T10:01:40Z", branch: "feature/t1--s1", baseSha: sha("b"), headSha: sha("e"),
      files: [
        { path: "api/login.go", status: "A" },
        { path: "api/server.go", status: "M" },
        { path: "AGENTS.md", status: "M" },
        { path: "legacy.go", status: "D" },
      ],
      filesTotal: 6, truncated: true,
      instructionsChanged: [
        { path: "AGENTS.md", before: "a".repeat(64), after: "f".repeat(64) },
        { path: ".claude/rules/old.md", before: "d".repeat(64) },
        { path: ".claude/skills/new/SKILL.md", after: "9".repeat(64) },
      ],
    },
  };

  it("shows the branch, base and head commits, instruction files with changes marked, and changed files with counts", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail())),
      http.get("/api/tasks/t1/steps/s1/attempts/2/workspace", () => json(ws)),
    );
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByText("API · attempt 2"));
    const facts = await screen.findByRole("region", { name: "Workspace of attempt 2" });
    expect(within(facts).getByText("feature/t1--s1")).toBeInTheDocument();
    expect(within(facts).getByText("dev")).toBeInTheDocument();
    expect(within(facts).getByText("bbbbbbbbbbbb")).toBeInTheDocument();
    expect(within(facts).getByText("eeeeeeeeeeee")).toBeInTheDocument();

    const instr = screen.getByRole("table", { name: "Instruction files of attempt 2" });
    const rows = within(instr).getAllByRole("row");
    expect(rows).toHaveLength(5); // header + 3 prepared + 1 added during the attempt
    expect(within(instr).getByText("<img src=x onerror=alert(1)>/CLAUDE.md")).toBeInTheDocument(); // text, not markup
    expect(instr.querySelector("img")).toBeNull();
    expect(within(instr).getByText("Symlink")).toBeInTheDocument();
    expect(within(instr).getByText("2 kB")).toBeInTheDocument();
    const agents = within(instr).getByText("AGENTS.md").closest("tr");
    expect(agents).toHaveTextContent("aaaaaaaaaaaa");
    expect(agents).toHaveTextContent("Changed during the attempt");
    expect(within(instr).getByText(".claude/rules/old.md").closest("tr")).toHaveTextContent("Removed during the attempt");
    expect(within(instr).getByText(".claude/skills/new/SKILL.md").closest("tr")).toHaveTextContent("Added during the attempt");

    const reads = within(screen.getByRole("list", { name: "Other repositories of attempt 2" })).getAllByRole("listitem"); // KIN-329
    expect(reads.map((r) => r.textContent)).toEqual([
      "acme/lib dev, commit 999999999999 · left out: 3", "acme/huge Not given: too large", "acme/odd Not given: could not be copied"]);

    const changed = screen.getByRole("list", { name: "Changed files of attempt 2" });
    expect(within(changed).getAllByRole("listitem")).toHaveLength(4);
    expect(within(changed).getByText("legacy.go").closest("li")).toHaveTextContent("Deleted");
    expect(screen.getByText("1 added · 2 modified · 1 deleted")).toBeInTheDocument();
    expect(screen.getByText("Showing 4 of 6 changed files.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("is translated to Russian and explains an attempt without a workspace", async () => {
    server.use(
      http.get("/api/auth/me", () => json(member)),
      http.get("/api/projects", () => json([{ ...alpha, myRole: "member" }])),
      http.get("/api/tasks/t1", () => json(detail({ canManage: false }))),
      http.get("/api/tasks/t1/steps/s1/attempts/1/workspace", () => json<AttemptWorkspace>({ prepared: null, changes: null })),
      http.get("/api/tasks/t1/steps/s1/attempts/2/workspace", () =>
        json<AttemptWorkspace>({ prepared: { ...ws.prepared!, instructions: [] }, changes: null })),
    );
    const { container } = await renderApp("/tasks/t1", "ru");
    const user = userEvent.setup();
    await user.click(await screen.findByText("API · попытка 1"));
    expect(await screen.findByText(/Машина не сообщила о рабочем каталоге/)).toBeInTheDocument();
    await user.click(screen.getByText("API · попытка 2"));
    expect(await screen.findByText("Файлы инструкций в репозитории не найдены.")).toBeInTheDocument();
    expect(screen.getByText("Машина не сообщила об изменённых файлах.")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says what failed and retries", async () => {
    let fail = true;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(detail())),
      http.get("/api/tasks/t1/steps/s1/attempts/2/workspace", () => (fail ? apiError(500, "internal") : json(ws))),
    );
    await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByText("API · attempt 2"));
    const retry = await screen.findByRole("button", { name: /try again/i });
    fail = false;
    await user.click(retry);
    expect(await screen.findByRole("table", { name: "Instruction files of attempt 2" })).toBeInTheDocument();
  });
});

describe("Planner (KIN-34)", () => {
  const run = (over: Partial<PlanningRun> = {}): PlanningRun => ({
    id: "R1", state: "QUEUED", stepId: "planner_R1", attempt: 1, used: 1, maxAttempts: 2, agent: "claude", model: "opus",
    runnerId: "r1", hasSession: true, notBefore: null, feedback: "invalid steps[0].repository: repository_not_in_project",
    revision: 0, issueText: true, articles: ["KIN-A-15"], createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:01:00Z",
    ...over,
  });
  const planned = detail({
    task: { ...detail().task, state: "AWAITING_APPROVAL", planRevision: 1 },
    revision: { ...detail().revision!, risk: "L2", createdBy: "planner/claude", maxParallel: 2,
      steps: [
        { key: "api", title: "Login endpoint", repository: "acme/app", role: "implementer", scope: ["internal/login/**"],
          dependsOn: [], capabilities: ["go"] },
        { key: "review", title: "Review", repository: "acme/app", role: "reviewer", scope: [], dependsOn: ["api"], capabilities: [] },
      ],
      contracts: [], migrations: ["0026 sessions table"], tests: ["login e2e"], docs: [] },
    planning: run({ state: "SUCCEEDED", revision: 1, used: 0, feedback: undefined }),
    execution: null,
  });

  it("starts the planner, shows a refused answer, then the plan's steps, scope and impact", async () => {
    let current = detail({ task: { ...detail().task, state: "CREATED", planRevision: 0 }, revision: null, execution: null,
      time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false } });
    let posted = 0;
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(current)),
      http.post("/api/tasks/t1/plan", () => {
        posted++;
        current = detail({ ...current, task: { ...current.task, state: "ANALYZING" }, planning: run() });
        return json(current, 202);
      }),
    );
    const { container } = await renderApp("/tasks/t1");
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Make a plan" }));
    await expectStatus("The planner is reading the task.");
    expect(posted).toBe(1);
    await user.click(screen.getByRole("tab", { name: "Plan" }));
    const planner = await screen.findByRole("region", { name: "Planner" });
    expect(within(planner).getByText("Waiting for a machine")).toBeInTheDocument();
    expect(within(planner).getByText(/repository_not_in_project/)).toBeInTheDocument();
    expect(within(planner).getByText("issue text · articles KIN-A-15")).toBeInTheDocument();
    expect(within(planner).getByText("1 of 2")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Make a plan" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("says which capabilities the platform left out of the plan (KIN-405)", async () => {
    const dropped = detail({ ...planned, revision: { ...planned.revision!, droppedCapabilities: [{ step: "api", capability: "rust" }] } });
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(dropped)),
    );
    await renderApp("/tasks/t1?tab=plan", "ru");
    // KIN-406: the left-out tool stands marked among the step's tools.
    const chip = (await screen.findByText("rust: убран, ни одна машина его не сообщает")).closest(".chip");
    expect(chip).toHaveClass("chip-missing");
  });

  // KIN-406 criteria 4-5: the running plan shows each step's state; a step waiting for a machine names the tool no
  // machine has (KIN-405's blocker), and that tool's chip is marked.
  it("shows each step's live state and marks a tool no machine has", async () => {
    const running = detail({
      ...planned,
      task: { ...planned.task, state: "RUNNING" },
      execution: { ...detail().execution!, state: "RUNNING", finishedAt: null,
        steps: [step({ key: "api", state: "WAITING", waitReason: "runner" }), step({ id: "s2", key: "review", title: "Review", dependsOn: ["api"], state: "PENDING" })] },
    });
    const noTool: Blocker = { id: "b1", kind: "no_runner", title: "Add login", projectId: "p1", projectName: "Alpha", taskId: "t1",
      taskState: "RUNNING", stepKey: "api", since: "2026-11-24T10:00:00Z", impact: 1, who: { kind: "owner" }, action: "install_tool",
      where: { href: "/runners" }, actionable: true, mine: true, missingTools: ["go"],
      lackingRunners: [{ id: "r7", name: "build-box", missing: ["go"], os: "linux", wsl: true }] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(running)),
      http.get("/api/blockers", () => json({ generatedAt: "2026-12-12T09:00:00Z", blockers: [noTool], summary: { total: 1, mine: 1, byKind: {}, byWho: {} }, truncated: false })),
    );
    const { container } = await renderApp("/tasks/t1?tab=plan");
    const steps = await screen.findByRole("list", { name: "Steps in order" });
    expect(await within(steps).findByText("Waiting for a machine: no machine of this project has go")).toBeInTheDocument();
    expect(within(steps).getByText("go: no machine has it").closest(".chip")).toHaveClass("chip-missing");
    expect(within(steps).getByText("Not started")).toBeInTheDocument();
    // The install commands of the blockers page, for the machines without it, one fold away.
    await userEvent.setup().click(within(steps).getByText("How to install it"));
    expect(within(steps).getByRole("link", { name: "build-box" })).toHaveAttribute("href", "/runners/r7");
    expect([...steps.querySelectorAll(".cli-command code")].map((c) => c.textContent)).toContain("sudo apt-get install -y golang-go");
    await expectAccessible(container);
  });

  // KIN-406 review of #455: what a blocker says about a step's tools, read the way the step is now.
  describe("tools in a step's way (review)", () => {
    const runningWith = (steps: Step[]) => detail({
      ...planned,
      task: { ...planned.task, state: "RUNNING" },
      execution: { ...detail().execution!, state: "RUNNING", finishedAt: null, steps },
    });
    const noRunner = (over: Partial<Blocker>): Blocker => ({ id: "b1", kind: "no_runner", title: "Add login", projectId: "p1",
      projectName: "Alpha", taskId: "t1", taskState: "RUNNING", stepKey: "api", since: "2026-11-24T10:00:00Z", impact: 1,
      who: { kind: "owner" }, action: "install_tool", where: { href: "/runners" }, actionable: true, mine: true, missingTools: ["go"], ...over });
    const serve = (d: TaskDetail, blockers: Blocker[], me: Me = owner) =>
      server.use(
        http.get("/api/auth/me", () => json(me)),
        http.get("/api/projects", () => json([alpha])),
        http.get("/api/approvals", () => json([])),
        http.get("/api/tasks/t1", () => json(d)),
        http.get("/api/blockers", () => json({ generatedAt: "2026-12-12T09:00:00Z", blockers, summary: { total: blockers.length, mine: 0, byKind: {}, byWho: {} }, truncated: false })),
      );

    it.each([["SUCCEEDED", "Succeeded"], ["RUNNING", "Running"]] as const)("ignores a stale blocker of a %s step", async (state, word) => {
      serve(runningWith([step({ key: "api", state })]), [noRunner({})]);
      await renderApp("/tasks/t1?tab=plan");
      const steps = await screen.findByRole("list", { name: "Steps in order" });
      expect(await within(steps).findByText(word)).toBeInTheDocument();
      expect(within(steps).getByText("go").closest(".chip")).not.toHaveClass("chip-missing");
      expect(within(steps).queryByText(/no machine has it/)).not.toBeInTheDocument();
      expect(within(steps).queryByText("How to install it")).not.toBeInTheDocument();
    });

    it("merges two blockers of one step: every tool, every machine, one install help", async () => {
      serve(runningWith([step({ key: "api", state: "WAITING", waitReason: "runner" })]), [
        noRunner({ id: "b1", missingTools: ["go"], lackingRunners: [{ id: "r7", name: "build-box", missing: ["go"], os: "linux" }] }),
        noRunner({ id: "b2", missingTools: ["make"], lackingRunners: [{ id: "r7", name: "build-box", missing: ["make"], os: "linux" }, { id: "r8", name: "mac-mini", missing: ["make"], os: "darwin" }] }),
      ]);
      await renderApp("/tasks/t1?tab=plan");
      const steps = await screen.findByRole("list", { name: "Steps in order" });
      expect(await within(steps).findByText("Waiting for a machine: no machine of this project has go, make")).toBeInTheDocument();
      expect(within(steps).getAllByText("How to install it")).toHaveLength(1);
      await userEvent.setup().click(within(steps).getByText("How to install it"));
      expect(within(steps).getByText(/build-box/).closest("li")).toHaveTextContent("build-box: go, make");
      expect(within(steps).getByRole("link", { name: "mac-mini" })).toBeInTheDocument();
    });

    it("names a pinned machine without a name in words, never by its id in a sentence", async () => {
      serve(runningWith([step({ key: "api", state: "WAITING", waitReason: "runner" })]),
        [noRunner({ runnerId: "r7", lackingRunners: [{ id: "r7", missing: ["go"] }] })], member);
      await renderApp("/tasks/t1?tab=plan");
      expect(await screen.findByText("Waiting for a machine: the machine that holds this step's work lacks go")).toBeInTheDocument();
      expect(screen.getByText("go: missing on the machine that holds this step")).toBeInTheDocument();
      expect(document.body.textContent).not.toMatch(/holds this step's work but|missing on r7/);
    });

    it("lists a left-out tool of a step the plan does not have", async () => {
      serve(detail({ ...planned, revision: { ...planned.revision!, droppedCapabilities: [{ step: "api", capability: "rust" }, { step: "gone", capability: "zig" }] } }), []);
      await renderApp("/tasks/t1?tab=plan");
      expect(await screen.findByText("rust: left out, no machine can report it")).toBeInTheDocument();
      expect(screen.getByText("Left out by the platform")).toBeInTheDocument();
      expect(screen.getByText("zig for step gone: no machine can report this tool")).toBeInTheDocument();
      expect(screen.queryByText(/rust for step api/)).not.toBeInTheDocument();
    });
  });

  it("names the machine a pinned step waits for (KIN-405 pinned-runner reason)", async () => {
    const running = detail({
      ...planned,
      task: { ...planned.task, state: "RUNNING" },
      execution: { ...detail().execution!, state: "RUNNING", finishedAt: null, steps: [step({ key: "api", state: "WAITING", waitReason: "runner" })] },
    });
    const pinned: Blocker = { id: "b2", kind: "no_runner", title: "Add login", projectId: "p1", projectName: "Alpha", taskId: "t1",
      taskState: "RUNNING", stepKey: "api", runnerId: "r7", since: "2026-11-24T10:00:00Z", impact: 1, who: { kind: "owner" },
      action: "install_tool", where: { href: "/runners/r7" }, actionable: true, mine: true, missingTools: ["go"],
      lackingRunners: [{ id: "r7", name: "build-box", missing: ["go"], os: "darwin" }] };
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(running)),
      http.get("/api/blockers", () => json({ generatedAt: "2026-12-12T09:00:00Z", blockers: [pinned], summary: { total: 1, mine: 1, byKind: {}, byWho: {} }, truncated: false })),
    );
    await renderApp("/tasks/t1?tab=plan");
    expect(await screen.findByText("Waiting for a machine: build-box holds this step's work but lacks go")).toBeInTheDocument();
    expect(screen.getByText("go: missing on build-box")).toBeInTheDocument();
  });

  it("shows the plan revision with steps by role and scope, and offers a replan", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(planned)),
    );
    const { container } = await renderApp("/tasks/t1?tab=plan");
    // KIN-406: the readable plan view, steps in the order they run.
    const steps = await screen.findByRole("list", { name: "Steps in order" });
    expect(screen.getByText("Up to 2 steps at once")).toBeInTheDocument();
    expect(within(steps).getByText("internal/login/**")).toBeInTheDocument();
    expect(within(steps).getByText(/Reviewer/)).toBeInTheDocument();
    expect(within(steps).getByText("Nothing (review only)")).toBeInTheDocument();
    expect(screen.getByText("0026 sessions table")).toBeInTheDocument();
    expect(screen.getByText("Plan created")).toBeInTheDocument();
    expect(screen.getByText("The planner's session is kept: the plan discussion continues it.")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    expect(screen.getByRole("menuitem", { name: "Make a new plan" })).toBeInTheDocument();
  });

  it("is translated to Russian", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/projects", () => json([alpha])),
      http.get("/api/approvals", () => json([])),
      http.get("/api/tasks/t1", () => json(planned)),
    );
    const { container } = await renderApp("/tasks/t1?tab=plan", "ru");
    expect(await screen.findByRole("region", { name: "Планировщик" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Шаги по порядку" })).toBeInTheDocument();
    expect(screen.getByText("До 2 шагов одновременно")).toBeInTheDocument();
    await expectAccessible(container);
    await userEvent.click(screen.getByRole("button", { name: "Другие действия" }));
    expect(screen.getByRole("menuitem", { name: "Составить новый план" })).toBeInTheDocument();
  });
});
