import { act, cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { OverviewNews } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { openOverviewBlocks } from "../../test/overviewBlocks";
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
const cameBack = () => writeVisit(owner.id, { at: Date.now() - 2 * HOUR, start: Date.now() - 2 * HOUR, look: morning });
const summary = () => screen.findByRole("region", { name: "Since your last visit" });
const noSummary = () => expect(screen.queryByRole("region", { name: /since your last visit|last 30 days/i })).not.toBeInTheDocument();
/** The page is up once its metrics are. */
const loaded = () => screen.findByRole("article", { name: "Tasks done" });

beforeEach(() => {
  localStorage.clear();
  openOverviewBlocks(owner.id);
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

  it("tells what failed first, then what finished, each line leading to its task", async () => {
    cameBack();
    blocked();
    const asked = serve({ failed: { tasks: [task("t3", "Send receipts")], more: false }, finished: { tasks: [task("t4", "Add login")], more: false } });
    const { container } = await renderApp("/");
    const card = await summary();
    expect(asked).toEqual([morning]);
    expect(within(card).getAllByRole("heading", { level: 3 }).map((h) => h.textContent)).toEqual(["Failed: 1", "Finished: 1"]);
    expect(within(card).getByRole("link", { name: "Send receipts" })).toHaveAttribute("href", "/tasks/t3");
    expect(within(card).getByRole("link", { name: "Add login" })).toHaveAttribute("href", "/tasks/t4");
    // What waits is first on the page and not repeated here; everything there is new, so no row says so.
    const waiting = screen.getByRole("list", { name: "Waiting for you" });
    expect(within(card).queryByRole("link", { name: /Waiting for you|Fix VAT export/ })).not.toBeInTheDocument();
    expect(screen.queryByText("New")).not.toBeInTheDocument();
    expect(waiting.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await expectAccessible(container);
  });

  it("marks what is new only beside what is not, from the moment the server counted from", async () => {
    cameBack();
    server.use(
      http.get("/api/blockers", () =>
        json({ generatedAt: serverNow, truncated: false, summary: { total: 2, mine: 2, byKind: {}, byWho: {} },
          blockers: [waitingBlocker("2026-12-07T10:00:00Z"),
            { ...waitingBlocker("2026-12-07T08:00:00Z"), id: "b2", taskId: "t9", title: "Older", where: { href: "/tasks/t9" } }] })),
    );
    // The server reads back less far than the visit asked for.
    serve({ since: "2026-12-07T09:30:00Z", clamped: true, finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    await screen.findByRole("region", { name: "In the last 30 days" });
    await waitFor(() => expect(screen.getAllByText("New")).toHaveLength(1));
  });

  it("tells a failed task whose row already waits above only there", async () => {
    cameBack();
    blocked();
    serve({ failed: { tasks: [task("t2", "Fix VAT export")], more: false } });
    await renderApp("/");
    await loaded();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow));
    noSummary();
  });

  it("shows three rows and says when there are more than it counted", async () => {
    cameBack();
    serve({ finished: { tasks: Array.from({ length: 50 }, (_, i) => task(`t${i}`, `Task ${i}`)), more: true } });
    await renderApp("/");
    const card = await summary();
    // KIN-680: nothing here asks for the person, so the block is a folded row that says how much there is.
    const toggle = within(card).getByRole("button", { name: "Since your last visit" });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    expect(card).toHaveTextContent("Finished: 50+");
    await userEvent.setup().click(toggle);
    expect(within(card).getByRole("heading", { name: "Finished: 50+" })).toBeInTheDocument();
    expect(within(card).getAllByRole("listitem")).toHaveLength(3);
    expect(within(card).getByRole("link", { name: "All finished tasks" })).toHaveAttribute("href", "/tasks?state=COMPLETED");
  });

  it("still says what failed when the person has shut the block (KIN-680)", async () => {
    cameBack();
    serve({ failed: { tasks: [task("t9", "Broke")], more: false }, finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    const card = await summary();
    await userEvent.setup().click(within(card).getByRole("button", { name: "Since your last visit" }));
    expect(card.querySelector(".section-summary")).toHaveTextContent(/Failed: 1.*Finished: 1/);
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

  it("survives a reload, and an open tab keeps what it shows while the next visit is noted", async () => {
    cameBack();
    const asked = serve({ finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    await summary();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow));
    cleanup();
    await renderApp("/");
    await summary();
    expect(asked).toEqual([morning, morning]);
    // Back at the open tab after an hour: nothing changes under the finger; the next opening reads from what was shown.
    vi.spyOn(Date, "now").mockReturnValue(Date.now() + HOUR);
    act(() => void fireEvent.pointerDown(window));
    expect(readVisit(owner.id)).toEqual(expect.objectContaining({ since: serverNow }));
    expect(asked).toEqual([morning, morning]);
    cleanup();
    await renderApp("/");
    await waitFor(() => expect(asked.at(-1)).toBe(serverNow));
  });

  it("reads in a background tab but writes nothing: nobody has seen it", async () => {
    cameBack();
    const before = readVisit(owner.id);
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    const asked = serve({ finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    await summary();
    expect(asked).toEqual([morning]);
    expect(readVisit(owner.id)).toEqual(before);
  });

  it("moves on for what was shown even when a part of what waits keeps failing", async () => {
    cameBack();
    server.use(http.get("/api/alerts", () => apiError(500, "internal", "internal error")));
    serve({ finished: { tasks: [task("t4", "Add login")], more: false } });
    await renderApp("/");
    await summary();
    await waitFor(() => expect(readVisit(owner.id)?.look).toBe(serverNow), { timeout: 5000 });
  });

  it("is kept on sign-out, for who signs out every evening", async () => {
    cameBack();
    serve();
    server.use(http.post("/api/auth/logout", () => new Response(null, { status: 204 })));
    const user = userEvent.setup();
    await renderApp("/");
    await loaded();
    await user.click(screen.getByRole("button", { name: /user menu/i }));
    await user.click(screen.getByRole("button", { name: "Sign out" }));
    await screen.findByRole("button", { name: "Sign in" });
    expect(readVisit(owner.id)).toEqual(expect.objectContaining({ since: morning }));
  });
});

describe("new things further down what waits (KIN-584)", () => {
  it("counts them in one line, with the way to all of them", async () => {
    cameBack();
    server.use(
      http.get("/api/blockers", () =>
        json({ generatedAt: serverNow, truncated: false, summary: { total: 9, mine: 9, byKind: {}, byWho: {} },
          blockers: Array.from({ length: 9 }, (_, i) => ({ ...waitingBlocker(`2026-12-07T10:0${i}:00Z`), id: `b${i}`, taskId: `t${i}`,
            title: `Waits ${i}`, where: { href: `/tasks/t${i}` } })) })),
    );
    // A failure whose row is not among those above stays under "Failed".
    serve({ failed: { tasks: [task("t0", "Waits 0"), task("t8", "Waits 8")], more: false } });
    await renderApp("/");
    const card = await summary();
    expect(within(card).getByRole("link", { name: "New in “Waiting for you”: 9" })).toHaveAttribute("href", "/inbox");
    expect(within(card).getByRole("heading", { name: "Failed: 1" })).toBeInTheDocument();
    expect(within(card).getAllByRole("link").map((a) => a.textContent)).toEqual(["New in “Waiting for you”: 9", "Waits 8"]);
  });
});
