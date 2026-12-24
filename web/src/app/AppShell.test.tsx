// The shell: project tree, context panel and user menu. The menu itself is in navigation.test.tsx (KIN-271).
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, describe, expect, it } from "vitest";
import type { Me, Project, Runner, StorageLevel, TaskDetail, TaskListItem } from "../api/types";
import { stubViewport } from "../test/viewport";
import { apiError, json, owner, server } from "../test/msw";
import { expectAccessible, renderApp } from "../test/render";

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

  it("KIN-433: the classic shell frame opts in to compact density (the tokens decide where it applies)", async () => {
    restore = stubViewport(1440);
    ideServer();
    await renderApp("/projects");
    await waitFor(() => expect(document.querySelector(".shell")).not.toBeNull());
    expect(document.querySelector(".shell")).toHaveAttribute("data-density", "compact");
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
    const card = await within(panel).findByRole("region", { name: "Machine status" });
    expect(await within(card).findByRole("link", { name: "wsl-box" })).toBeInTheDocument();
    expect(within(card).getByText("Online")).toBeInTheDocument();
    expect(within(card).getByText(/Attempt 2/)).toBeInTheDocument();
    expect(within(card).getByText("Claude Code")).toBeInTheDocument(); // KIN-202: the product name, not "claude"
    // The disk level is the worst of the runner's volumes.
    expect(await within(card).findByText("Warning")).toBeInTheDocument();
    await expectAccessible(container);
  });

  // KIN-202: the publisher's attempt is the runner's own git push: the panel names it, never "CLI publish".
  it.each([["en", "Built-in publisher", "Machine status"], ["ru", "Встроенная публикация", "Статус машины"]] as const)(
    "names the publisher's agent in words (%s)", async (lng, label, region) => {
      restore = stubViewport(1440);
      ideServer();
      const steps = t1.execution!.steps.map((st) => ({ ...st, attempts: st.attempts.map((a) => ({ ...a, agent: "publish",
        role: "publisher" as const })) }));
      server.use(http.get("/api/tasks/t1", () => json({ ...t1, execution: { ...t1.execution!, steps } })));
      await renderApp("/tasks/t1", lng);
      const card = await within(await screen.findByRole("complementary")).findByRole("region", { name: region });
      expect(await within(card).findByText(label)).toBeInTheDocument();
      expect(within(card).queryByText("publish")).not.toBeInTheDocument();
    });

  // KIN-271: the panel opens by itself only where the page fills it; elsewhere the page has the width.
  it("keeps the context panel closed on other pages until the user opens it, and remembers that", async () => {
    restore = stubViewport(1920);
    ideServer();
    const first = await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const toggle = within(screen.getByRole("banner")).getByRole("button", { name: "Side panel" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(toggle).toHaveAttribute("aria-controls", "context-panel");
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    // A page that provides nothing for the panel still shows the runner overview.
    const overview = await within(screen.getByRole("complementary", { name: "Context" })).findByRole("region", { name: "Machine status" });
    // KIN-179: a runner without CLI limit data says so instead of a bare dash.
    expect((await within(overview).findByText("No limit data")).closest(".visually-hidden")).toBeNull();
    first.unmount();

    const second = await renderApp("/projects");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(screen.getByRole("complementary", { name: "Context" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Side panel" }));
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    second.unmount();
    expect(Object.keys(localStorage).filter((k) => k.startsWith("kindevai.context-panel"))).toEqual([]);
  });

  it("KIN-635: says that the machines could not be read, not that there are none", async () => {
    restore = stubViewport(1920);
    ideServer();
    server.use(http.get("/api/runners", () => apiError(500, "internal")));
    await renderApp("/projects");
    await userEvent.setup().click(await screen.findByRole("button", { name: "Side panel" }));
    const card = await within(screen.getByRole("complementary", { name: "Context" })).findByRole("region", { name: "Machine status" });
    expect(await within(card).findByRole("alert")).toBeInTheDocument();
    expect(within(card).getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(within(card).queryByText("No approved machines yet.")).not.toBeInTheDocument();
  });

  it("remembers a panel closed on a task apart from the other pages", async () => {
    restore = stubViewport(1440);
    ideServer();
    const first = await renderApp("/tasks/t1");
    const toggle = await screen.findByRole("button", { name: "Side panel" });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    await userEvent.setup().click(toggle);
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    first.unmount();
    // The key and value the panel had before KIN-271: a panel closed then stays closed on tasks.
    expect(localStorage.getItem("kindevai.context-panel.u1")).toBe("collapsed");
    await renderApp("/tasks/t1");
    expect(await screen.findByRole("button", { name: "Side panel" })).toHaveAttribute("aria-expanded", "false");
  });

  it("between 1024 and 1439 px opens the panel as a drawer that Escape closes", async () => {
    restore = stubViewport(1280);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    expect(screen.queryByRole("tree")).not.toBeInTheDocument();
    const user = userEvent.setup();
    const toggle = screen.getByRole("button", { name: "Side panel" });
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

  it("does not reopen the drawer after the window was wide enough for the column", async () => {
    const viewport = stubViewport(1280);
    restore = viewport;
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    await userEvent.setup().click(screen.getByRole("button", { name: "Side panel" }));
    expect(screen.getByRole("complementary", { name: "Context" })).toBeInTheDocument();
    act(() => viewport.resize(1440));
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    act(() => viewport.resize(1280));
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
  });

  it.each([
    ["a phone", 390, null],
    ["the Telegram Mini App", 1440, { initData: "query_id=x&hash=abc", startParam: "", languageCode: "en" }],
  ])("on %s keeps a task's files in the page and the runner behind the button", async (_, width, telegram) => {
    restore = stubViewport(width);
    ideServer();
    // KIN-563: without a file there is no section at all.
    const file = { id: "a1", name: "report.md", kind: "markdown", contentType: "text/markdown", size: 1, createdAt: "2026-12-15T10:00:00Z" };
    server.use(http.get("/api/tasks/t1/artifacts", () => json({ groups: [{ stepId: "s1", fence: 1, artifacts: [file] }], canDelete: false })));
    await renderApp("/tasks/t1", "en", telegram);
    await screen.findByRole("heading", { level: 1, name: /Add login/ });
    expect(screen.queryByRole("tree")).not.toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
    const files = await within(screen.getByRole("main")).findByRole("region", { name: "Files" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Side panel" }));
    const panel = screen.getByRole("complementary", { name: "Context" });
    expect(panel).toHaveFocus();
    expect(await within(panel).findByRole("link", { name: "wsl-box" })).toBeInTheDocument();
    expect(files).toBeInTheDocument();
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("complementary", { name: "Context" })).not.toBeInTheDocument();
  });

  it("says when the task's runner could not be loaded instead of claiming it never ran", async () => {
    restore = stubViewport(1440);
    ideServer();
    server.use(http.get("/api/tasks/t1", () => json({ error: "boom", message: "boom" }, 500)));
    await renderApp("/tasks/t1");
    const card = await within(await screen.findByRole("complementary", { name: "Context" })).findByRole("region", { name: "Machine status" });
    expect(await within(card).findByText("Could not load the task.")).toBeInTheDocument();
  });

  it("closes the context drawer when a link in it opens another page", async () => {
    restore = stubViewport(1280);
    ideServer();
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const toggle = screen.getByRole("button", { name: "Side panel" });
    await user.click(toggle);
    const panel = screen.getByRole("complementary", { name: "Context" });
    await user.click(await within(panel).findByRole("link", { name: "wsl-box" }));
    await waitFor(() => expect(toggle).toHaveAttribute("aria-expanded", "false"));
  });

  it("draws skeleton rows, not a Loading line, while the tree's projects load (KIN-187)", async () => {
    restore = stubViewport(1440);
    ideServer();
    server.use(http.get("/api/projects", () => new Promise<Response>(() => {})));
    await renderApp("/");
    const nav = await screen.findByRole("navigation", { name: "Main" });
    await waitFor(() => expect(nav.querySelector(".tree-skeleton")).not.toBeNull());
    const placeholder = nav.querySelector(".tree-skeleton")!;
    expect(placeholder).toHaveAttribute("aria-busy", "true");
    expect(placeholder.querySelectorAll(".tree-skeleton-row").length).toBeGreaterThanOrEqual(3);
    expect(within(nav).queryByText("Loading…", { selector: ":not(.visually-hidden)" })).toBeNull();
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
    // KIN-164: while the task loads, nothing can take focus (a skeleton, never a "Loading…" heading); focus lands on
    // the task's own heading once it is there.
    const focused: string[] = [];
    const onFocus = (e: FocusEvent) => focused.push((e.target as HTMLElement).textContent ?? "");
    document.addEventListener("focusin", onFocus);
    await user.keyboard("{Enter}");
    const heading = await screen.findByRole("heading", { level: 1, name: /Add login/ });
    await waitFor(() => expect(heading).toHaveFocus());
    document.removeEventListener("focusin", onFocus);
    expect(focused.filter((text) => /Loading/i.test(text))).toEqual([]);
  });

  // KIN-164 (WCAG 2.5.3): a project item shows only its own name, so its accessible name matches what it shows; its
  // tasks follow it as level-2 items (WAI-ARIA tree with aria-level) instead of inside it.
  it("names each tree item by exactly what it shows and keeps focus when a project closes over its task", async () => {
    restore = stubViewport(1440);
    ideServer();
    await renderApp("/tasks/t1");
    const tree = await screen.findByRole("tree", { name: "Projects and tasks" });
    const login = await within(tree).findByRole("treeitem", { name: /Add login/ });
    const project = within(tree).getByRole("treeitem", { name: "Alpha" });
    expect(project).toHaveTextContent(/^Alpha$/);
    expect(project).toHaveAttribute("aria-level", "1");
    expect(login).toHaveAttribute("aria-level", "2");
    expect(login).toHaveAttribute("aria-posinset", "1");
    expect(login).toHaveAttribute("aria-setsize", "2");
    // The task page focuses its heading once it loads; the tree is used after that.
    await screen.findByRole("heading", { level: 1, name: /Add login/ });

    const user = userEvent.setup();
    login.focus();
    await user.click(within(project).getByText("Alpha"));
    expect(project).toHaveAttribute("aria-expanded", "false");
    expect(project).toHaveFocus();
  });

  it("keeps the focus order header → navigation and tree → page → context panel", async () => {
    restore = stubViewport(1440);
    ideServer();
    await renderApp("/tasks/t1");
    await screen.findByRole("heading", { level: 1, name: /Add login/ });
    await screen.findByRole("tree");
    const order = [
      screen.getAllByRole("banner")[0]!, // the task has a header of its own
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
    const card = await within(panel).findByRole("region", { name: "Статус машины" });
    expect(await within(card).findByText("r1")).toBeInTheDocument();
    expect(within(card).getByText(/Попытка 2/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Боковая панель" })).toBeInTheDocument();
    expect(runnerCalls).toBe(0);
    // CLI limits are Owner-only (KIN-143): a member sees none.
    expect(within(card).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("shows the Owner the CLI limits of the task's runner, the task's CLI first (KIN-143)", async () => {
    restore = stubViewport(1440);
    ideServer();
    const at = (m: number) => new Date(Date.now() + m * 60_000).toISOString();
    const snap = (cli: string, kind: string, pct: number) => ({ cli, account: "", status: "allowed" as const,
      source: "stream" as const, observedAt: at(-1), receivedAt: at(-1), ageSeconds: 60, stale: false, nearLimit: false,
      heldUntil: null, windows: [{ kind, usedPercent: pct, resetsAt: at(90), windowMinutes: 300, state: "ok" as const }] });
    server.use(http.get("/api/runners", () => json([{ ...runner, usage: [snap("codex", "primary", 12), snap("claude", "five_hour", 81)] }])));
    const { container } = await renderApp("/tasks/t1");
    const card = await within(await screen.findByRole("complementary", { name: "Context" })).findByRole("region", { name: "Machine status" });
    const bars = await within(card).findAllByRole("progressbar");
    expect(bars.map((b) => b.getAttribute("aria-valuetext"))).toEqual(["81%", "12%"]);
    expect(within(card).getByRole("progressbar", { name: "5-hour" })).toBeInTheDocument();
    expect(within(card).getByText("Near limit")).toBeInTheDocument();
    expect(within(card).getAllByText(/^resets in 1 hr 30 min/)).toHaveLength(2);
    await expectAccessible(container);
  });
});

describe("user menu", () => {

  afterEach(() => {
    delete document.documentElement.dataset.theme;
    window.localStorage.clear();
  });

  it("replaces the loose header controls with a disclosure that Escape closes, returning focus", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    const { container } = await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const header = screen.getByRole("banner");
    // No loose language switcher or sign-out button in the header row.
    expect(within(header).queryByRole("combobox")).not.toBeInTheDocument();
    expect(within(header).queryByRole("button", { name: "Sign out" })).not.toBeInTheDocument();
    const user = userEvent.setup();
    const button = within(header).getByRole("button", { name: "User menu: owner" });
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(within(button).getByText("OW")).toHaveAttribute("aria-hidden", "true");

    await user.click(button);
    expect(button).toHaveAttribute("aria-expanded", "true");
    const panel = screen.getByRole("region", { name: "User menu: owner" });
    expect(button).toHaveAttribute("aria-controls", panel.id);
    expect(within(panel).getByText("owner")).toBeInTheDocument();
    expect(within(panel).getByText("Owner")).toBeInTheDocument();
    expect(within(panel).getByRole("link", { name: "Security" })).toHaveAttribute("href", "/account/security");
    expect(within(panel).getByRole("link", { name: "Notifications" })).toHaveAttribute("href", "/account/notifications");
    expect(within(panel).getByRole("combobox", { name: "Language" })).toBeInTheDocument();
    expect(within(panel).getByRole("combobox", { name: "Theme" })).toHaveValue("system");
    expect(within(panel).getByRole("button", { name: "Sign out" })).toBeInTheDocument();
    await expectAccessible(container);

    await user.click(within(panel).getByRole("combobox", { name: "Language" }));
    await user.keyboard("{Escape}");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("region", { name: "User menu: owner" })).not.toBeInTheDocument();
    expect(button).toHaveFocus();
  });

  it("closes before the context drawer on Escape, and when focus tabs out of it", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const button = screen.getByRole("button", { name: "User menu: owner" });
    const drawer = screen.getByRole("button", { name: "Side panel" });
    await user.click(drawer);
    button.focus(); // a click would press outside the drawer and close it
    await user.keyboard("{Enter}");
    expect(button).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{Escape}");
    expect(button).toHaveAttribute("aria-expanded", "false");
    expect(button).toHaveFocus();
    expect(drawer).toHaveAttribute("aria-expanded", "true");
    await user.keyboard("{Escape}");
    expect(drawer).toHaveAttribute("aria-expanded", "false");

    await user.click(button);
    screen.getByRole("button", { name: "Sign out" }).focus();
    await user.tab();
    expect(button).toHaveAttribute("aria-expanded", "false");
  });

  it("closes on a press outside and after choosing Account", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    const button = screen.getByRole("button", { name: "User menu: owner" });
    await user.click(button);
    await user.click(screen.getByRole("heading", { level: 1, name: "Overview" }));
    expect(button).toHaveAttribute("aria-expanded", "false");

    await user.click(button);
    await user.click(screen.getByRole("link", { name: "Security" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Security" })).toBeInTheDocument();
    await waitFor(() => expect(button).toHaveAttribute("aria-expanded", "false"));
  });

  it("switches the theme and remembers it in this browser", async () => {
    server.use(http.get("/api/auth/me", () => json(owner)));
    await renderApp("/");
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "User menu: owner" }));
    const theme = screen.getByRole("combobox", { name: "Theme" });
    await user.selectOptions(theme, "dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
    expect(window.localStorage.getItem("kindevai.theme")).toBe("dark");
    await user.selectOptions(theme, "system");
    expect(document.documentElement.dataset.theme).toBeUndefined();
    expect(window.localStorage.getItem("kindevai.theme")).toBeNull();
  });

  it("leaves the theme to Telegram in the Mini App", async () => {
    server.use(
      http.get("/api/auth/me", () => apiError(401, "unauthenticated")),
      http.post("/api/telegram/login", () => json({ user: owner })),
    );
    await renderApp("/", "en", { initData: "query_id=1&hash=x", startParam: "", languageCode: "en" });
    await screen.findByRole("heading", { level: 1, name: "Overview" });
    await userEvent.setup().click(screen.getByRole("button", { name: "User menu: owner" }));
    expect(screen.getByRole("button", { name: "Sign out" })).toBeInTheDocument();
    expect(screen.queryByRole("combobox", { name: "Theme" })).not.toBeInTheDocument();
  });
});
