// KIN-160: the project page as a header with counters and tabs (Overview, Members, Repositories, Risk
// policy, AI agents) with deep links, one Save per form that turns primary only with unsaved changes, and a guard
// that asks before unsaved changes are thrown away.
import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, onTestFinished, vi } from "vitest";
import type { Me, Member, Project, RiskPolicy, TaskList, TaskListItem } from "../../api/types";
import { primaryOverflow } from "../../test/hierarchy";
import { apiError, heldAnswer, json, owner, server } from "../../test/msw";
import { expectAccessible, fill, renderApp } from "../../test/render";
import { baseCss } from "../../test/baseCss";

const web: Project = { id: "p1", slug: "web", name: "Web", myRole: "owner", createdAt: "2026-11-24T10:00:00Z" };
const bob: Me = { id: "u2", login: "bob", role: "user", mustChangePassword: false };
const members: Member[] = [
  { userId: "u2", login: "bob", role: "member" },
  { userId: "u3", login: "alice", role: "project_admin" },
];
const time = { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false } as const;
const task = (id: string, title: string, state: TaskListItem["state"], updatedAt: string): TaskListItem => ({
  id, projectId: "p1", title, state, planRevision: 1, createdAt: "2026-12-01T10:00:00Z", updatedAt, time: { ...time },
});
const tasks: TaskList = {
  tasks: [
    task("t1", "Fix VAT rounding", "RUNNING", "2026-12-05T10:00:00Z"),
    task("t2", "Add audit export", "AWAITING_APPROVAL", "2026-12-04T10:00:00Z"),
    task("t3", "Bump Go", "COMPLETED", "2026-12-03T10:00:00Z"),
    task("t4", "Flaky test", "FAILED", "2026-12-02T10:00:00Z"),
  ],
  total: { ms: 5_400_000, status: "complete" },
  // The server's: over every task of the project, more than the ones listed (KIN-627).
  counts: { waiting: 1, working: 1, failed: 1, done: 240 },
};
const policy: RiskPolicy = {
  custom: false,
  rules: [
    { category: "paths", risk: "L2", patterns: ["**/auth/**"] },
    { category: "migrations", risk: "L2", patterns: [] },
  ],
  defaults: [],
  version: "v1",
  maxPatterns: 32,
  defaultsVersion: "d1",
};

function setup(me: Me = owner, project: Project = web) {
  let queried = "";
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/projects", () => json([project])),
    http.get("/api/projects/p1", () => json(project)),
    http.get("/api/projects/p1/members", () => json(members)),
    http.get("/api/tasks", ({ request }) => {
      queried = new URL(request.url).search;
      return json(tasks);
    }),
    http.get("/api/projects/p1/integrations", () =>
      json({ projectId: "p1", youtrackProject: "KIN", repositories: [
        { id: "r1", owner: "acme", name: "web", fullName: "acme/web", integrationBranch: "dev", protectedBranches: ["main", "master"],
          createdAt: "2026-11-24T10:00:00Z", updatedAt: "2026-11-24T10:00:00Z" },
      ] }),
    ),
    http.get("/api/projects/p1/risk-policy", () => json(policy)),
    http.put("/api/projects/p1/risk-policy", async ({ request }) => json({ ...policy, custom: true, ...((await request.json()) as object) })),
    http.get("/api/projects/p1/tracker", () =>
      json({ projectId: "p1", provider: "local", key: "WEB", keyLocked: false, version: 1, stateMap: {}, defaultStateMap: {},
        columns: [{ id: "c1", name: "To do", category: "unstarted", wipLimit: 0, cards: 0 }] }),
    ),
    http.get("/api/projects/p1/agents", () => json({ agents: [], bindings: [] })),
  );
  return { queried: () => queried };
}

/** The value next to a label in one of the overview's lists. */
function stat(label: string, group = "Project at a glance"): string {
  const list = screen.getByRole("region", { name: group });
  return within(list).getByRole("article", { name: label }).querySelector(".stat-value")?.textContent ?? "";
}

const tabNames = () => screen.getAllByRole("tab").map((x) => x.textContent);

describe("project page (KIN-160)", () => {
  // KIN-631: drawn one after another, what is set up and the latest tasks push each other about.
  it("shows what is set up and the latest tasks together", async () => {
    setup();
    const late = heldAnswer();
    server.use(http.get("/api/projects/p1/members", async () => {
      await late.opened();
      return json(members);
    }));
    await renderApp("/projects/p1");
    await waitFor(() => expect(late.asked()).toBe(true));
    await waitFor(() => expect(stat("Waiting for you")).toBe("1"));
    expect(screen.queryByRole("link", { name: "Fix VAT rounding" })).toBeNull();
    late.open();
    expect(await screen.findByRole("link", { name: "Fix VAT rounding" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "What is set up" })).toBeInTheDocument();
  });

  // KIN-627: the figures and the badges come from one read of the server's, made now and then; the list moves as before.
  it("reads the figures apart from the list, and shows each recent task in the group the server counted it in", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    onTestFinished(() => void vi.useRealTimers());
    setup();
    let listed = 0;
    let counted = 0;
    const stopped = task("t9", "Sync orders", "BLOCKED", "2026-12-06T10:00:00Z");
    stopped.blockReason = "runner";
    server.use(
      http.get("/api/blockers", () => apiError(500, "internal")),
      http.get("/api/tasks", ({ request }) => {
        const counts = new URL(request.url).searchParams.has("counts");
        if (counts) counted++;
        else listed++;
        const rows = [stopped, task("t1", "Fix VAT rounding", "RUNNING", "2026-12-05T10:00:00Z")];
        return json<TaskList>({ total: { ms: 0, status: "none" }, tasks: counts ? rows.map((x) => ({ ...x, group: x.id === "t9" ? "waiting" : "working" })) : rows,
          counts: counts ? { waiting: 1, working: 1 } : undefined });
      }),
    );
    await renderApp("/projects/p1");
    await waitFor(() => expect(stat("Waiting for you")).toBe("1"));
    const row = screen.getByRole("link", { name: "Sync orders" }).closest("tr") as HTMLElement;
    await waitFor(() => expect(within(row).getByText("Waiting")).toBeInTheDocument());
    const seen = { listed, counted };
    await act(() => vi.advanceTimersByTimeAsync(9_500));
    expect(listed).toBeGreaterThanOrEqual(seen.listed + 2);
    expect(counted).toBe(seen.counted);
    await act(() => vi.advanceTimersByTimeAsync(6_000));
    await waitFor(() => expect(counted).toBeGreaterThan(seen.counted));
  });

  // KIN-486: sections under a line, not cards; an empty list says what to do next.
  it("draws its overview without cards and offers the first task of an empty project", async () => {
    setup();
    server.use(http.get("/api/tasks", () => json({ tasks: [], total: { ms: 0, status: "none" } })));
    const { container } = await renderApp("/projects/p1");
    expect(await screen.findByRole("link", { name: "New task" })).toHaveAttribute("href", "/tasks?new=1&projectId=p1");
    expect(container.querySelector(".project-overview .card")).toBeNull();
    expect(container.querySelector(".project-overview .empty-state-inline")).not.toBeNull();
  });

  it("has one summary, on the overview, and nothing but the name above the tabs (KIN-315)", async () => {
    const api = setup();
    const { container } = await renderApp("/projects/p1");
    expect(await screen.findByRole("heading", { level: 1, name: "Web" })).toBeInTheDocument();
    expect(screen.getByText("web")).toBeInTheDocument();
    await waitFor(() => expect(stat("In progress")).toBe("1"));
    expect(stat("Waiting for you")).toBe("1");
    expect(stat("Failed")).toBe("1");
    expect(stat("Done")).toBe("240");
    expect(stat("Preparing")).toBe("0");
    expect(api.queried()).toContain("counts=1");
    expect(container.querySelectorAll(".project-kpis, .project-stats")).toHaveLength(1);
    expect(screen.queryByRole("heading", { name: "Overview" })).not.toBeInTheDocument();
    expect(api.queried()).toContain("projectId=p1");
    const before = screen.getByRole("tablist").compareDocumentPosition(screen.getByRole("region", { name: "Project at a glance" }));
    expect(before & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // KIN-145's switch moved to the menu.
    expect(screen.queryByRole("switch")).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "More actions for Web" }));
    await user.click(screen.getByRole("menuitem", { name: "Notifications" }));
    expect(await screen.findByRole("switch", { name: "Mute notifications for this project" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("shows the Owner what is set up, with a way to each part (KIN-315)", async () => {
    setup();
    const machine = (id: string, hostname: string, status: string, projects: { id: string; name: string }[]) => ({ id, hostname, status, projects });
    server.use(
      http.get("/api/runners", () =>
        json([
          machine("r1", "build-01", "approved", [{ id: "p1", name: "Web" }]),
          machine("r2", "build-02", "approved", [{ id: "p9", name: "Other" }]),
          machine("r3", "build-03", "revoked", [{ id: "p1", name: "Web" }]),
        ]),
      ),
      http.get("/api/projects/p1/autonomy", () =>
        json({
          project: { start: true, merge: true, requireCi: false, releasePr: false, preset: "dev", level: "custom", setBy: "owner", setAt: null },
          repositories: [], pause: { by: "owner", at: "2026-12-12T10:00:00Z" }, exposures: [], canEdit: true,
        }),
      ),
    );
    await renderApp("/projects/p1");
    const card = await screen.findByRole("region", { name: "What is set up" });
    expect(within(card).getByRole("link", { name: "acme/web" })).toHaveAttribute("href", "/projects/p1/repositories");
    expect(within(card).getByRole("link", { name: "build-01" })).toHaveAttribute("href", "/machines/r1?tab=access");
    expect(within(card).queryByText(/build-0[23]/)).not.toBeInTheDocument(); // another project's, and a revoked one
    expect(within(card).getByRole("link", { name: "Full (no release pull request)" })).toHaveAttribute("href", "/projects/p1/autonomy");
    expect(within(card).getByText("Paused")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "bob, alice" })).toHaveAttribute("href", "/projects/p1/members");
  });

  it("says that no machine may work in the project and leads to them", async () => {
    setup();
    server.use(http.get("/api/runners", () => json([])));
    await renderApp("/projects/p1");
    expect(await screen.findByRole("link", { name: "No machine may work here yet: choose one" })).toHaveAttribute("href", "/machines");
  });

  it("offers every section as a tab to the Owner and the reading ones to a member", async () => {
    setup();
    const first = await renderApp("/projects/p1");
    expect(await screen.findByRole("tablist", { name: "Project sections" })).toBeInTheDocument();
    expect(tabNames()).toEqual(["Overview", "Members", "Repositories", "Tracker", "Autonomy", "Risk policy", "Agents"]);
    expect(screen.getByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    first.unmount();

    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1");
    await screen.findByRole("tablist", { name: "Project sections" });
    expect(tabNames()).toEqual(["Overview", "Members", "Tracker"]);
    // What only those who manage the project may read is left out rather than shown as empty.
    const card = await screen.findByRole("region", { name: "What is set up" });
    expect(within(card).getAllByRole("term").map((x) => x.textContent)).toEqual(["Members"]);
  });

  it("opens a tab from a deep link, links each tab and moves focus to the section heading", async () => {
    setup();
    await renderApp("/projects/p1/risk-policy");
    expect(await screen.findByRole("tab", { name: "Risk policy" })).toHaveAttribute("aria-selected", "true");
    expect(await screen.findByRole("region", { name: "Risk policy" })).toBeInTheDocument();

    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "Members" }));
    expect(screen.getByRole("tab", { name: "Members" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(screen.getByRole("heading", { level: 2, name: "Members" })).toHaveFocus());

    // Arrow keys follow WAI-ARIA tabs: the selection moves and focus stays on the tab.
    screen.getByRole("tab", { name: "Members" }).focus();
    await user.keyboard("{ArrowRight}");
    expect(screen.getByRole("tab", { name: "Repositories" })).toHaveFocus();
    expect(screen.getByRole("tab", { name: "Repositories" })).toHaveAttribute("aria-selected", "true");
  });

  it("falls back to the overview for an unknown or forbidden tab", async () => {
    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1/risk-policy");
    expect(await screen.findByRole("tab", { name: "Overview" })).toHaveAttribute("aria-selected", "true");
    expect(screen.queryByRole("region", { name: "Risk policy" })).not.toBeInTheDocument();
  });

  it("shows the project's KPIs and recent tasks on the overview", async () => {
    setup();
    const { container } = await renderApp("/projects/p1");
    const overview = await screen.findByRole("tabpanel", { name: "Overview" });
    expect(await within(overview).findByRole("link", { name: "Fix VAT rounding" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(overview).getByRole("article", { name: "Waiting for you" })).toBeInTheDocument();
    expect(within(overview).getByRole("article", { name: "Failed" })).toBeInTheDocument();
    expect(within(overview).getByText("1 hr 30 min")).toBeInTheDocument();
    expect(within(overview).getByRole("link", { name: "All tasks of this project" })).toHaveAttribute("href", "/tasks?projectId=p1&state=all");
    await expectAccessible(container);
  });

  const after = (a: HTMLElement, b: HTMLElement) => a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING;

  it("sets up YouTrack on the Tracker tab alone, in the order it is done (KIN-589)", async () => {
    setup();
    const first = await renderApp("/projects/p1/repositories");
    expect(await screen.findByRole("region", { name: "Repositories" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Change the YouTrack project" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open YouTrack settings" })).toHaveAttribute("href", "/projects/p1/tracker#youtrack");
    first.unmount();

    server.use(http.get("/api/projects/p1/youtrack", () =>
      json({ connected: true, binding: { shortName: "KIN", triggerTag: "kindevai", autoPlan: false, states: {} }, status: "ok", lastPolledAt: null, recent: [] })),
      http.get("/api/projects/p1/tracker/import", () => json({ available: true, sourceProject: "KIN", import: null })));
    const { container } = await renderApp("/projects/p1/tracker");
    const project = await screen.findByRole("region", { name: "YouTrack project" });
    expect(await within(project).findByText("KIN")).toBeInTheDocument();
    const parts = [project, await screen.findByRole("region", { name: "Built-in board" }), screen.getByRole("region", { name: "Issues that become tasks" }), screen.getByRole("region", { name: "YouTrack states" }), await screen.findByRole("region", { name: "Import from YouTrack" })];
    parts.slice(1).forEach((part, n) => expect(after(parts[n]!, part)).toBeTruthy());
    expect(primaryOverflow(container)).toEqual([]);
    await expectAccessible(container);
  });

  it("leads the old addresses of YouTrack to the new place (KIN-589)", async () => {
    const seen: string[] = [];
    Element.prototype.scrollIntoView = function (this: Element) { seen.push(this.id); };
    onTestFinished(() => void Reflect.deleteProperty(Element.prototype, "scrollIntoView"));
    setup();
    const first = await renderApp("/projects/p1/repositories#youtrack");
    expect(await screen.findByRole("tab", { name: "Tracker" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(seen).toEqual(["youtrack"]));
    first.unmount();

    // A member had only YouTrack on that tab.
    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1/repositories");
    expect(await screen.findByRole("tab", { name: "Tracker" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(seen).toEqual(["youtrack", "youtrack"]));
  });

  it("leads the Owner to Integrations while YouTrack is not connected (KIN-589)", async () => {
    setup();
    server.use(http.get("/api/projects/p1/integrations", () => json({ projectId: "p1", youtrackProject: "", youtrackLink: "", repositories: [] })));
    await renderApp("/projects/p1/tracker");
    const project = await screen.findByRole("region", { name: "YouTrack project" });
    expect(within(project).getByRole("link", { name: "Connect it in Integrations" })).toHaveAttribute("href", "/integrations#youtrack-title");
    expect(within(project).queryByRole("button")).not.toBeInTheDocument();
  });

  it("does not change the link over unsaved board settings (KIN-589)", async () => {
    setup();
    await renderApp("/projects/p1/tracker");
    const { key } = await tracker();
    const change = screen.getByRole("button", { name: "Change the YouTrack project" });
    expect(change).toBeEnabled();
    await fill(userEvent.setup(), key, "2");
    expect(change).toBeDisabled();
    expect(change).toHaveAccessibleDescription("Save or discard the board changes below first.");
  });

  const tracker = async () => {
    const form = await screen.findByRole("form", { name: "Board settings" });
    return { form, key: within(form).getByLabelText("Project key") };
  };

  it("makes Save primary only with unsaved changes and keeps it in a sticky footer", async () => {
    setup();
    const { container } = await renderApp("/projects/p1/tracker");
    const { form, key } = await tracker();
    const save = within(form).getByRole("button", { name: "Save board settings" });
    expect(save).not.toHaveClass("primary");
    expect(within(form).queryByText("Unsaved changes")).not.toBeInTheDocument();

    await fill(userEvent.setup(), key, "2");
    expect(within(form).getByText("Unsaved changes")).toBeInTheDocument();
    expect(save).toHaveClass("primary");
    expect(save.closest(".form-footer")).toHaveClass("sticky");
    expect(primaryOverflow(container)).toEqual([]);
  });

  it("asks before unsaved changes are lost on a tab change or a link", async () => {
    setup();
    await renderApp("/projects/p1/tracker");
    const { key } = await tracker();
    const user = userEvent.setup();
    await fill(user, key, "2");
    const typed = (key as HTMLInputElement).value;
    const answer = (button: string) =>
      user.click(within(screen.getByRole("alertdialog", { name: "Discard unsaved changes?" })).getByRole("button", { name: button }));

    await user.click(screen.getByRole("tab", { name: "Members" }));
    await answer("Keep editing");
    expect(screen.getByRole("tab", { name: "Tracker" })).toHaveAttribute("aria-selected", "true");
    expect(key).toHaveValue(typed);

    // The arrow keys ask too; until the change is confirmed focus does not move to a tab that is not selected.
    screen.getByRole("tab", { name: "Tracker" }).focus();
    await user.keyboard("{ArrowRight}");
    await answer("Keep editing");
    expect(screen.getByRole("tab", { name: "Autonomy" })).not.toHaveFocus();
    expect(screen.getByRole("tab", { name: "Tracker" })).toHaveAttribute("aria-selected", "true");

    // A link elsewhere in the app (the sidebar) is held back the same way.
    await user.click(within(screen.getByRole("navigation", { name: "Main" })).getByRole("link", { name: "Tasks" }));
    await answer("Keep editing");
    expect(screen.getByRole("heading", { level: 1, name: "Web" })).toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Members" }));
    await answer("Discard changes");
    expect(screen.getByRole("tab", { name: "Members" })).toHaveAttribute("aria-selected", "true");

    // Clean again: switching tabs asks nothing.
    await user.click(screen.getByRole("tab", { name: "Risk policy" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
  });

  it("has one primary action at most on every tab", async () => {
    setup();
    for (const tab of ["", "/members", "/repositories", "/autonomy", "/risk-policy", "/agents"]) {
      const { container, unmount } = await renderApp(`/projects/p1${tab}`);
      await screen.findByRole("tablist", { name: "Project sections" });
      await waitFor(() => expect(screen.queryByText("Loading…")).not.toBeInTheDocument());
      expect(primaryOverflow(container)).toEqual([]);
      unmount();
    }
  });

  it("gives the page's text links a touch target of at least 44 px", async () => {
    setup();
    await renderApp("/projects/p1");
    const links = [
      await screen.findByRole("link", { name: "Projects" }),
      await screen.findByRole("link", { name: "All tasks of this project" }),
    ];
    for (const link of links) expect(link).toHaveClass("tap-link");
    // For a finger (base.css); a mouse gets the height of a small button (KIN-567).
    expect(baseCss()).toMatch(/@media \(pointer: coarse\), \(max-width: 767\.98px\) \{[^}]*a\.tap-link,[^}]*min-height: var\(--tap\);/);
  });

  it("is translated into Russian", async () => {
    setup();
    const { container } = await renderApp("/projects/p1", "ru");
    expect(await screen.findByRole("tablist", { name: "Разделы проекта" })).toBeInTheDocument();
    expect(tabNames()).toEqual(["Обзор", "Участники", "Репозитории", "Трекер", "Самостоятельность", "Политика риска", "Агенты"]);
    await waitFor(() => expect(stat("В работе", "Проект кратко")).toBe("1"));
    expect(await screen.findByRole("link", { name: "Все задачи проекта" })).toBeInTheDocument();
    await expectAccessible(container);
  });

  it("leads managers to the project chat and keeps members away from it (KIN-542)", async () => {
    server.use(http.get("/api/projects/p1/orchestrator/messages", () => json({ messages: [], nextBefore: 0 })));
    setup();
    const first = await renderApp("/projects/p1");
    // The phone's tab bar has a "Chat" of its own (KIN-658): the project's is the page's.
    const page = () => within(screen.getByRole("main"));
    expect(await screen.findByRole("tablist", { name: "Project sections" })).toBeInTheDocument();
    expect(await page().findByRole("link", { name: "Chat" })).toHaveAttribute("href", "/projects/p1/chat");
    first.unmount();

    setup(bob, { ...web, myRole: "member" });
    const second = await renderApp("/projects/p1");
    await screen.findByRole("tablist", { name: "Project sections" });
    expect(page().queryByRole("link", { name: "Chat" })).not.toBeInTheDocument();
    second.unmount();

    setup();
    await renderApp("/projects/p1/chat");
    expect(await screen.findByRole("heading", { name: "Project chat" })).toBeInTheDocument();
    expect(await screen.findByRole("textbox", { name: "Message to the orchestrator" })).toBeInTheDocument();
  });

  it("sends a member who opens the chat's address to the project, without asking for the chat (KIN-542)", async () => {
    let asked = 0;
    server.use(http.get("/api/projects/p1/orchestrator/messages", () => { asked++; return json({ messages: [], nextBefore: 0 }); }));
    setup(bob, { ...web, myRole: "member" });
    await renderApp("/projects/p1/chat");
    await screen.findByRole("tablist", { name: "Project sections" });
    expect(screen.queryByRole("textbox", { name: "Message to the orchestrator" })).toBeNull();
    expect(asked).toBe(0);
  });
});
