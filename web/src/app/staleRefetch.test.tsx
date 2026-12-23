// KIN-574: a failed background read keeps the screen, what was typed and the focus, with one "may be out of date" notice.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Board, Project, TaskDetail, TaskList } from "../api/types";
import { boardFixture } from "../features/tracker/board/fixtures";
import { apiError, json, owner, server } from "../test/msw";
import { expectAccessible, renderApp } from "../test/render";
import { stubViewport } from "../test/viewport";

vi.mock("../features/demo/build", () => ({ devBuild: vi.fn<() => boolean>(() => true) }));

const at = "2026-12-22T10:00:00Z";
const project: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: at };
const task = {
  task: { id: "t1", projectId: "p1", title: "Add billing", state: "RUNNING", planRevision: 1, createdAt: at, updatedAt: at },
  revision: null, planning: null, canManage: true, canMergeWithoutCI: false, pullRequests: [], execution: null,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
} as unknown as TaskDetail;
const done = { ...task, task: { ...task.task, state: "COMPLETED" } } as TaskDetail;
const list: TaskList = {
  tasks: [{ ...task.task, state: "RUNNING", time: task.time }],
  total: { ms: 0, status: "complete" },
};

const telegram = { configured: false, botUsername: "", appShortName: "", tokenSet: false, updatedAt: null };

/** The app's own query options (main.tsx), without the wait before the one retry. */
const QUERIES = { staleTime: 30_000, refetchOnWindowFocus: true, retry: 1, retryDelay: 0 };

/** Every read answers, until `fail(path, status)`: then that path answers the status. Reads are counted by path. */
function serve(detail: TaskDetail = done, approvals: unknown[] = []) {
  const failing = new Map<string, number>();
  const reads = new Map<string, number>();
  let held: Promise<void> | undefined;
  const read = (path: string, body: () => unknown) =>
    http.get(path, async () => {
      await held;
      reads.set(path, (reads.get(path) ?? 0) + 1);
      const status = failing.get(path);
      if (!status) return json(body() as object);
      if (status === -1) return HttpResponse.error();
      return apiError(status, { 401: "unauthenticated", 403: "forbidden", 404: "not_found" }[status] ?? "internal");
    });
  server.use(
    read("/api/setup/status", () => ({ setupRequired: false })),
    read("/api/auth/session", () => ({ authenticated: true, user: owner })),
    read("/api/tasks/t1", () => detail),
    read("/api/tasks", () => list),
    read("/api/approvals", () => approvals),
    read("/api/approvals/a1", () => ({ approval: approvals[0], revision: { plan: { summary: "Billing" } } })),
    read("/api/tasks/t1/notes", () => ({ canWrite: true, maxMessageChars: 1000, notes: [] })),
    read("/api/projects", () => [project]),
    read("/api/projects/p1", () => project),
    read("/api/projects/p1/members", () => [{ userId: "u2", login: "bob", role: "member" }]),
    read("/api/projects/p1/board", (): Board => boardFixture()),
    read("/api/projects/p1/integrations", () => ({ projectId: "p1", youtrackProject: "KIN", repositories: [
      { id: "r1", owner: "acme", name: "web", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main"], createdAt: at, updatedAt: at },
    ] })),
    read("/api/projects/p1/youtrack", () => ({ connected: true, status: "ok", lastPolledAt: null, recent: [],
      binding: { shortName: "KIN", triggerTag: "agent", autoPlan: false, states: {} } })),
    read("/api/telegram/settings", () => telegram),
    read("/api/setup/guide", () => ({ publicUrl: "https://k.example", dismissed: true, repository: null })),
  );
  return {
    fail: (path: string, status = 500) => failing.set(path, status),
    heal: () => failing.clear(),
    /** No read answers until the returned function is called. */
    hold: () => {
      let release = () => {};
      held = new Promise<void>((r) => (release = r));
      return () => {
        held = undefined;
        release();
      };
    },
    reads: (path: string) => reads.get(path) ?? 0,
  };
}

/** The stack of notices lets the pointer through and its buttons take it back in the stylesheet, which jsdom has not. */
const press = (el: HTMLElement) => userEvent.setup({ pointerEventsCheck: 0 }).click(el);
const notice = () => screen.queryByText("This may be out of date");
const refetch = (client: Awaited<ReturnType<typeof renderApp>>["client"]) => act(() => client.invalidateQueries());

let restore = () => {};
afterEach(() => {
  restore();
  restore = () => {};
  localStorage.clear();
  sessionStorage.clear();
});

interface Case {
  name: string;
  route: string;
  width: number;
  failing: string;
  /** Opens or finds the field on the loaded screen. */
  field: () => Promise<HTMLElement>;
  /** Something read from the server that stays on the screen. */
  shown: string;
}

const find = <T,>(f: () => Promise<T>) => f;
const newTask = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "New task" }, { timeout: 15_000 }));
  return within(await screen.findByRole("dialog")).getByRole("textbox", { name: "Title" });
};

const cases: Case[] = [
  { name: "App: the session read", route: "/tasks", width: 1024, failing: "/api/auth/session", shown: "Add billing", field: find(newTask) },
  { name: "App: the setup read", route: "/tasks", width: 1024, failing: "/api/setup/status", shown: "Add billing", field: find(newTask) },
  { name: "TasksPage", route: "/tasks", width: 1024, failing: "/api/tasks", shown: "Add billing", field: find(newTask) },
  {
    name: "TaskDesk", route: "/tasks/t1", width: 1440, failing: "/api/tasks/t1", shown: "Add billing",
    field: () => screen.findByRole("textbox", { name: "Message about the task" }, { timeout: 15_000 }),
  },
  {
    name: "The task's chat as a screen", route: "/tasks/t1/talk", width: 390, failing: "/api/tasks/t1", shown: "Add billing",
    field: () => screen.findByRole("textbox", { name: "Message about the task" }, { timeout: 15_000 }),
  },
  {
    name: "ProjectPage", route: "/projects/p1/members", width: 1024, failing: "/api/projects/p1", shown: "bob",
    field: async () => {
      await userEvent.click(await screen.findByRole("button", { name: "Add member" }));
      return within(await screen.findByRole("dialog")).getByRole("textbox", { name: "Login" });
    },
  },
  {
    name: "ProjectPage: its members", route: "/projects/p1/members", width: 1024, failing: "/api/projects/p1/members", shown: "bob",
    field: async () => {
      await userEvent.click(await screen.findByRole("button", { name: "Add member" }));
      return within(await screen.findByRole("dialog")).getByRole("textbox", { name: "Login" });
    },
  },
  {
    name: "a form of its own (Telegram settings)", route: "/settings/telegram", width: 1024, failing: "/api/telegram/settings", shown: "Telegram",
    field: () => screen.findByRole("textbox", { name: "Bot username" }, { timeout: 15_000 }),
  },
  {
    name: "BoardPage: the project", route: "/projects/p1/board", width: 1024, failing: "/api/projects/p1", shown: "DEMO-1",
    field: () => screen.findByRole("searchbox", { name: "Search" }),
  },
  {
    name: "BoardPage: the board", route: "/projects/p1/board", width: 1024, failing: "/api/projects/p1/board", shown: "DEMO-1",
    field: () => screen.findByRole("searchbox", { name: "Search" }),
  },
];

describe("a failed background read (KIN-574)", () => {
  it.each(cases)("$name: keeps the screen, the typed text and the focus, and says it may be out of date", async (c) => {
    restore = stubViewport(c.width);
    sessionStorage.setItem("kindevai.shell", "ide");
    const api = serve(c.name.startsWith("Task") ? task : done);
    const { client, container } = await renderApp(c.route, "en", null, QUERIES);
    const field = await c.field();
    // The screen is whole before anybody types: a part that arrives late (its chunk) may take the focus to the heading.
    await vi.dynamicImportSettled();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    await vi.dynamicImportSettled();
    await userEvent.click(field);
    await userEvent.type(field, "half a thought");
    // The board's search is part of what it reads: the filtered read is in before anything fails.
    const first = c.failing === "/api/projects/p1/board" ? 2 : 1;
    await waitFor(() => expect(api.reads(c.failing)).toBeGreaterThanOrEqual(first));
    await waitFor(() => expect(client.isFetching()).toBe(0));
    const before = api.reads(c.failing);
    api.fail(c.failing);
    await refetch(client);

    await screen.findByRole("button", { name: "Dismiss" }); // the notices' chunk is in, past the first-load stand-in
    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(api.reads(c.failing)).toBeGreaterThan(before);
    expect(field).toBeInTheDocument();
    expect(field).toHaveValue("half a thought");
    expect(field).toHaveFocus();
    expect(container.ownerDocument.body).toHaveTextContent(c.shown);
    // One notice, announced by one status region, whatever read it and however many screens hold that read.
    expect(screen.getAllByText("This may be out of date")).toHaveLength(1);
    expect(notice()!.tagName).toBe("OUTPUT"); // implicit role=status
    // Behind a modal dialog the page is inert: the notice stands inside the dialog on top.
    expect(notice()!.closest("dialog")).toBe(document.querySelector("dialog[open]"));

    api.heal();
    await press(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(notice()).not.toBeInTheDocument());
    expect(field).toHaveValue("half a thought");
    expect(field).toHaveFocus();
  });

  it("a signed-out visitor stays on the sign-in page with what was typed, with no notice", async () => {
    const api = serve();
    server.use(http.get("/api/auth/session", () => json({ authenticated: false })));
    const { client } = await renderApp("/tasks", "en", null, QUERIES);
    const password = await screen.findByLabelText("Password");
    await userEvent.type(password, "secret");
    server.use(http.get("/api/auth/session", () => apiError(500, "internal")));
    api.fail("/api/setup/status");
    await refetch(client);
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(password).toHaveValue("secret");
    expect(password).toBeInTheDocument();
    expect(notice()).not.toBeInTheDocument();
  });

  it("keeps the screen when the server does not answer, and reads no more by itself", async () => {
    restore = stubViewport(1440);
    sessionStorage.setItem("kindevai.shell", "ide");
    const api = serve();
    const { client, container } = await renderApp("/tasks/t1", "en", null, QUERIES);
    await screen.findByRole("heading", { level: 1, name: "Add billing" }, { timeout: 15_000 });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/tasks/t1", -1);
    await refetch(client);
    await waitFor(() => expect(notice()).toBeInTheDocument());
    await expectAccessible(container.ownerDocument.body);
    // A part of the screen that arrives late (its chunk) asks once more; after that nothing does. A loop would not stop.
    let reads = 0;
    await waitFor(async () => {
      reads = api.reads("/api/tasks/t1");
      await new Promise((r) => setTimeout(r, 300));
      expect(api.reads("/api/tasks/t1")).toBe(reads);
    }, { timeout: 15_000 });
    expect(reads).toBeLessThan(10);
  });

  it.each([
    ["/tasks", "/api/tasks"],
    ["/tasks/t1", "/api/tasks/t1"],
    ["/projects/p1", "/api/projects/p1"],
    ["/projects/p1/board", "/api/projects/p1/board"],
    ["/tasks", "/api/auth/session"],
  ])("with nothing read yet, %s shows the error as before when %s fails", async (route, path) => {
    restore = stubViewport(1024);
    const api = serve();
    api.fail(path);
    await renderApp(route, "en", null, QUERIES);
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(notice()).not.toBeInTheDocument();
  });

  it("a lost session still leads to sign-in, with nothing of the data left", async () => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/tasks", "en", null, QUERIES);
    await screen.findByText("Add billing");
    api.fail("/api/tasks", 401);
    await refetch(client);
    expect(await screen.findByLabelText("Password")).toBeInTheDocument();
    expect(screen.queryByText("Add billing")).not.toBeInTheDocument();
    expect(notice()).not.toBeInTheDocument();
  });

  it.each([
    ["/tasks/t1", "/api/tasks/t1", 404, "Task not found", "Add billing"],
    ["/tasks/t1", "/api/tasks/t1", 403, "Task not found", "Add billing"],
    ["/projects/p1", "/api/projects/p1", 404, "Project not found", "web"],
    ["/projects/p1", "/api/projects/p1", 403, "This could not be loaded", "web"],
    ["/projects/p1/board", "/api/projects/p1/board", 403, "The board could not be loaded.", "DEMO-1"],
    ["/projects/p1/members", "/api/projects/p1/members", 403, "This could not be loaded", "bob"],
  ])("%s: a read that answers %s %d takes the person out of the data", async (route, path, status, text, old) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp(route, "en", null, QUERIES);
    expect((await screen.findAllByText(old, {}, { timeout: 15_000 })).length).toBeGreaterThan(0);
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail(path, status);
    await refetch(client);
    expect((await screen.findAllByText(text)).length).toBeGreaterThan(0);
    expect(screen.queryByText(old)).not.toBeInTheDocument();
    expect(notice()).not.toBeInTheDocument();
  });

  it.each([
    ["/projects/p1", "/api/projects/p1", "Add member", "/projects/p1/members"],
    ["/projects/p1/members", "/api/projects/p1/members", "Add member", "/projects/p1/members"],
    ["/projects/p1/repositories", "/api/projects/p1/integrations", "Add repositories", "/projects/p1/repositories"],
  ])("a 403 closes the open dialog (%s, %s)", async (_, path, button, route) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp(route, "en", null, QUERIES);
    await userEvent.click(await screen.findByRole("button", { name: button }, { timeout: 15_000 }));
    await screen.findByRole("dialog");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail(path, 403);
    await refetch(client);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    // The right given back does not bring the dialog back by itself.
    api.heal();
    await refetch(client);
    await screen.findByRole("button", { name: button });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it.each([
    ["/api/projects/p1/members", "Remove bob"],
    ["/api/projects/p1", "Remove bob"],
  ])("a confirmation closed by a refused %s does not come back", async (path, button) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/members", "en", null, QUERIES);
    await userEvent.click(await screen.findByRole("button", { name: button }));
    await screen.findByRole("alertdialog");
    api.fail(path, 403);
    await refetch(client);
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    api.heal();
    await refetch(client);
    await screen.findByRole("button", { name: button });
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it.each([403, 404])("data refused with a %d does not come back with a later failure, also after a remount", async (status) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/members", "en", null, QUERIES);
    await screen.findByText("bob");
    api.fail("/api/projects/p1/members", status);
    await refetch(client);
    await waitFor(() => expect(screen.queryByText("bob")).not.toBeInTheDocument());
    await userEvent.click(screen.getByRole("tab", { name: /Repositories/ })); // the members are unmounted
    await screen.findAllByText("acme/web", { exact: false }, { timeout: 15_000 });
    api.fail("/api/projects/p1/members", 500);
    await userEvent.click(screen.getByRole("tab", { name: "Members" }));
    await screen.findByRole("alert", {}, { timeout: 15_000 });
    await refetch(client);
    await screen.findByRole("alert");
    expect(screen.queryByText("bob")).not.toBeInTheDocument();
    expect(notice()).not.toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Main" })).toBeInTheDocument(); // a refusal of one read costs no other
    api.heal();
    await refetch(client);
    expect(await screen.findByText("bob")).toBeInTheDocument();
  });

  it.each([500, -1])("a search whose read fails (%d) keeps the board that was shown, and says so", async (status) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/board", "en", null, QUERIES);
    await screen.findByText("DEMO-1");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/projects/p1/board", status);
    const search = screen.getByRole("searchbox", { name: "Search" });
    await userEvent.type(search, "zz");
    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(screen.getByText("DEMO-1")).toBeInTheDocument();
    expect(search).toHaveValue("zz");
    expect(search).toHaveFocus();
    api.heal();
    await press(screen.getByRole("button", { name: "Refresh" }));
    await waitFor(() => expect(notice()).not.toBeInTheDocument());
  });

  it("a search refused shows the refusal, and a later failure does not bring the old board back", async () => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/board", "en", null, QUERIES);
    await screen.findByText("DEMO-1");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/projects/p1/board", 403);
    await userEvent.type(screen.getByRole("searchbox", { name: "Search" }), "zz");
    await screen.findByText("The board could not be loaded.");
    api.fail("/api/projects/p1/board", 500);
    await refetch(client);
    await screen.findByText("The board could not be loaded.");
    expect(screen.queryByText("DEMO-1")).not.toBeInTheDocument();
  });

  it("one dismissal does not hide the first failure of another read", async () => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/tasks", "en", null, QUERIES);
    await screen.findByText("Add billing");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/tasks");
    await refetch(client);
    await press(await screen.findByRole("button", { name: "Dismiss" }));
    api.fail("/api/auth/session");
    await refetch(client);
    await waitFor(() => expect(notice()).toBeInTheDocument());
  });

  it.each([
    ["repositories", "/api/projects/p1/integrations", "acme/web"],
    ["tracker", "/api/projects/p1/youtrack", "Change the trigger tag"],
    ["tracker", "/api/projects/p1/integrations", "Change the YouTrack project"],
  ])("the %s tab: a refused %s leaves nothing of it", async (tab, path, old) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp(`/projects/p1/${tab}`, "en", null, QUERIES);
    const shown = () => screen.queryAllByText(old, { exact: false }).length + screen.queryAllByRole("button", { name: old }).length;
    await waitFor(() => expect(shown()).toBeGreaterThan(0), { timeout: 15_000 });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail(path, 403);
    await refetch(client);
    await waitFor(() => expect(shown()).toBe(0));
    expect(screen.getAllByRole("alert").length).toBeGreaterThan(0);
  });

  it("a refused read of the approvals takes the decision away; a failed one keeps it and says so", async () => {
    restore = stubViewport(1440);
    sessionStorage.setItem("kindevai.shell", "ide");
    const approval = { id: "a1", projectId: "p1", taskId: "t1", planRevision: 1, planHash: "h", scope: "execute", reason: "plan", paths: [],
      risk: "L2", findings: [], state: "pending", requestedAt: at, decidedAt: null };
    const api = serve({ ...task, task: { ...task.task, state: "AWAITING_APPROVAL" }, revision: { number: 1, hash: "h", summary: "Billing", steps: [] } } as unknown as TaskDetail, [approval]);
    const { client } = await renderApp("/tasks/t1", "en", null, QUERIES);
    await screen.findByRole("link", { name: "Review and decide" }, { timeout: 15_000 });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/approvals", 500);
    await refetch(client);
    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(screen.getByRole("link", { name: "Review and decide" })).toBeInTheDocument();
    api.fail("/api/approvals", 403);
    await refetch(client);
    await waitFor(() => expect(screen.queryByRole("link", { name: "Review and decide" })).not.toBeInTheDocument());
  });

  it("can be dismissed, and returns only for a new failure after a recovery", async () => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/tasks", "en", null, QUERIES);
    await screen.findByText("Add billing");
    api.fail("/api/tasks");
    await refetch(client);
    await press(await screen.findByRole("button", { name: "Dismiss" }));
    expect(notice()).not.toBeInTheDocument();
    await refetch(client);
    expect(notice()).not.toBeInTheDocument();
    api.heal();
    await new Promise((r) => setTimeout(r, 5));
    await refetch(client);
    api.fail("/api/tasks");
    await refetch(client);
    await waitFor(() => expect(notice()).toBeInTheDocument());
  });

  /** Starts what a poll starts, and leaves the answer on its way. */
  const poll = (client: Awaited<ReturnType<typeof renderApp>>["client"]) => act(async () => {
    void client.refetchQueries({ type: "active" });
    await new Promise((r) => setTimeout(r, 30));
  });
  async function boardRefused() {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/board", "en", null, QUERIES);
    await screen.findByText("DEMO-1");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/projects/p1/board", 403);
    const search = screen.getByRole("searchbox", { name: "Search" });
    await userEvent.type(search, "zz");
    await screen.findByText("The board could not be loaded.");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    return { api, client, search };
  }
  const gone = () => {
    expect(screen.queryByText("DEMO-1")).not.toBeInTheDocument();
    expect(screen.getByText("The board could not be loaded.")).toBeInTheDocument();
  };

  it.each([403, 500])("a refused board stays refused while it is read again (then %d), Retry keeping the focus", async (then) => {
    const { api, client } = await boardRefused();
    api.fail("/api/projects/p1/board", then);
    const retry = screen.getByRole("button", { name: "Try again" });
    act(() => retry.focus());
    const release = api.hold();
    await poll(client);
    gone();
    expect(retry).toHaveFocus();
    release();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(screen.queryByText("DEMO-1")).not.toBeInTheDocument();
    api.heal();
    await refetch(client);
    expect(await screen.findByText("DEMO-1")).toBeInTheDocument();
  });

  it("a refused board does not come back from another search, the cleared one included", async () => {
    const { api, client, search } = await boardRefused();
    const release = api.hold();
    await userEvent.clear(search);
    await act(() => new Promise((r) => setTimeout(r, 500))); // past the search's delay
    expect(screen.queryByText("DEMO-1")).not.toBeInTheDocument();
    release();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    gone();
  });

  async function searchFails() {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/board", "en", null, QUERIES);
    await screen.findByText("DEMO-1");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/projects/p1/board", 500);
    const search = screen.getByRole("searchbox", { name: "Search" });
    await userEvent.type(search, "zz");
    await screen.findByRole("button", { name: "Dismiss" });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    return { api, client, search };
  }

  it("says so again for the next search that fails, after a dismissal", async () => {
    const { client, search } = await searchFails();
    await press(screen.getByRole("button", { name: "Dismiss" }));
    await refetch(client); // a poll of the same search is the same failure
    expect(notice()).not.toBeInTheDocument();
    await userEvent.type(search, "y");
    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(screen.getByText("DEMO-1")).toBeInTheDocument();
  });

  it("keeps the notice where it is while a failing search is polled", async () => {
    const { api, client } = await searchFails();
    const said = notice();
    const button = screen.getByRole("button", { name: "Refresh" });
    act(() => button.focus());
    const release = api.hold();
    await poll(client);
    expect(notice()).toBe(said);
    expect(button).toHaveFocus();
    expect(screen.getByText("DEMO-1")).toBeInTheDocument();
    release();
    await waitFor(() => expect(client.isFetching()).toBe(0));
    expect(notice()).toBe(said);
  });

  it("a refused read asked again keeps its refusal on the screen, with the focus on Try again", async () => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp("/projects/p1/members", "en", null, QUERIES);
    await screen.findByText("bob");
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail("/api/projects/p1/members", 403);
    await refetch(client);
    const retry = await screen.findByRole("button", { name: "Try again" });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    const release = api.hold();
    await press(retry);
    await act(() => new Promise((r) => setTimeout(r, 30)));
    expect(screen.getByRole("button", { name: "Try again" })).toBe(retry);
    expect(retry).toHaveFocus();
    expect(screen.queryByText("bob")).not.toBeInTheDocument();
    release();
    await waitFor(() => expect(client.isFetching()).toBe(0));
  });
});
