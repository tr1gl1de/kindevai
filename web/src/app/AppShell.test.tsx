// KIN-120: the navigation is a sidebar on desktop and a drawer behind a Menu button below 1024 px (CSS decides which
// one shows; the button's state and the drawer's behaviour are tested here, the widths in test/layout.test.ts).
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Me, Project, Runner, StorageLevel, TaskDetail, TaskListItem } from "../api/types";
import { stubViewport } from "../test/viewport";
import { json, owner, server } from "../test/msw";
import { expectAccessible, renderApp } from "../test/render";

describe("navigation drawer", () => {
  it("opens from the Menu button, closes on Escape and returns focus to the button", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const { container } = await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const menu = within(screen.getByRole("banner")).getByRole("button", { name: "Menu" });
    const nav = screen.getByRole("navigation", { name: "Main" });
    expect(menu).toHaveAttribute("aria-expanded", "false");
    expect(menu).toHaveAttribute("aria-controls", nav.id);

    await user.click(menu);
    expect(menu).toHaveAttribute("aria-expanded", "true");
    await expectAccessible(container);
    await user.keyboard("{Escape}");
    expect(menu).toHaveAttribute("aria-expanded", "false");
    expect(menu).toHaveFocus();
  });

  it("leaves Escape to a dialog open over the page", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const menu = screen.getByRole("button", { name: "Menu" });
    await user.click(menu);
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    document.body.append(dialog);
    try {
      await user.keyboard("{Escape}");
      expect(menu).toHaveAttribute("aria-expanded", "true");
    } finally {
      dialog.remove();
    }
  });

  it("closes after choosing a page", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const menu = screen.getByRole("button", { name: "Menu" });
    await user.click(menu);
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Projects" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
    await waitFor(() => expect(menu).toHaveAttribute("aria-expanded", "false"));
  });

  it("names the button in Russian and counts open alerts on it while closed", async () => {
    server.use(
      http.get("/api/auth/me", () => json(owner)),
      http.get("/api/alerts", () =>
        json([{ id: "a1", kind: "runner_offline", severity: "warning", subject: "r1", details: {}, state: "OPEN",
          occurrences: 1, firstSeenAt: "2026-11-26T10:00:00Z", lastSeenAt: "2026-11-26T10:00:00Z", ackedAt: null,
          closedAt: null, canManage: true }]),
      ),
    );
    await renderApp("/", "ru");
    await screen.findByRole("heading", { level: 1, name: "Обзор" });
    expect(await screen.findByRole("button", { name: /Меню.*1 открытый алерт/ })).toBeInTheDocument();
  });
});

// KIN-136: the "business IDE" layout. jsdom has no layout, so stubViewport answers the shell's media queries; the CSS
// side (columns, drawer, tokens) is checked in test/layout.test.ts and in a real browser.
const alpha: Project = { id: "p1", slug: "alpha", name: "Alpha", myRole: "owner", createdAt: "2026-12-01T10:00:00Z" };
const beta: Project = { ...alpha, id: "p2", slug: "beta", name: "Beta" };
const item = (id: string, projectId: string, title: string): TaskListItem => ({
  id, projectId, title, state: "RUNNING", planRevision: 1, createdAt: "2026-12-07T10:00:00Z", updatedAt: "2026-12-07T10:00:00Z",
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});
const tasksOf: Record<string, TaskListItem[]> = {
  p1: [item("t1", "p1", "Add login"), item("t2", "p1", "Export CSV")],
  p2: [item("t3", "p2", "Fix build")],
};
const t1: TaskDetail = {
  task: { id: "t1", projectId: "p1", title: "Add login", state: "RUNNING", planRevision: 1,
    createdAt: "2026-12-07T10:00:00Z", updatedAt: "2026-12-07T10:00:00Z" },
  revision: null, planning: null, canManage: true, pullRequests: [],
  execution: { id: "e1", planRevision: 1, planHash: "a".repeat(64), state: "RUNNING", createdAt: "2026-12-07T10:00:00Z",
    finishedAt: null, agentTime: { ms: 0, status: "running" },
    steps: [{ id: "s1", key: "api", title: "API", repository: "acme/app", dependsOn: [], state: "RUNNING", runnerId: "r1",
      fence: 2, agentTime: { ms: 0, status: "running" },
      attempts: [{ number: 2, runnerId: "r1", fence: 2, state: "RUNNING", startedAt: "2026-12-07T10:01:00Z", finishedAt: null,
        agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "running", workMs: 0 }] }] },
  time: { agentMs: 0, agentStatus: "running", calendarMs: 0, running: true, started: true },
};
const runner: Runner = {
  id: "r1", status: "approved", fingerprint: "SHA256:x", publicKey: "k", hostname: "wsl-box", os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-12-01T10:00:00Z", approvedAt: "2026-12-01T10:00:00Z", disabledAt: null, revokedAt: null,
  lastSeenAt: "2026-12-07T10:00:00Z", projects: [], availability: "online", lastHeartbeatAt: "2026-12-07T10:00:00Z",
  capabilities: null,
};
const volume = (level: StorageLevel) => ({
  role: "workspaces" as const, mountOrVolumeId: "/dev/sda", path: "/work", totalBytes: 100, availableBytes: 20, freeBytes: 20,
  usedPercent: 80, level, diskHeavyAllowed: true, stale: false, lastReportedAt: "2026-12-07T10:00:00Z",
  forecast7d: { daysTo90: null } as never, forecast30d: { daysTo90: null } as never,
});

function ideServer(me: Me = owner) {
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([alpha, beta])),
    http.get("/api/tasks", ({ request }) => {
      const p = new URL(request.url).searchParams.get("projectId") ?? "";
      return json({ tasks: tasksOf[p] ?? [], total: { ms: 0, status: "none" } });
    }),
    http.get("/api/tasks/t1", () => json(t1)),
    http.get("/api/runners", () => json([runner])),
    http.get("/api/storage/overview", () =>
      json({ generatedAt: "2026-12-07T10:00:00Z", thresholds: { warningPercent: 75, highPercent: 85, criticalPercent: 95,
        minHeadroomBytes: 1 }, machines: [{ id: "r1", kind: "runner", name: "wsl-box", availability: "online",
        lastHeartbeatAt: null, diskHeavyAllowed: true, volumes: [volume("ok"), volume("warning")] }] }),
    ),
  );
}

describe("business IDE layout", () => {
  let restore = () => {};
  afterEach(() => {
    restore();
    localStorage.clear();
  });

  it("at 1440 px shows the projects → tasks tree, the page and the context panel with the task's runner", async () => {
    restore = stubViewport(1440);
    ideServer();
    const { container } = await renderApp("/tasks/t1");
    const tree = await screen.findByRole("tree", { name: "Projects and tasks" });
    // The current task's project opens by itself and the task is marked as the current page.
    const current = await within(tree).findByRole("treeitem", { name: /Add login/ });
    expect(current).toHaveAttribute("aria-current", "page");
    expect(within(tree).getByRole("treeitem", { name: "Alpha" })).toHaveAttribute("aria-expanded", "true");
    expect(within(tree).getByRole("treeitem", { name: "Beta" })).toHaveAttribute("aria-expanded", "false");

    const panel = screen.getByRole("complementary", { name: "Context" });
    const card = within(panel).getByRole("region", { name: "Runner status" });
    expect(await within(card).findByText("wsl-box")).toBeInTheDocument();
    expect(within(card).getByText("Online")).toBeInTheDocument();
    expect(within(card).getByText(/Attempt 2/)).toBeInTheDocument();
    expect(within(card).getByText(/claude/)).toBeInTheDocument();
    // The disk level is the worst of the runner's volumes.
    expect(await within(card).findByText("Warning")).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("collapses the context panel and remembers it for the user", async () => {
    restore = stubViewport(1920);
    ideServer();
    const first = await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const toggle = within(screen.getByRole("banner")).getByRole("button", { name: "Context panel" });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(toggle).toHaveAttribute("aria-controls", "context-panel");
    // A page that provides nothing for the panel still shows the runner overview.
    expect(within(screen.getByRole("complementary", { name: "Context" })).getByRole("region", { name: "Runner status" }))
      .toBeInTheDocument();
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    first.unmount();

    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(screen.getByRole("button", { name: "Context panel" })).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
  });

  it("between 1024 and 1439 px opens the panel as a drawer that Escape closes", async () => {
    restore = stubViewport(1280);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(screen.queryByRole("tree")).not.toBeInTheDocument();
    const user = userEvent.setup();
    const toggle = screen.getByRole("button", { name: "Context panel" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByRole("complementary", { name: "Context" })).toHaveFocus();
    await user.keyboard("{Escape}");
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveFocus();
    // While open, the page and the navigation under the drawer are inert: Tab cannot reach hidden controls.
    await user.click(toggle);
    expect(screen.getByRole("main", { hidden: true })).toHaveAttribute("inert");
    expect(document.getElementById("main-nav")).toHaveAttribute("inert");
    // A click outside the drawer closes it, and so does choosing a page from the panel.
    await user.click(screen.getByRole("banner"));
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(screen.getByRole("main")).not.toHaveAttribute("inert");
    // The drawer is not remembered: it starts closed again.
    expect(Object.keys(localStorage).filter((k) => k.startsWith("kindevai.context-panel"))).toEqual([]);
  });

  it.each([
    ["a phone", 390, null],
    ["the Telegram Mini App", 1440, { initData: "query_id=x&hash=abc", startParam: "", languageCode: "en" }],
  ])("on %s keeps the menu drawer and shows the panel as a section after the page", async (_, width, telegram) => {
    restore = stubViewport(width);
    ideServer();
    await renderApp("/", "en", telegram);
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(screen.queryByRole("tree")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Context panel" })).not.toBeInTheDocument();
    const panel = screen.getByRole("complementary", { name: "Context" });
    expect(within(panel).getByRole("region", { name: "Runner status" })).toBeInTheDocument();
  });

  it("says when the task's runner could not be loaded instead of claiming it never ran", async () => {
    restore = stubViewport(1440);
    ideServer();
    server.use(http.get("/api/tasks/t1", () => json({ error: "boom", message: "boom" }, 500)));
    await renderApp("/tasks/t1");
    const card = within(await screen.findByRole("complementary", { name: "Context" })).getByRole("region", { name: "Runner status" });
    expect(await within(card).findByText("Could not load the task.")).toBeInTheDocument();
  });

  it("closes the context drawer when a link in it opens another page", async () => {
    restore = stubViewport(1280);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const toggle = screen.getByRole("button", { name: "Context panel" });
    await user.click(toggle);
    const panel = screen.getByRole("complementary", { name: "Context" });
    await user.click(await within(panel).findByRole("link", { name: "wsl-box" }));
    await waitFor(() => expect(toggle).toHaveAttribute("aria-expanded", "false"));
  });

  it("moves through the tree with the keyboard and loads a project's tasks when it opens", async () => {
    restore = stubViewport(1440);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const tree = await screen.findByRole("tree", { name: "Projects and tasks" });
    const alphaItem = await within(tree).findByRole("treeitem", { name: "Alpha" });
    const betaItem = within(tree).getByRole("treeitem", { name: "Beta" });
    // One tab stop: the first item.
    expect(alphaItem).toHaveAttribute("tabindex", "0");
    expect(betaItem).toHaveAttribute("tabindex", "-1");
    const user = userEvent.setup();
    alphaItem.focus();
    await user.keyboard("{ArrowDown}");
    expect(betaItem).toHaveFocus();
    await user.keyboard("{ArrowRight}");
    expect(betaItem).toHaveAttribute("aria-expanded", "true");
    const fix = await within(tree).findByRole("treeitem", { name: /Fix build/ });
    await user.keyboard("{ArrowRight}");
    expect(fix).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(betaItem).toHaveFocus();
    await user.keyboard("{ArrowLeft}");
    expect(betaItem).toHaveAttribute("aria-expanded", "false");
    await user.keyboard("{Home}");
    expect(alphaItem).toHaveFocus();
    await user.keyboard("{Enter}");
    const login = await within(tree).findByRole("treeitem", { name: /Add login/ });
    await user.keyboard("{End}");
    expect(within(tree).getByRole("treeitem", { name: "Beta" })).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(within(tree).getByRole("treeitem", { name: /Export CSV/ })).toHaveFocus();
    await user.keyboard("{ArrowUp}");
    expect(login).toHaveFocus();
    await user.keyboard("{Enter}");
    expect(await screen.findByRole("heading", { level: 1, name: /Add login/ })).toBeInTheDocument();
  });

  it("keeps the focus order header → navigation and tree → page → context panel", async () => {
    restore = stubViewport(1440);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    await screen.findByRole("tree");
    const order = [
      screen.getByRole("banner"),
      screen.getByRole("navigation", { name: "Main" }),
      screen.getByRole("tree"),
      screen.getByRole("main"),
      screen.getByRole("complementary", { name: "Context" }),
    ];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1]!.compareDocumentPosition(order[i]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });

  it("shows a member the runner of the task without the Owner-only runner details, in Russian", async () => {
    restore = stubViewport(1440);
    const member: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
    ideServer(member);
    let runnerCalls = 0;
    server.use(http.get("/api/runners", () => { runnerCalls++; return json([]); }));
    await renderApp("/tasks/t1", "ru");
    const tree = await screen.findByRole("tree", { name: "Проекты и задачи" });
    expect(tree).toBeInTheDocument();
    const panel = screen.getByRole("complementary", { name: "Контекст" });
    const card = within(panel).getByRole("region", { name: "Статус раннера" });
    expect(await within(card).findByText("r1")).toBeInTheDocument();
    expect(within(card).getByText(/Попытка 2/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Контекстная панель" })).toBeInTheDocument();
    expect(runnerCalls).toBe(0);
  });
});
