import { act, cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { Me, Overview } from "../../api/types";
import * as catalogue from "../../i18n";
import { apiError, json, owner, server } from "../../test/msw";
import { openOverviewBlocks } from "../../test/overviewBlocks";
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

// Most of what is read here stands in a folded block (KIN-643): the tests look at it as after a person opened them.
beforeEach(() => openOverviewBlocks(owner.id));

describe("overview dashboard", () => {
  it("shows the key metrics with trends against the previous period", async () => {
    signedIn();
    serve();
    const { container } = await renderApp("/");
    const done = await tile("Tasks done");
    expect(within(done).getByText("12")).toBeInTheDocument();
    // KIN-185: the tile shows the short delta (one line); the period is named once over the row and, for screen
    // readers, in each delta.
    expect(screen.getByText("Changes vs the previous 7 days")).toBeInTheDocument();
    expect(delta(done)).toHaveTextContent(/^Up: \+3 vs the previous 7 days$/);
    expect(within(done).getByText("+3")).toBeVisible();
    const prs = await tile("Pull requests merged");
    expect(within(prs).getByText("4")).toBeInTheDocument();
    expect(delta(prs)).toHaveTextContent(/^Down: −2 vs the previous 7 days$/);
    expect(within(await tile("Agent hours")).getByText("12.5 hr")).toBeInTheDocument();
    const lead = await tile("Median lead time");
    expect(within(lead).getByText("3 hr 20 min")).toBeInTheDocument();
    expect(delta(lead)).toHaveTextContent(/^Down: −1 hr 40 min faster than the previous 7 days$/);
    await expectAccessible(container);
  });

  it("switches between 7 and 30 days", async () => {
    signedIn();
    const periods = serve();
    const user = userEvent.setup();
    await renderApp("/");
    expect(within(await tile("Tasks done")).getByText("12")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "7 days" })).toBeChecked();
    await user.click(screen.getByRole("radio", { name: "30 days" }));
    expect(await within(await tile("Tasks done")).findByText("40")).toBeInTheDocument();
    expect(delta(await tile("Tasks done"))).toHaveTextContent("+9 vs the previous 30 days");
    expect(screen.getByText("Changes vs the previous 30 days")).toBeInTheDocument();
    expect(periods).toEqual(["7d", "30d"]);
  });

  it("keeps the figures when the new period fails and says it was not applied (KIN-600)", async () => {
    signedIn();
    serve();
    const user = userEvent.setup();
    await renderApp("/");
    await screen.findByRole("article", { name: "Tasks done" });
    server.use(http.get("/api/overview", () => apiError(500, "internal")));
    await user.click(screen.getByRole("radio", { name: "30 days" }));
    expect(await screen.findByText(/could not be applied/)).toBeInTheDocument();
    expect(screen.getByRole("article", { name: "Tasks done" })).toBeInTheDocument();
  });

  it("says nothing about an empty period under a period that failed (KIN-600)", async () => {
    signedIn();
    serve({ ...busy, activity: [], tasksByState: [] });
    const user = userEvent.setup();
    await renderApp("/");
    await screen.findByText(/Nothing happened in the last 7 days yet/);
    server.use(http.get("/api/overview", () => apiError(500, "internal")));
    await user.click(await screen.findByRole("radio", { name: "30 days" }));
    await screen.findByText(/could not be applied/);
    expect(screen.queryByText(/Nothing happened in the last 7 days yet/)).not.toBeInTheDocument();
  });

  it.each([["failed", () => apiError(500, "internal")], ["were cut", () => json({ generatedAt: "2026-12-07T12:00:00Z", blockers: [], truncated: true, summary: { total: 501, mine: 0, byKind: {}, byWho: {} } })]] as const)(
    "does not count stopped tasks as waiting for a person when the blockers %s (KIN-590)", async (_, blockers) => {
      signedIn();
      serve({ ...busy, tasksByState: [{ state: "BLOCKED", count: 4 }, { state: "COMPLETED", count: 2 }] });
      server.use(http.get("/api/blockers", blockers));
      await renderApp("/");
      const states = await screen.findByRole("list", { name: "Tasks by state" });
      expect(within(states).queryByText("Waiting for you")).toBeNull();
      expect(within(states).getByText("Stopped, reason not read").closest("li")).toHaveTextContent("4");
      expect(screen.getByText(/Not everything that holds the tasks is known/)).toBeInTheDocument();
    });

  it("shows tasks by state, agent hours per day with a data table, and recent activity with links", async () => {
    signedIn();
    serve();
    const { container } = await renderApp("/");
    const states = await screen.findByRole("list", { name: "Tasks by state" });
    expect(within(states).getByText("In progress").closest("li")).toHaveTextContent("3");
    expect(within(states).getByText("Done").closest("li")).toHaveTextContent("12");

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
    const more = within(feed).getByRole("button", { name: "All (8)" });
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
    expect(within(ru).getByRole("button", { name: "Все (8)" })).toBeInTheDocument();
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
      expect(within(feed).getByRole("button", { name: "All (6)" })).toBeInTheDocument();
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
    expect(within(ru).getByText("Запрошено одобрение · Слияние в dev")).toBeInTheDocument();
  });

  it("is scoped for members: no capacity and no integrations", async () => {
    signedIn({ ...owner, role: "user" });
    serve({ ...busy, runners: null });
    await renderApp("/");
    expect(await tile("Tasks done")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Waiting for you" })).toBeVisible();
    expect(screen.getByRole("region", { name: "Working now" })).toBeVisible();
    expect(screen.queryByRole("region", { name: "Capacity" })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "Integrations" })).not.toBeInTheDocument();
  });

  it("shows a first-run state that links to the setup guide when there are no projects", async () => {
    signedIn();
    serve({ ...busy, projects: 0, tasksByState: [], activity: [] });
    const { container } = await renderApp("/");
    const empty = await screen.findByRole("region", { name: "No projects yet" });
    expect(within(empty).getByRole("link", { name: "Open the step-by-step setup" })).toHaveAttribute("href", "/setup");
    expect(screen.queryByRole("article", { name: "Tasks done" })).not.toBeInTheDocument();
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
    expect(none).toHaveClass("stat-words"); // KIN-268: words wrap, a figure's one-line ellipsis would cut them
  });

  it("shows loading skeletons, then an error with retry", async () => {
    signedIn();
    let fail = true;
    server.use(http.get("/api/overview", () => (fail ? apiError(500, "internal") : json(busy))));
    const user = userEvent.setup();
    await renderApp("/");
    expect((await screen.findByText("Loading metrics")).parentElement).toHaveAttribute("aria-busy", "true");
    expect(await screen.findByRole("alert")).toHaveTextContent(/went wrong on the server/i);
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(await tile("Tasks done")).toBeInTheDocument();
  });

  it("holds the blocks' places while they load and shows them together (KIN-187)", async () => {
    signedIn();
    let answer = () => {};
    const held = new Promise<void>((r) => (answer = r));
    server.use(http.get("/api/overview", () => json(busy)), http.get("/api/agent-queues", () => held.then(() => apiError(500, "internal"))));
    await renderApp("/");
    await screen.findByText("Loading metrics");
    // What waits, what runs and the stack of folded blocks (KIN-643).
    expect(document.querySelectorAll(".skeleton-card")).toHaveLength(3);
    expect(document.querySelector(".overview[hidden]")).not.toBeNull();
    answer();
    expect(await tile("Tasks done")).toBeVisible();
    expect(screen.queryByText("Loading metrics")).not.toBeInTheDocument();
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

  it("does not hold the page back for one answer that never comes", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/storage/overview", () => new Promise<Response>(() => {})));
    await renderApp("/");
    expect(await tile("Tasks done")).toBeVisible();
    expect(within(screen.getByRole("region", { name: "Capacity" })).getByText("Loading…")).toBeInTheDocument();
  });

  it("keeps the numbers but says so when a refresh fails, with retry", async () => {
    signedIn();
    let fail = false;
    server.use(http.get("/api/overview", () => (fail ? apiError(500, "internal") : json(busy))));
    const user = userEvent.setup();
    const { client } = await renderApp("/");
    expect(within(await tile("Tasks done")).getByText("12")).toBeInTheDocument();
    fail = true;
    await act(() => client.refetchQueries({ queryKey: ["overview"] })); // the minute's background refresh
    expect(await screen.findByText(/This may be out of date/)).toBeInTheDocument();
    expect(within(await tile("Tasks done")).getByText("12")).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(screen.queryByText(/This may be out of date/)).not.toBeInTheDocument());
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
    expect(delta(await tile("Median lead time"))).toHaveTextContent(/^Up: \+57 min slower than the previous 7 days$/);
    expect(delta(await tile("Pull requests merged"))).toHaveTextContent(/^No change vs the previous 7 days$/);
  });

  it.each([1440, 390])("goes from what waits to what runs, the capacity, the metrics and the details at %i px (KIN-273)", async (width) => {
    const restore = stubViewport(width);
    try {
      signedIn();
      setupPending();
      serve();
      await renderApp("/");
      await tile("Tasks done");
      const names = screen.getAllByRole("region").map((r) => r.querySelector("h2")?.textContent);
      expect(names.filter((n) => n && n !== "Notifications")).toEqual([
        "Waiting for you", "Finish setup 1/6", "Working now", "Capacity", "Key metrics", "Agent hours per day", "Tasks by state", "Integrations",
        "Recent activity",
      ]);
    } finally {
      restore();
    }
  });

  it("is in Russian too", async () => {
    signedIn();
    serve();
    await renderApp("/", "ru");
    const done = await tile("Готовых задач");
    expect(delta(done)).toHaveTextContent(/^Рост: \+3 по сравнению с предыдущими 7 дн\.$/);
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
    openOverviewBlocks(owner.id);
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
    const card = await screen.findByRole("region", { name: "Первое изменение слито" });
    expect(within(card).getByRole("link", { name: "Открыть задачу" })).toHaveAttribute("href", "/tasks/t1");
    window.localStorage.clear();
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
    expect(await tile("Tasks done")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /Old files/ })).not.toBeInTheDocument();
  });

  it("shows the page without the notice when its strings do not arrive", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => json(keep)));
    const load = vi.spyOn(catalogue, "loadFullCatalogue").mockRejectedValue(new Error("offline"));
    await renderApp("/");
    expect(await tile("Tasks done")).toBeVisible();
    expect(load).toHaveBeenCalled();
    expect(screen.queryByRole("region", { name: /Old files/ })).not.toBeInTheDocument();
    load.mockRestore();
  });

  it("does not hold back the page when the read fails", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/attachments/kept", () => apiError(500, "internal")));
    await renderApp("/");
    expect(await tile("Tasks done")).toBeVisible();
  });
});

// KIN-575: the project chat is one tap from the Overview for whoever manages a project, and only for them.
describe("overview: the way into the project chat", () => {
  const projects = (...roles: string[]) =>
    server.use(http.get("/api/projects", () => json(roles.map((myRole, i) => ({ id: `p${i + 1}`, name: `Shop ${i + 1}`, myRole, canStartAgent: true, createdAt: "2026-12-01T00:00:00Z" })))));

  it("links one managed project's chat directly, on a phone too", async () => {
    signedIn();
    serve();
    projects("project_admin", "developer");
    const restore = stubViewport(390);
    const { container } = await renderApp("/?view=overview"); // KIN-657: a phone opens "/" with the chat
    const link = await screen.findByRole("link", { name: "Project chat" });
    expect(link).toHaveAttribute("href", "/projects/p1/chat");
    expect(screen.queryByRole("button", { name: "Project chat" })).not.toBeInTheDocument();
    await expectAccessible(container);
    restore();
  });

  it("offers several managed projects in a menu (RU)", async () => {
    signedIn();
    serve();
    projects("owner", "developer", "owner");
    server.use(http.get("/api/projects/p3", () => apiError(404, "not_found")));
    const user = userEvent.setup();
    await renderApp("/", "ru");
    await user.click(await screen.findByRole("button", { name: "Чат проекта" }));
    const menu = await screen.findByRole("menu", { name: "Чат проекта" });
    expect(within(menu).getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Shop 1", "Shop 3"]);
    await user.click(within(menu).getByRole("menuitem", { name: "Shop 3" }));
    // The choice lands on that project's chat address (here the server says the project is gone).
    expect(await screen.findByRole("heading", { level: 1, name: "Проект не найден" })).toBeInTheDocument();
  });

  it("offers nothing to who manages no project", async () => {
    signedIn({ ...owner, role: "user" });
    serve();
    projects("developer", "viewer");
    await renderApp("/");
    await screen.findByRole("region", { name: "Recent activity" });
    expect(screen.queryByRole("link", { name: "Project chat" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Project chat" })).not.toBeInTheDocument();
  });
});

// KIN-643: blocks told apart; only what is needed at once is open, the rest is one row each with its summary.
describe("the overview's blocks", () => {
  const head = (name: string) => screen.findByRole("button", { name });
  const isOpen = (b: HTMLElement) => b.getAttribute("aria-expanded") === "true";
  const FOLDED = ["Capacity", "Key metrics", "Agent hours per day", "Tasks by state", "Integrations", "Recent activity"];

  beforeEach(() => window.localStorage.clear());

  it("shows what waits and what runs, and folds the rest under its summary, loading nothing away", async () => {
    signedIn();
    serve();
    const { container } = await renderApp("/");
    expect(await head("Key metrics")).toHaveAccessibleDescription("7 days Tasks done: 12 Pull requests merged: 4");
    // What is needed at once is there without a click: these blocks do not fold.
    for (const name of [/^Waiting for you/, /^Working now/]) {
      const region = screen.getByRole("region", { name });
      expect(within(region).queryByRole("button", { expanded: false })).not.toBeInTheDocument();
      expect(region).toHaveClass("section-block");
    }
    expect(isOpen(await head("Agent hours per day"))).toBe(false);
    expect(await head("Agent hours per day")).toHaveAccessibleDescription("12.5 hr");
    expect(await head("Tasks by state")).toHaveAccessibleDescription("Total: 16 Failed: 1");
    expect(await head("Recent activity")).toHaveAccessibleDescription("Events: 3");
    for (const name of FOLDED.filter((n) => n !== "Capacity")) expect(isOpen(await head(name))).toBe(false);
    expect(screen.queryByRole("article", { name: "Tasks done" })).not.toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "Tasks by state" })).not.toBeInTheDocument();
    // Nothing is lost: one stack holds them all, in order.
    const stack = container.querySelector<HTMLElement>(".section-stack")!;
    expect([...stack.querySelectorAll("h2")].map((h) => h.textContent)).toEqual(FOLDED);
    await expectAccessible(container);
  });

  it("opens a block with one click and remembers it for this person", async () => {
    signedIn();
    serve();
    const user = userEvent.setup();
    const first = await renderApp("/");
    await user.click(await head("Tasks by state"));
    expect(screen.getByRole("list", { name: "Tasks by state" })).toBeInTheDocument();
    expect(window.localStorage.getItem(`kindevai.section.overview.states.${owner.id}`)).toBe("open");
    first.unmount();
    await renderApp("/");
    expect(isOpen(await head("Tasks by state"))).toBe(true);
    expect(isOpen(await head("Recent activity"))).toBe(false);
  });

  it("opens the capacity by itself while a machine needs a look", async () => {
    signedIn();
    serve();
    server.use(http.get("/api/runners", () => json([])));
    await renderApp("/");
    const capacity = await head("Capacity");
    await waitFor(() => expect(isOpen(capacity)).toBe(true));
    expect(screen.getByRole("link", { name: "Add a machine" })).toBeInTheDocument();
  });

  it("keeps saying so when the person has shut it", async () => {
    window.localStorage.setItem(`kindevai.section.overview.capacity.${owner.id}`, "closed");
    signedIn();
    serve();
    server.use(http.get("/api/runners", () => json([])));
    await renderApp("/");
    const capacity = await head("Capacity");
    await waitFor(() => expect(capacity).toHaveAccessibleDescription(/Machines online: 0 of 0/));
    expect(isOpen(capacity)).toBe(false);
  });

  it("opens the metrics on a failed read", async () => {
    signedIn();
    server.use(http.get("/api/overview", () => apiError(500, "internal")));
    await renderApp("/");
    const metrics = await head("Key metrics");
    await waitFor(() => expect(isOpen(metrics)).toBe(true));
    expect(screen.getByRole("alert")).toBeInTheDocument();
    await userEvent.click(metrics);
    expect(metrics).toHaveAccessibleDescription("Could not load");
  });

  it("has the summaries in Russian, the days in their plural form", async () => {
    signedIn();
    serve({ ...busy, tasksCompleted: { current: 21, previous: 9 }, prsMerged: { current: 2, previous: 6 } });
    await renderApp("/", "ru");
    expect(await head("Ключевые показатели")).toHaveAccessibleDescription("7 дней Готовых задач: 21 Слито пул-реквестов: 2");
    expect(await head("Задачи по состояниям")).toHaveAccessibleDescription("Всего: 16 С ошибкой: 1");
    expect(await head("Последние события")).toHaveAccessibleDescription("Событий: 3");
  });
});
