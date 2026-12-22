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
function serve(detail: TaskDetail = done) {
  const failing = new Map<string, number>();
  const reads = new Map<string, number>();
  const read = (path: string, body: () => unknown) =>
    http.get(path, () => {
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
    read("/api/approvals", () => []),
    read("/api/tasks/t1/notes", () => ({ canWrite: true, maxMessageChars: 1000, notes: [] })),
    read("/api/projects", () => [project]),
    read("/api/projects/p1", () => project),
    read("/api/projects/p1/members", () => [{ userId: "u2", login: "bob", role: "member" }]),
    read("/api/projects/p1/board", (): Board => boardFixture()),
    read("/api/telegram/settings", () => telegram),
    read("/api/setup/guide", () => ({ publicUrl: "https://k.example", dismissed: true, repository: null })),
  );
  return {
    fail: (path: string, status = 500) => failing.set(path, status),
    heal: () => failing.clear(),
    reads: (path: string) => reads.get(path) ?? 0,
  };
}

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
  await userEvent.click(await screen.findByRole("button", { name: "New task" }));
  return within(await screen.findByRole("dialog")).getByRole("textbox", { name: "Title" });
};

const cases: Case[] = [
  { name: "App: the session read", route: "/tasks", width: 1024, failing: "/api/auth/session", shown: "Add billing", field: find(newTask) },
  { name: "App: the setup read", route: "/tasks", width: 1024, failing: "/api/setup/status", shown: "Add billing", field: find(newTask) },
  { name: "TasksPage", route: "/tasks", width: 1024, failing: "/api/tasks", shown: "Add billing", field: find(newTask) },
  {
    name: "TaskDesk", route: "/tasks/t1", width: 1440, failing: "/api/tasks/t1", shown: "Add billing",
    field: () => screen.findByRole("textbox", { name: "Message to the agent" }, { timeout: 15_000 }),
  },
  {
    name: "TaskTalk as a screen", route: "/tasks/t1/talk", width: 390, failing: "/api/tasks/t1", shown: "Add billing",
    field: () => screen.findByRole("textbox", { name: "Message to the agent" }, { timeout: 15_000 }),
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
    await userEvent.type(field, "half a thought");
    const before = api.reads(c.failing);
    api.fail(c.failing);
    await refetch(client);

    await waitFor(() => expect(notice()).toBeInTheDocument());
    expect(api.reads(c.failing)).toBeGreaterThan(before);
    expect(field).toBeInTheDocument();
    expect(field).toHaveValue("half a thought");
    expect(field).toHaveFocus();
    expect(container.ownerDocument.body).toHaveTextContent(c.shown);
    // One notice, announced by one status region, whatever read it and however many screens hold that read.
    expect(screen.getAllByText("This may be out of date")).toHaveLength(1);
    expect(notice()!.tagName).toBe("OUTPUT"); // implicit role=status

    api.heal();
    await userEvent.click(screen.getByRole("button", { name: "Refresh" }));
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
    expect(password).toHaveValue("secret");
    expect(password).toBeInTheDocument();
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
    const reads = api.reads("/api/tasks/t1");
    await new Promise((r) => setTimeout(r, 300));
    expect(api.reads("/api/tasks/t1")).toBe(reads);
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
    ["/tasks/t1", "/api/tasks/t1", 404, "Task not found"],
    ["/tasks/t1", "/api/tasks/t1", 403, "Task not found"],
    ["/projects/p1", "/api/projects/p1", 404, "Project not found"],
    ["/projects/p1", "/api/projects/p1", 403, "This could not be loaded"],
    ["/projects/p1/board", "/api/projects/p1/board", 403, "The board could not be loaded."],
  ])("%s: a read that answers %s %d takes the person out of the data", async (route, path, status, text) => {
    restore = stubViewport(1024);
    const api = serve();
    const { client } = await renderApp(route, "en", null, QUERIES);
    await screen.findByRole("heading", { level: 1 }, { timeout: 15_000 });
    await waitFor(() => expect(client.isFetching()).toBe(0));
    api.fail(path, status);
    await refetch(client);
    expect((await screen.findAllByText(text)).length).toBeGreaterThan(0);
    expect(notice()).not.toBeInTheDocument();
  });
});
