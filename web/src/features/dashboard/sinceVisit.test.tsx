import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { OverviewNews } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { readVisit, writeVisit } from "./since";

const HOUR = 3_600_000;
const morning = "2026-12-07T09:00:00Z";
const serverNow = "2026-12-07T15:00:00Z";
const task = (taskId: string, taskTitle: string) => ({ taskId, projectId: "p1", taskTitle, at: "2026-12-07T11:00:00Z" });
const none = { tasks: [], more: false };

/** The server's answer to each read, and the moments asked for. */
function serve(over: Partial<OverviewNews> = {}) {
  const asked: (string | null)[] = [];
  server.use(
    http.get("/api/overview/news", ({ request }) => {
      const since = new URL(request.url).searchParams.get("since");
      asked.push(since);
      return json({ now: serverNow, since, clamped: false, finished: none, failed: none, ...(since ? over : {}) });
    }),
  );
  return asked;
}

const projects = () =>
  server.use(
    http.get("/api/overview", () =>
      json({ period: "7d", from: "2026-12-01T00:00:00Z", to: serverNow, projects: 2, tasksCompleted: { current: 1, previous: 0 },
        prsMerged: { current: 0, previous: 0 }, agentSeconds: { current: 0, previous: 0 }, leadTimeSeconds: { current: null, previous: null },
        approvalsWaiting: 0, openAlerts: 0, runners: null, tasksByState: [], agentSecondsByDay: [], activity: [] }),
    ),
  );

const waitingBlocker = (since: string) => ({ id: "b1", kind: "failed", projectId: "p1", projectName: "Web", title: "Fix VAT export", taskId: "t2",
  since, who: { kind: "role", id: "project_admin" }, action: "retry_task", where: { href: "/tasks/t2" }, impact: 1, actionable: true, mine: true });
const blocked = (since = "2026-12-07T10:00:00Z") =>
  server.use(
    http.get("/api/blockers", () =>
      json({ generatedAt: serverNow, blockers: [waitingBlocker(since)], summary: { total: 1, mine: 1, byKind: {}, byWho: {} }, truncated: false })),
  );

/** The person was last here two hours ago and saw the page as of the morning. */
const cameBack = () => writeVisit(owner.id, { at: Date.now() - 2 * HOUR, look: morning });
const summary = () => screen.findByRole("region", { name: "Since your last visit" });
const noSummary = () => expect(screen.queryByRole("region", { name: /since your last visit|last 30 days/i })).not.toBeInTheDocument();
/** The page is up once its metrics are. */
const loaded = () => screen.findByRole("article", { name: "Tasks completed" });

beforeEach(() => {
  localStorage.clear();
  server.use(http.get("/api/auth/me", () => json(owner)));
  projects();
});
afterEach(() => vi.restoreAllMocks());

describe("since your last visit (KIN-584)", () => {
  it("is not there on a first visit, which only remembers the server's time", async () => {
    const asked = serve();
    await renderApp("/");
    await loaded();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow));
    expect(asked).toEqual([null]);
    noSummary();
  });

  it("tells what waits first, then what failed, then what finished, each line leading to its task", async () => {
    cameBack();
    blocked();
    const asked = serve({ failed: { tasks: [task("t3", "Send receipts")], more: false }, finished: { tasks: [task("t4", "Add login")], more: false } });
    const { container } = await renderApp("/");
    const card = await summary();
    expect(asked).toEqual([morning]);
    expect(within(card).getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual(
      ["New in “Waiting for you”: 1", "Failed: 1", "Finished: 1"]);
    expect(within(card).getByRole("link", { name: "Send receipts" })).toHaveAttribute("href", "/tasks/t3");
    expect(within(card).getByRole("link", { name: "Add login" })).toHaveAttribute("href", "/tasks/t4");
    // What waits comes first on the page, marked, and is not listed twice.
    const waiting = screen.getByRole("list", { name: "Waiting for you" });
    expect(within(waiting).getByText("New")).toBeInTheDocument();
    expect(within(card).queryByRole("link", { name: "Fix VAT export" })).not.toBeInTheDocument();
    expect(waiting.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await expectAccessible(container);
  });

  it("tells a failed task that waits for the person once, and marks nothing that waited before", async () => {
    cameBack();
    blocked("2026-12-06T10:00:00Z");
    serve({ failed: { tasks: [task("t2", "Fix VAT export")], more: false } });
    await renderApp("/");
    expect(within(await summary()).getByRole("link", { name: "Fix VAT export" })).toBeInTheDocument();
    expect(screen.queryByText("New")).not.toBeInTheDocument();
    cleanup();
    blocked();
    await renderApp("/");
    const card = await summary();
    expect(within(card).queryByRole("heading", { name: /^Failed/ })).not.toBeInTheDocument();
    expect(within(card).getByRole("heading", { name: "New in “Waiting for you”: 1" })).toBeInTheDocument();
  });

  it("shows three rows and says when there are more than it counted", async () => {
    cameBack();
    serve({ finished: { tasks: Array.from({ length: 50 }, (_, i) => task(`t${i}`, `Task ${i}`)), more: true } });
    await renderApp("/");
    const card = await summary();
    expect(within(card).getByRole("heading", { name: "Finished: 50+" })).toBeInTheDocument();
    expect(within(card).getAllByRole("listitem")).toHaveLength(3);
    expect(within(card).getByRole("link", { name: "All finished tasks" })).toHaveAttribute("href", "/tasks?state=COMPLETED");
  });

  it("says 30 days after a long absence", async () => {
    cameBack();
    serve({ clamped: true, finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    expect(await screen.findByRole("region", { name: "In the last 30 days" })).toBeInTheDocument();
  });

  it("takes no room when nothing changed", async () => {
    cameBack();
    serve();
    await renderApp("/");
    await loaded();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow));
    noSummary();
  });

  it("leaves the Overview alone and uses up no news when its read fails", async () => {
    cameBack();
    server.use(http.get("/api/overview/news", () => apiError(500, "internal", "internal error")));
    await renderApp("/");
    await loaded();
    noSummary();
    expect(readVisit(owner.id)).toEqual(expect.objectContaining({ since: morning }));
    expect(readVisit(owner.id)?.look).toBeUndefined();
  });

  it("survives a reload, and moves on only after 30 minutes away", async () => {
    cameBack();
    const asked = serve({ finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    await summary();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow));
    cleanup();
    await renderApp("/");
    await summary();
    expect(asked).toEqual([morning, morning]);
    // An open tab, come back to after an hour: the next visit starts from what this one showed.
    const later = Date.now() + HOUR;
    vi.spyOn(Date, "now").mockReturnValue(later);
    act(() => void fireEvent.pointerDown(window));
    await waitFor(() => expect(asked.at(-1)).toBe(serverNow));
  });

  it("is forgotten on sign-out", async () => {
    cameBack();
    serve();
    server.use(http.post("/api/auth/logout", () => new Response(null, { status: 204 })));
    const user = userEvent.setup();
    await renderApp("/");
    await loaded();
    await user.click(screen.getByRole("button", { name: /user menu/i }));
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await waitFor(() => expect(readVisit(owner.id)).toBeUndefined());
  });
});

describe("new things further down what waits (KIN-584)", () => {
  it("names those the card above does not show, and says where the others are", async () => {
    cameBack();
    server.use(
      http.get("/api/blockers", () =>
        json({ generatedAt: serverNow, truncated: false, summary: { total: 9, mine: 9, byKind: {}, byWho: {} },
          blockers: Array.from({ length: 9 }, (_, i) => ({ ...waitingBlocker(`2026-12-07T10:0${i}:00Z`), id: `b${i}`, taskId: `t${i}`,
            title: `Waits ${i}`, where: { href: `/tasks/t${i}` } })) })),
    );
    // The ninth line of what waits is named nowhere, so its failure stays under "Failed".
    serve({ failed: { tasks: [task("t0", "Waits 0"), task("t6", "Waits 6"), task("t8", "Waits 8")], more: false } });
    await renderApp("/");
    const card = await summary();
    expect(within(card).getByRole("heading", { name: "Failed: 1" })).toBeInTheDocument();
    expect(within(card).getByRole("heading", { name: "New in “Waiting for you”: 9" })).toBeInTheDocument();
    expect(within(card).getByText("Marked “New” above: 5. Further down the list:")).toBeInTheDocument();
    expect(within(card).getAllByRole("link").map((a) => a.textContent)).toEqual(["Waits 5", "Waits 6", "Waits 7", "Waits 8"]);
  });
});
