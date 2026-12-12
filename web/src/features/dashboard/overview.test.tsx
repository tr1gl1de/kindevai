import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it, vi } from "vitest";
import type { CLIUsageSnapshot, Me, Overview, Runner } from "../../api/types";
import * as catalogue from "../../i18n";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubViewport } from "../../test/viewport";

const days = (n: number) =>
  Array.from({ length: n }, (_, i) => ({ day: `2026-12-${String(i + 1).padStart(2, "0")}`, seconds: i === n - 1 ? 3 * 3600 : 0 }));

const busy: Overview = {
  period: "7d",
  from: "2026-12-01T00:00:00Z",
  to: "2026-12-07T15:00:00Z",
  projects: 2,
  tasksCompleted: { current: 12, previous: 9 },
  prsMerged: { current: 4, previous: 6 },
  agentSeconds: { current: 45000, previous: 36000 },
  leadTimeSeconds: { current: 3 * 3600 + 20 * 60, previous: 5 * 3600 },
  approvalsWaiting: 2,
  openAlerts: 1,
  runners: { online: 2, total: 3 },
  tasksByState: [
    { state: "RUNNING", count: 3 },
    { state: "COMPLETED", count: 12 },
    { state: "FAILED", count: 1 },
  ],
  agentSecondsByDay: days(7),
  activity: [
    { kind: "pr_merged", at: "2026-12-07T14:00:00Z", projectId: "p1", taskId: "t1", taskTitle: "Add login",
      url: "https://github.com/acme/web/pull/7", number: 7, repository: "acme/web" },
    { kind: "approval_requested", at: "2026-12-07T13:00:00Z", projectId: "p1", taskId: "t2", taskTitle: "Encrypt card data",
      approvalId: "a1" },
    { kind: "task_failed", at: "2026-12-07T12:00:00Z", projectId: "p1", taskId: "t3", taskTitle: "Fix VAT export" },
  ],
};

const signedIn = (me: Me = owner) => server.use(http.get("/api/auth/me", () => json(me)));
const setupPending = () =>
  server.use(http.get("/api/setup/guide", () => json({ dismissed: false, dismissedAt: null, hasRepository: false, usesYouTrack: false, publicUrl: "" })));

/** Serves the overview and records the periods asked for. */
function serve(o: Overview = busy) {
  const periods: string[] = [];
  server.use(
    http.get("/api/overview", ({ request }) => {
      const p = new URL(request.url).searchParams.get("period") ?? "";
      periods.push(p);
      return json(p === "30d" ? { ...o, period: "30d", tasksCompleted: { current: 40, previous: 31 }, agentSecondsByDay: days(30) } : o);
    }),
  );
  return periods;
}

const tile = (name: string) => screen.findByRole("article", { name });
const delta = (t: HTMLElement) => t.querySelector(".stat-delta");

describe("overview dashboard", () => {
  it("shows the key metrics with trends against the previous period", async () => {
    signedIn();
    serve();
    const { container } = await renderApp("/");
    const done = await tile("Tasks completed");
    expect(within(done).getByText("12")).toBeInTheDocument();
    // KIN-185: the tile shows the short delta (one line); the period is named once over the row and, for screen
    // readers, in each delta.
    expect(screen.getByText("Changes vs the previous 7 days")).toBeInTheDocument();
    expect(delta(done)).toHaveTextContent(/^▲\+3 vs the previous 7 days$/);
    expect(within(done).getByText("+3")).toBeVisible();
    const prs = await tile("PRs merged");
    expect(within(prs).getByText("4")).toBeInTheDocument();
    expect(delta(prs)).toHaveTextContent(/^▼−2 vs the previous 7 days$/);
    expect(within(await tile("Agent hours")).getByText("12.5 hr")).toBeInTheDocument();
    const lead = await tile("Median lead time");
    expect(within(lead).getByText("3 hr 20 min")).toBeInTheDocument();
    expect(delta(lead)).toHaveTextContent(/^▼−1 hr 40 min faster than the previous 7 days$/);
    const runners = await tile("Runners online");
    expect(within(runners).getByText("2 / 3")).toBeInTheDocument();
    expect(within(runners).getByRole("link", { name: "Open runners" })).toHaveAttribute("href", "/runners");
    expect(within(await tile("Approvals waiting")).getByRole("link", { name: "Review approvals" })).toHaveAttribute("href", "/approvals");
    expect(within(await tile("Open alerts")).getByRole("link", { name: "Open alerts" })).toHaveAttribute("href", "/alerts");
    // KIN-179: the row knows its tile count, so the stylesheet splits 8 tiles 4 + 4 (not 5 + 3) in a medium column.
    expect(runners.closest("ul")).toHaveAttribute("data-tiles", "8");
    await expectAccessible(container);
  });

  it("counts the blockers and links to the ones that wait for the user (KIN-247)", async () => {
    signedIn();
    serve();
    const { unmount } = await renderApp("/");
    expect(within(await tile("Blockers")).getByRole("link", { name: "Open blockers" })).toHaveAttribute("href", "/blockers");
    unmount();
    server.use(http.get("/api/blockers", () =>
      json({ generatedAt: "2026-12-12T09:00:00Z", blockers: [], summary: { total: 8, mine: 3, byKind: {}, byWho: {} }, truncated: false })));
    await renderApp("/");
    const blockers = await tile("Blockers");
    expect(await within(blockers).findByText("8")).toBeInTheDocument();
    expect(within(blockers).getByRole("link", { name: "3 for you" })).toHaveAttribute("href", "/blockers?mine=1");
  });

  it("switches between 7 and 30 days", async () => {
    signedIn();
    const periods = serve();
    const user = userEvent.setup();
    await renderApp("/");
    expect(within(await tile("Tasks completed")).getByText("12")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "7 days" })).toBeChecked();
    await user.click(screen.getByRole("radio", { name: "30 days" }));
    expect(await within(await tile("Tasks completed")).findByText("40")).toBeInTheDocument();
    expect(delta(await tile("Tasks completed"))).toHaveTextContent("+9 vs the previous 30 days");
    expect(screen.getByText("Changes vs the previous 30 days")).toBeInTheDocument();
    expect(periods).toEqual(["7d", "30d"]);
  });

  it("shows tasks by state, agent hours per day with a data table, and recent activity with links", async () => {
    signedIn();
    serve();
    const { container } = await renderApp("/");
    const states = await screen.findByRole("list", { name: "Tasks by state" });
    expect(within(states).getByText("Running").closest("li")).toHaveTextContent("3");
    expect(within(states).getByText("Completed").closest("li")).toHaveTextContent("12");

    const hours = await screen.findByRole("region", { name: "Agent hours per day" });
    expect(within(hours).getByRole("img", { name: /12\.5 hr in the last 7 days.*3 hr/ })).toBeInTheDocument();
    expect(within(hours).getAllByRole("row")).toHaveLength(8); // header + 7 days

    const feed = await screen.findByRole("region", { name: "Recent activity" });
    expect(within(feed).getByRole("link", { name: "PR #7" })).toHaveAttribute("href", "https://github.com/acme/web/pull/7");
    expect(within(feed).getByRole("link", { name: "Add login" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(feed).getByRole("link", { name: "Encrypt card data" })).toHaveAttribute("href", "/approvals/a1");
    expect(within(feed).getByRole("link", { name: "Fix VAT export" })).toHaveAttribute("href", "/tasks/t3");
    expect(within(feed).getByText(/Task failed/)).toBeInTheDocument();
    await expectAccessible(container);
  });

  // KIN-185: the five newest events keep the page short; the rest of the period's events are one click away.
  it("shows the five newest events and the rest on demand, in English and Russian", async () => {
    signedIn();
    const many = Array.from({ length: 8 }, (_, i) => ({
      kind: "task_failed" as const, at: `2026-12-07T${String(14 - i).padStart(2, "0")}:00:00Z`, projectId: "p1", taskId: `t${i}`, taskTitle: `Task ${i}`,
    }));
    serve({ ...busy, activity: many });
    const user = userEvent.setup();
    const { unmount } = await renderApp("/");
    const feed = await screen.findByRole("region", { name: "Recent activity" });
    expect(within(feed).getAllByRole("listitem")).toHaveLength(5);
    expect(within(feed).queryByRole("link", { name: "Task 5" })).not.toBeInTheDocument();
    const more = within(feed).getByRole("button", { name: "Show all 8" });
    expect(more).toHaveAttribute("aria-expanded", "false");
    await user.click(more);
    expect(within(feed).getAllByRole("listitem")).toHaveLength(8);
    expect(within(feed).getByText("Showing all 8 events")).toHaveAttribute("aria-live", "polite");
    expect(within(feed).getByRole("link", { name: "Task 7" })).toHaveAttribute("href", "/tasks/t7");
    await user.click(within(feed).getByRole("button", { name: "Show fewer" }));
    expect(within(feed).getAllByRole("listitem")).toHaveLength(5);
    unmount();
    await renderApp("/", "ru");
    const ru = await screen.findByRole("region", { name: "Последние события" });
    expect(within(ru).getByRole("button", { name: "Показать все 8" })).toBeInTheDocument();
  });

  it("shows the three newest events on a phone", async () => {
    const restore = stubViewport(390);
    try {
      signedIn();
      const many = Array.from({ length: 6 }, (_, i) => ({
        kind: "task_failed" as const, at: `2026-12-07T1${i}:00:00Z`, projectId: "p1", taskId: `t${i}`, taskTitle: `Task ${i}`,
      }));
      serve({ ...busy, activity: many });
      await renderApp("/");
      const feed = await screen.findByRole("region", { name: "Recent activity" });
      expect(within(feed).getAllByRole("listitem")).toHaveLength(3);
      expect(within(feed).getByRole("button", { name: "Show all 6" })).toBeInTheDocument();
    } finally {
      restore();
    }
  });

  // KIN-179: an L2 plan asks for two approvals at once; each entry names its scope, so the feed shows no look-alikes.
  it("names the scope of each approval request in the feed, in English and Russian", async () => {
    signedIn();
    const at = "2026-12-07T13:00:00Z";
    const ask = { kind: "approval_requested" as const, at, projectId: "p1", taskId: "t2", taskTitle: "Encrypt card data" };
    serve({ ...busy, activity: [{ ...ask, approvalId: "a1", scope: "integrate_dev" }, { ...ask, approvalId: "a2", scope: "execute" }] });
    const { unmount } = await renderApp("/");
    const feed = await screen.findByRole("region", { name: "Recent activity" });
    expect(within(feed).getByText("Approval requested · Merge into dev")).toBeInTheDocument();
    expect(within(feed).getByText("Approval requested · Run the plan")).toBeInTheDocument();
    unmount();
    await renderApp("/", "ru");
    const ru = await screen.findByRole("region", { name: "Последние события" });
    expect(within(ru).getByText("Запрошено согласование · Слияние в dev")).toBeInTheDocument();
  });

  it("shows the integrations' real status with a link to the setup guide", async () => {
    signedIn();
    serve();
    server.use(
      http.get("/api/integrations", () =>
        json({
          youtrack: { baseUrl: "https://yt", token: { set: true, updatedAt: null }, updatedAt: "2026-12-01T00:00:00Z",
            check: { status: "ok", requestedAt: null } },
          github: null,
        }),
      ),
    );
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "Integrations" });
    const list = await within(card).findByRole("list", { name: "Integration status" });
    expect(within(list).getByText("YouTrack").closest("li")).toHaveTextContent("Connected");
    expect(within(list).getByText("GitHub").closest("li")).toHaveTextContent("Not set up");
    expect(within(list).getByText("Telegram bot").closest("li")).toHaveTextContent("Not set up");
    expect(within(card).getByRole("link", { name: "Finish in the setup guide" })).toHaveAttribute("href", "/setup");
  });

  // KIN-268: YouTrack is optional while every project uses the built-in board.
  it.each([
    ["en", false, "Not used", "neutral", "Manage integrations", "card integrations-card"],
    ["ru", false, "Не используется", "neutral", "Управлять интеграциями", "card integrations-card"],
    ["en", true, "Not set up", "warning", "Manage integrations", "card integrations-card warn"],
  ] as const)("shows a missing YouTrack (%s, a project on YouTrack: %s) as %s", async (lng, usesYouTrack, text, tone, link, classes) => {
    signedIn();
    serve();
    server.use(
      http.get("/api/setup/guide", () => json({ dismissed: true, dismissedAt: null, hasRepository: true, usesYouTrack, publicUrl: "" })),
      http.get("/api/integrations", () =>
        json({ youtrack: null, github: { appId: 1, updatedAt: "2026-12-01T00:00:00Z", check: { status: "ok", requestedAt: null } } })),
      http.get("/api/telegram/settings", () => json({ configured: true, botUsername: "kbot", appShortName: "app", tokenSet: true, updatedAt: null })),
    );
    await renderApp("/", lng);
    const list = await screen.findByRole("list", { name: lng === "ru" ? "Состояние интеграций" : "Integration status" });
    const badge = within(within(list).getByText("YouTrack").closest("li")!).getByText(text);
    expect(badge).toHaveClass(`tone-${tone}`);
    const card = list.closest("section")!;
    expect(card).toHaveClass(classes, { exact: true });
    // The setup guide has no YouTrack step: its link would be a dead end here.
    expect(within(card).getByRole("link", { name: link })).toHaveAttribute("href", "/integrations");
  });

  it("labels the demo's integrations as demo, never 'Not set up', in English and Russian (KIN-183)", async () => {
    signedIn();
    serve();
    server.use(
      http.get("/api/health", () => json({ status: "ok", version: "test", demo: true })),
      http.get("/api/integrations", () => json({ youtrack: null, github: null })),
    );
    const { unmount } = await renderApp("/");
    let card = await screen.findByRole("region", { name: "Integrations" });
    let list = await within(card).findByRole("list", { name: "Integration status" });
    await waitFor(() => expect(within(list).getByText("GitHub").closest("li")).toHaveTextContent("Demo"));
    for (const name of ["YouTrack", "GitHub", "Telegram bot"]) expect(within(list).getByText(name).closest("li")).toHaveTextContent("Demo");
    expect(card).not.toHaveTextContent(/Not set up|Finish/);
    expect(within(card).getByRole("link", { name: "Manage integrations" })).toHaveAttribute("href", "/integrations");
    unmount();
    await renderApp("/", "ru");
    card = await screen.findByRole("region", { name: "Интеграции" });
    list = await within(card).findByRole("list");
    await waitFor(() => expect(list).toHaveTextContent("Демо"));
    expect(card).not.toHaveTextContent(/Не настроен/);
  });

  it("is scoped for members: no runner, storage or integration tiles", async () => {
    signedIn({ ...owner, role: "user" });
    serve({ ...busy, runners: null });
    await renderApp("/");
    expect(await tile("Tasks completed")).toBeInTheDocument();
    expect(screen.queryByRole("article", { name: "Runners online" })).not.toBeInTheDocument();
    expect((await tile("Tasks completed")).closest("ul")).toHaveAttribute("data-tiles", "7");
    expect(screen.queryByRole("region", { name: "Storage" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Integrations" })).not.toBeInTheDocument();
  });

  it("shows a first-run state that links to the setup guide when there are no projects", async () => {
    signedIn();
    serve({ ...busy, projects: 0, tasksByState: [], activity: [] });
    const { container } = await renderApp("/");
    const empty = await screen.findByRole("region", { name: "No projects yet" });
    expect(within(empty).getByRole("link", { name: "Open the setup guide" })).toHaveAttribute("href", "/setup");
    expect(screen.queryByRole("article", { name: "Tasks completed" })).not.toBeInTheDocument();
    await expectAccessible(container);
  });

  it("tells a member without projects whom to ask", async () => {
    signedIn({ ...owner, role: "user" });
    serve({ ...busy, projects: 0, runners: null });
    await renderApp("/");
    const empty = await screen.findByRole("region", { name: "No projects yet" });
    expect(within(empty).getByText(/Ask the Owner/)).toBeInTheDocument();
  });

  it("says when nothing happened in the period", async () => {
    signedIn();
    serve({ ...busy, activity: [], leadTimeSeconds: { current: null, previous: null } });
    await renderApp("/");
    const feed = await screen.findByRole("region", { name: "Recent activity" });
    expect(within(feed).getByText(/Nothing happened in the last 7 days yet/)).toBeInTheDocument();
    const none = within(await tile("Median lead time")).getByText("No merges yet");
    expect(none).toHaveClass("stat-none"); // KIN-268: words wrap, a figure's one-line ellipsis would cut them
  });

  it("shows loading skeletons, then an error with retry", async () => {
    signedIn();
    let fail = true;
    server.use(http.get("/api/overview", () => (fail ? apiError(500, "internal") : json(busy))));
    const user = userEvent.setup();
    await renderApp("/");
    expect(await screen.findByLabelText("Loading metrics")).toHaveAttribute("aria-busy", "true");
    expect(await screen.findByRole("alert")).toHaveTextContent(/went wrong on the server/i);
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await tile("Tasks completed")).toBeInTheDocument();
  });

  it("reserves the loaded layout while the metrics load: the KPI grid's columns and the cards below (KIN-187)", async () => {
    signedIn();
    server.use(http.get("/api/overview", () => new Promise<Response>(() => {})));
    await renderApp("/");
    const row = await screen.findByLabelText("Loading metrics");
    // The same container and tile count as the real KPI row, so its container queries give it the same columns.
    expect(row.closest(".kpi-section")).not.toBeNull();
    expect(row).toHaveAttribute("data-tiles", "8");
    expect(row.querySelectorAll(".stat-tile")).toHaveLength(8);
    // The three activity cards (agent hours, tasks by state, recent activity) are reserved too.
    expect(document.querySelectorAll(".overview-grid .skeleton-card")).toHaveLength(3);
  });

  it("shows a failed metrics read at once, even while the setup banner still loads (KIN-187)", async () => {
    signedIn();
    server.use(
      http.get("/api/overview", () => apiError(500, "internal")),
      http.get("/api/setup/guide", () => new Promise<Response>(() => {})),
    );
    await renderApp("/");
    expect(await screen.findByRole("alert")).toHaveTextContent(/went wrong on the server/i);
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  it("keeps the numbers but says so when a refresh fails, with retry", async () => {
    signedIn();
    let fail = false;
    server.use(http.get("/api/overview", () => (fail ? apiError(500, "internal") : json(busy))));
    const user = userEvent.setup();
    const { client } = await renderApp("/");
    expect(within(await tile("Tasks completed")).getByText("12")).toBeInTheDocument();
    fail = true;
    await act(() => client.refetchQueries({ queryKey: ["overview"] })); // the minute's background refresh
    expect(await screen.findByText(/These numbers may be out of date/)).toBeInTheDocument();
    expect(within(await tile("Tasks completed")).getByText("12")).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText(/These numbers may be out of date/)).not.toBeInTheDocument());
  });

  it("links a merged pull request only when its address is https", async () => {
    signedIn();
    serve({ ...busy, activity: [{ ...busy.activity[0]!, url: "javascript:alert(1)" }] });
    await renderApp("/");
    const feed = await screen.findByRole("region", { name: "Recent activity" });
    expect(within(feed).getByRole("link", { name: "Add login" })).toBeInTheDocument();
    expect(within(feed).queryByRole("link", { name: "PR #7" })).not.toBeInTheDocument();
  });

  // KIN-185: a lead time that changed by minutes and seconds reads in whole minutes, so the delta stays one line.
  it("rounds the lead time change to whole minutes and says when nothing changed", async () => {
    signedIn();
    serve({ ...busy, prsMerged: { current: 3, previous: 3 }, leadTimeSeconds: { current: 2 * 3600 + 11 * 60, previous: 2 * 3600 + 11 * 60 - 3390 } });
    await renderApp("/");
    expect(delta(await tile("Median lead time"))).toHaveTextContent(/^▲\+57 min slower than the previous 7 days$/);
    expect(delta(await tile("PRs merged"))).toHaveTextContent(/^–No change vs the previous 7 days$/);
  });

  // KIN-185: on a phone the metrics come first; the setup checklist and the first-merge card follow the KPI row.
  it("puts the KPI row before the setup checklist on phones", async () => {
    const restore = stubViewport(390);
    try {
      signedIn();
      setupPending();
      serve();
      await renderApp("/");
      const banner = await screen.findByRole("region", { name: /Finish setup/ });
      const kpi = await screen.findByRole("region", { name: "Key metrics" });
      expect(kpi.compareDocumentPosition(banner) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    } finally {
      restore();
    }
  });

  it("keeps the setup checklist first on wide screens", async () => {
    signedIn();
    setupPending();
    serve();
    await renderApp("/");
    const banner = await screen.findByRole("region", { name: /Finish setup/ });
    const kpi = await screen.findByRole("region", { name: "Key metrics" });
    expect(kpi.compareDocumentPosition(banner) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  });

  it("is in Russian too", async () => {
    signedIn();
    serve();
    await renderApp("/", "ru");
    const done = await tile("Задач завершено");
    expect(delta(done)).toHaveTextContent(/^▲\+3 по сравнению с предыдущими 7 дн\.$/);
    expect(screen.getByText("Изменения — к предыдущим 7 дн.")).toBeInTheDocument();
    expect(within(await tile("Часы агентов")).getByText("12,5 ч")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "30 дней" })).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Последние события" })).toBeInTheDocument();
  });
});

describe("first merged change (KIN-162)", () => {
  const done = (id: string, updatedAt: string) => ({
    id, projectId: "p1", title: `Task ${id}`, state: "COMPLETED", planRevision: 1, createdAt: updatedAt, updatedAt,
    time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: true },
  });

  it("celebrates once with Kibi, links to the first merged task and stays dismissed", async () => {
    window.localStorage.clear();
    signedIn();
    let asked = "";
    server.use(
      http.get("/api/tasks", ({ request }) => {
        asked = new URL(request.url).searchParams.get("state") ?? "";
        return json({ tasks: [done("t1", "2026-12-02T10:00:00Z")], total: { ms: 0, status: "none" } });
      }),
    );
    const { container, unmount } = await renderApp("/");
    const card = await screen.findByRole("region", { name: "Your first change is merged" });
    expect(asked).toBe("COMPLETED");
    expect(card.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
    expect(within(card).getByRole("link", { name: "Open the task" })).toHaveAttribute("href", "/tasks/t1");
    await expectAccessible(container);
    await userEvent.setup().click(within(card).getByRole("button", { name: "Got it" }));
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    unmount();
    await renderApp("/");
    expect(await screen.findByRole("heading", { level: 1, name: "Overview" })).toBeInTheDocument();
    await screen.findByRole("region", { name: "No projects yet" });
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    window.localStorage.clear();
  });

  // KIN-201: the card celebrates the installation's first merge only — not a seed or an installation that merged
  // before (the demo has 12 completed tasks), whatever this browser remembers.
  it.each([["en", "Overview"], ["ru", "Обзор"]] as const)("does not show when changes were merged before (%s)", async (lng, title) => {
    window.localStorage.clear();
    signedIn();
    serve();
    const many = Array.from({ length: 12 }, (_, i) => done(`t${i}`, `2026-12-0${(i % 9) + 1}T10:00:00Z`));
    let asked = false;
    server.use(http.get("/api/tasks", () => {
      asked = true;
      return json({ tasks: many, total: { ms: 0, status: "none" } });
    }));
    await renderApp("/", lng);
    expect(await screen.findByRole("heading", { level: 1, name: title })).toBeInTheDocument();
    await waitFor(() => expect(asked).toBe(true));
    await screen.findAllByRole("article");
    expect(screen.queryByRole("region", { name: /Your first change is merged|Первое изменение влито/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Open completed tasks|Открыть завершённые задачи/ })).not.toBeInTheDocument();
  });

  it("stays away until something is merged, and is in Russian too", async () => {
    window.localStorage.clear();
    signedIn();
    server.use(http.get("/api/tasks", () => json({ tasks: [], total: { ms: 0, status: "none" } })));
    await renderApp("/");
    await screen.findByRole("region", { name: "No projects yet" });
    expect(screen.queryByRole("region", { name: "Your first change is merged" })).not.toBeInTheDocument();
    server.use(http.get("/api/tasks", () => json({ tasks: [done("t1", "2026-12-02T10:00:00Z")], total: { ms: 0, status: "none" } })));
    cleanup();
    await renderApp("/", "ru");
    const card = await screen.findByRole("region", { name: "Первое изменение влито" });
    expect(within(card).getByRole("link", { name: "Открыть задачу" })).toHaveAttribute("href", "/tasks/t1");
    window.localStorage.clear();
  });
});

const snapshot = (cli: string, used: number | null, extra: Partial<CLIUsageSnapshot> = {}): CLIUsageSnapshot => ({
  cli, account: "", status: "allowed", source: "probe", observedAt: "2026-12-07T14:00:00Z", receivedAt: "2026-12-07T14:00:00Z",
  ageSeconds: 60, stale: false, nearLimit: false, heldUntil: null,
  windows: [{ kind: "five_hour", usedPercent: used, resetsAt: "2026-12-07T18:00:00Z", windowMinutes: 300, state: "ok" }],
  ...extra,
});

const runner = (id: string, usage: CLIUsageSnapshot[], status: Runner["status"] = "approved"): Runner => ({
  id, status, availability: "online", fingerprint: "SHA256:x", publicKey: "k", hostname: id, os: "linux", arch: "amd64",
  version: "0.1.0", enrolledAt: "2026-11-24T10:00:00Z", approvedAt: null, disabledAt: null, revokedAt: null, lastSeenAt: null,
  projects: [], lastHeartbeatAt: null, capabilities: null, usage,
});

describe("CLI usage limits on the overview (KIN-172)", () => {
  it("shows each CLI's fullest window across runners with its reset time, as text and a meter", async () => {
    signedIn();
    serve();
    server.use(
      http.get("/api/runners", () =>
        json([
          runner("build-01", [snapshot("claude", 42), snapshot("codex", 10)]),
          runner("mac-mini", [
            snapshot("claude", 96, { nearLimit: true, windows: [{ kind: "weekly", usedPercent: 96, resetsAt: "2026-12-09T00:00:00Z",
              windowMinutes: 10080, state: "high" }] }),
          ]),
          runner("old-box", [snapshot("codex", 99, { stale: true })]), // stale: never shown as current
          runner("gone", [snapshot("gemini", 100)], "revoked"),
        ]),
      ),
    );
    const { container } = await renderApp("/");
    const card = await screen.findByRole("region", { name: "CLI usage limits" });
    const list = await within(card).findByRole("list", { name: "CLI usage limits" });
    const claude = within(list).getByText("Claude Code").closest("li")!;
    expect(within(claude).getByRole("progressbar", { name: "Claude Code" })).toHaveAttribute("value", "96");
    expect(claude).toHaveTextContent(/96% used on mac-mini/);
    expect(claude).toHaveTextContent(/resets/);
    expect(within(claude).getByText("Near the limit")).toBeInTheDocument();
    const codex = within(list).getByText("Codex").closest("li")!;
    expect(within(codex).getByRole("progressbar", { name: "Codex" })).toHaveAttribute("value", "10");
    expect(within(list).queryByText("gemini")).not.toBeInTheDocument();
    expect(within(list).queryByText(/^(claude|codex)$/)).not.toBeInTheDocument(); // KIN-202
    expect(within(card).getByRole("link", { name: "Open runners" })).toHaveAttribute("href", "/runners");
    await expectAccessible(container);
  });

  it("puts a held window before a fuller one", async () => {
    signedIn();
    serve();
    server.use(
      http.get("/api/runners", () =>
        json([
          runner("build-01", [snapshot("claude", 60, { windows: [
            { kind: "five_hour", usedPercent: 60, resetsAt: "2026-12-07T18:00:00Z", windowMinutes: 300, state: "full" },
            { kind: "weekly", usedPercent: 70, resetsAt: "2026-12-09T00:00:00Z", windowMinutes: 10080, state: "ok" },
          ] })]),
        ]),
      ),
    );
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "CLI usage limits" });
    const claude = (await within(card).findByText("Claude Code")).closest("li")!;
    expect(within(claude).getByText("Limit reached")).toBeInTheDocument();
    expect(within(claude).getByRole("progressbar", { name: "Claude Code" })).toHaveAttribute("value", "60");
  });

  it("says there is no fresh data when every snapshot is stale", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/runners", () => json([runner("build-01", [snapshot("claude", 99, { stale: true })])])));
    await renderApp("/");
    const card = await screen.findByRole("region", { name: "CLI usage limits" });
    expect(within(card).getByText(/No fresh usage data/)).toBeInTheDocument();
    expect(within(card).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("is hidden while no runner reported its CLI usage", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/runners", () => json([runner("build-01", [])])));
    await renderApp("/");
    expect(await tile("Tasks completed")).toBeInTheDocument();
    await screen.findByRole("region", { name: "Integrations" });
    expect(screen.queryByRole("region", { name: "CLI usage limits" })).not.toBeInTheDocument();
  });

  it("is in Russian too", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/runners", () => json([runner("build-01", [snapshot("claude", 100, { windows: [{ kind: "five_hour",
      usedPercent: 100, resetsAt: "2026-12-07T18:00:00Z", windowMinutes: 300, state: "full" }] })])])));
    await renderApp("/", "ru");
    const card = await screen.findByRole("region", { name: "Лимиты CLI агентов" });
    expect(await within(card).findByText("Лимит исчерпан")).toBeInTheDocument();
    expect(within(card).getByRole("progressbar", { name: "Claude Code" })).toHaveAttribute("value", "100");
    // KIN-202: product names, never the CLI ids.
    expect(within(card).queryByText("claude")).not.toBeInTheDocument();
  });
});

// KIN-297: an upgrade keeps the plan chat files from before the retention rules for a while and says so here.
describe("files from before the retention rules", () => {
  const keep = { files: 27, bytes: 5_000_000, until: "2027-01-11T10:00:00Z",
    tasks: [{ id: "t1", title: "Add login", files: 2 }, { id: "t2", title: "Fix VAT export", files: 1 }] };

  it("says until when they stay, how many there are and in which tasks", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => json(keep)));
    const { container } = await renderApp("/");
    const notice = await screen.findByRole("region", { name: "Old files are kept until January 11, 2027" });
    expect(notice).toHaveTextContent("27 files (5 MB)");
    expect(within(notice).getByRole("link", { name: "Add login" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(notice).getAllByRole("listitem")[1]).toHaveTextContent("Fix VAT export 1 file");
    expect(notice).toHaveTextContent("Only the latest tasks are listed.");
    await expectAccessible(container);
  });

  it("is in Russian too, and absent without such files", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => json(keep)));
    const first = await renderApp("/", "ru");
    expect(await screen.findByRole("region", { name: "Старые файлы хранятся до 11 января 2027 г." })).toHaveTextContent("27 файлов");
    first.unmount();
    server.use(http.get("/api/attachments/kept", () => json({ files: 0, bytes: 0, until: null, tasks: [] })));
    await renderApp("/");
    expect(await tile("Tasks completed")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /Old files/ })).not.toBeInTheDocument();
  });

  it("shows the page without the notice when its strings do not arrive", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => json(keep)));
    const load = vi.spyOn(catalogue, "loadFullCatalogue").mockRejectedValue(new Error("offline"));
    await renderApp("/");
    expect(await tile("Tasks completed")).toBeVisible();
    expect(load).toHaveBeenCalled();
    expect(screen.queryByRole("region", { name: /Old files/ })).not.toBeInTheDocument();
    load.mockRestore();
  });

  it("does not hold back the page when the read fails", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => apiError(500, "internal")));
    await renderApp("/");
    expect(await tile("Tasks completed")).toBeVisible();
  });
});
