import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http } from "msw";
import { describe, expect, it } from "vitest";
import type { Alert, Approval, ApprovalDetail, Blocker, BlockerList, Me } from "../../api/types";
import { apiError, json, owner, server } from "../../test/msw";
import { expectAccessible, expectStatus, renderApp } from "../../test/render";
import { lookAtThePage } from "../../test/time";

const alice: Me = { id: "u2", login: "alice", role: "user", mustChangePassword: false };
const HASH = "2".repeat(64);
const plan: Approval = {
  id: "a1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing tables", planRevision: 2, planHash: HASH,
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-11-24T10:00:00Z", decidedAt: null,
};
const merge: Approval = { ...plan, id: "a2", scope: "integrate_dev" };
const held: Blocker = {
  id: "approval_plan/t1/a1", kind: "approval_plan", projectId: "p1", projectName: "Alpha", title: "Add billing tables", taskId: "t1",
  taskState: "AWAITING_APPROVAL", since: "2026-11-24T10:00:00Z", who: { kind: "owner" }, action: "approve_plan",
  where: { href: "/approvals/a1" }, impact: 1, actionable: true, mine: true,
};
const ci: Blocker = {
  ...held, id: "ci_failing/t5", kind: "ci_failing", title: "Settle payouts", taskId: "t5", taskState: "BLOCKED", who: { kind: "role", id: "project_admin" },
  action: "resume_ci", where: { href: "/tasks/t5#ci" }, issue: { provider: "local", key: "PAY-5" },
};
const offline: Alert = {
  id: "A1", kind: "runner_unreachable", severity: "warning", subject: "r1", details: { runnerId: "r1" }, state: "OPEN", occurrences: 1,
  firstSeenAt: "2026-11-25T10:00:00Z", lastSeenAt: "2026-11-25T10:20:00Z", ackedAt: null, closedAt: null, canManage: true,
};
const blocked: Alert = { ...offline, id: "A2", kind: "task_blocked", subject: "t5", projectId: "p1", projectName: "Alpha",
  details: { taskId: "t5", reason: "ci" }, names: { t5: "Settle payouts" } };

const detail: ApprovalDetail = {
  approval: plan, task: { id: "t1", title: plan.taskTitle, state: "AWAITING_APPROVAL", planRevision: 2 },
  revision: { number: 2, hash: HASH, risk: "L2", createdBy: "planner", createdAt: plan.requestedAt,
    plan: { summary: "Tables", risk: "L2", maxParallel: 1, steps: [], tests: [], contracts: [], migrations: [], docs: [] } },
  previous: null, changes: [], related: [plan, merge], canDecide: true,
};

const blockers = (list: Blocker[]): BlockerList => ({
  generatedAt: plan.requestedAt, blockers: list, summary: { total: list.length, mine: list.length, byKind: {}, byWho: {} }, truncated: false,
});

/** Signs in and answers the three sources; returns every write the app makes. */
function serve({ me = owner, approvals = [plan, merge], holds = [held, ci], alerts = [offline, blocked] }: {
  me?: Me; approvals?: Approval[]; holds?: Blocker[]; alerts?: Alert[];
} = {}) {
  const writes: string[] = [];
  let left = alerts;
  server.use(
    http.get("/api/auth/me", () => json(me)),
    http.get("/api/approvals", () => json(approvals)),
    http.get("/api/approvals/a1", () => json(detail)),
    http.get("/api/blockers", () => json(blockers(holds))),
    http.get("/api/alerts", () => json(left)),
    http.post("/api/*", ({ request }) => {
      const { pathname } = new URL(request.url);
      writes.push(pathname);
      const id = /^\/api\/alerts\/([^/]+)\//.exec(pathname)?.[1];
      const state: Alert["state"] = pathname.endsWith("/acknowledge") ? "ACKNOWLEDGED" : "RESOLVED";
      left = left.map((a) => (a.id === id ? { ...a, state } : a)).filter((a) => a.state !== "RESOLVED");
      return json({});
    }),
  );
  return writes;
}

const entry = (name: string | RegExp) => screen.findByRole("article", { name });
const menu = () => screen.getByRole("navigation", { name: "Main" });

describe("Waiting for you", () => {
  it("is one list with a task once, and the menu counts the same entries", async () => {
    serve();
    const { container } = await renderApp("/inbox");
    const task = await entry("Add billing tables");
    expect(task.closest("ul")).toHaveClass("card-rows"); // rows in compact density (KIN-466)
    expect(screen.getAllByRole("article").map((a) => within(a).getByRole("heading", { level: 2 }).textContent)).toEqual([
      "Add billing tables", "Settle payouts", "Machine r1 is unreachable (no heartbeats)",
    ]);
    expect(within(task).getByRole("link", { name: "Add billing tables" })).toHaveAttribute("href", "/tasks/t1");
    expect(within(task).getByText("Alpha")).toBeInTheDocument();
    // The blocker and the alert of one task are under it.
    const stuck = await entry("Settle payouts");
    expect(within(stuck).getByRole("link", { name: /^Open CI status/ })).toHaveAttribute("href", "/tasks/t5#ci");
    expect(within(stuck).getByRole("button", { name: /^Got it/ })).toBeInTheDocument();
    expect(within(menu()).getByRole("link", { name: "Waiting 3 items" })).toHaveAttribute("href", "/inbox");
    const filters = screen.getByRole("navigation", { name: "Show what waits" });
    expect(within(filters).getAllByRole("link").map((a) => a.textContent)).toEqual([
      "All 33 items", "Decisions 11 item", "Blockers 22 items", "Alerts 22 items",
    ]);
    await expectAccessible(container);
  });

  it("marks what comes while the page is open, and nothing of the first answer (KIN-341)", async () => {
    serve({ approvals: [], holds: [ci], alerts: [] });
    const { client } = await renderApp("/inbox");
    const row = async (name: string) => (await entry(name)).closest("li");
    expect(await row("Settle payouts")).not.toHaveAttribute("data-fresh");
    serve({ holds: [held, ci], alerts: [] });
    await act(() => client.invalidateQueries());
    expect(await row("Add billing tables")).toHaveAttribute("data-fresh", "true");
    expect(await row("Settle payouts")).not.toHaveAttribute("data-fresh");
  });

  it("groups both requests of a task and says which one cannot be decided yet", async () => {
    serve({ alerts: [] });
    await renderApp("/inbox");
    const task = await entry("Add billing tables");
    expect(within(task).getByRole("link", { name: "Review and decide (Run the plan: Add billing tables)" })).toHaveAttribute("href", "/approvals/a1");
    expect(within(task).getByRole("link", { name: "Open (Merge into dev: Add billing tables)" })).toHaveAttribute("href", "/approvals/a2");
    expect(within(task).getByText("You can decide after CI and the review have passed.")).toBeInTheDocument();
    expect(within(task).getAllByText(/plan version 2/)).toHaveLength(2);
    expect(within(task).getAllByText("L2")).toHaveLength(2);
  });

  it("deals with an alert from its row and moves the focus on", async () => {
    const writes = serve({ approvals: [], holds: [], alerts: [offline, { ...offline, id: "A3", subject: "r2" }] });
    const user = userEvent.setup();
    await renderApp("/inbox");
    const row = await entry(/Machine r1/);
    await user.click(within(row).getByRole("button", { name: /^More actions/ }));
    expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Resolve", "Dismiss"]);
    await user.keyboard("{Escape}");
    await user.click(within(row).getByRole("button", { name: /^Got it/ }));
    await expectStatus("Alert marked as seen.");
    expect(writes).toEqual(["/api/alerts/A1/acknowledge"]);
    expect(screen.queryByRole("article", { name: /Machine r1/ })).not.toBeInTheDocument();
    await waitFor(() => expect((document.activeElement as HTMLElement).textContent).toMatch(/^Machine r2.*Platform/));

    await user.click(within(await entry(/Machine r2/)).getByRole("button", { name: /^More actions/ }));
    await user.click(screen.getByRole("menuitem", { name: "Resolve" }));
    expect(await screen.findByRole("region", { name: "Nothing waits for you" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("heading", { level: 1 })).toHaveFocus());
  });

  it("puts an alert back with the reason when the server refuses", async () => {
    serve({ approvals: [], holds: [], alerts: [offline] });
    server.use(http.post("/api/alerts/A1/acknowledge", () => apiError(403, "forbidden")));
    await renderApp("/inbox");
    await userEvent.setup().click(await screen.findByRole("button", { name: /^Got it/ }));
    expect(within(await entry(/Machine r1/)).getByRole("alert")).toHaveTextContent(/permission/i);
    const row = await entry(/Machine r1/);
    expect(row.closest("li")).not.toHaveAttribute("data-fresh"); // it is back, not new (KIN-341)
    await waitFor(() => expect(row.closest("li")!.contains(document.activeElement)).toBe(true));
  });

  it("names the task of a request that stands under another task of the same card", async () => {
    const issue = { provider: "local" as const, key: "PAY-4" };
    serve({
      approvals: [plan, { ...plan, id: "a7", taskId: "t7", taskTitle: "Add billing tables, second try" }],
      holds: [{ ...held, issue }, { ...held, id: "b7", taskId: "t7", issue, where: { href: "/approvals/a7" } }],
      alerts: [],
    });
    await renderApp("/inbox");
    const card = await entry("Add billing tables");
    expect(within(card).getByText("Add billing tables, second try")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Review and decide (Run the plan: Add billing tables, second try)" })).toHaveAttribute("href", "/approvals/a7");
  });

  it("says in Decisions when it is unknown what can be decided", async () => {
    serve({ alerts: [] });
    server.use(http.get("/api/blockers", () => apiError(500, "internal")));
    await renderApp("/approvals");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not loaded: Blockers.");
    expect(await entry("Add billing tables")).toBeInTheDocument();
  });

  it("is good news when nothing waits, in both languages", async () => {
    serve({ approvals: [], holds: [], alerts: [] });
    const { container, unmount } = await renderApp("/inbox");
    const empty = await screen.findByRole("region", { name: "Nothing waits for you" });
    expect(empty.querySelector("svg.kibi")).toHaveAttribute("data-mood", "success");
    expect(within(empty).getByRole("link", { name: "See what the agents do" })).toHaveAttribute("href", "/queues");
    expect(within(menu()).getByRole("link", { name: "Waiting" })).toBeInTheDocument(); // no counter
    await expectAccessible(container);
    unmount();
    await renderApp("/inbox", "ru");
    expect(await screen.findByRole("region", { name: "Вас ничего не ждёт" })).toBeInTheDocument();
  });

  it("does not call an incomplete list empty", async () => {
    serve({ approvals: [], holds: [], alerts: [] });
    server.use(http.get("/api/alerts", () => apiError(500, "internal")));
    await renderApp("/inbox");
    expect(await screen.findByRole("alert")).toHaveTextContent("Not loaded: Alerts.");
    expect(screen.queryByRole("region", { name: "Nothing waits for you" })).not.toBeInTheDocument();
    server.use(http.get("/api/alerts", () => json([])));
    await userEvent.setup().click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByRole("region", { name: "Nothing waits for you" })).toBeInTheDocument();
  });

  it("keeps the history of decisions and its filter in the URL", async () => {
    serve();
    const asked: (string | null)[] = [];
    server.use(
      http.get("/api/approvals", ({ request }) => {
        const state = new URL(request.url).searchParams.get("state");
        asked.push(state);
        return json(state === "decided" ? [{ ...plan, id: "a0", state: "approved", decidedAt: plan.requestedAt }] : [plan]);
      }),
    );
    await renderApp("/approvals?state=decided");
    const table = await screen.findByRole("table", { name: "Approvals" });
    expect(within(table).getByText("Approved")).toBeInTheDocument();
    await userEvent.setup().click(screen.getByRole("radio", { name: "Waiting" }));
    expect(await entry("Add billing tables")).toBeInTheDocument();
    expect(asked).toContain("decided");
  });
});

// KIN-628: the blocker and the alert about one stop of one task are one entry.
describe("one cause, one entry", () => {
  const stuck = () => entry("Settle payouts");
  const lines = (row: HTMLElement) => within(row).getAllByRole("listitem");

  it("shows the blocker with its action and the alert's button, and the counters agree", async () => {
    serve({ approvals: [], holds: [ci], alerts: [blocked] });
    const { container } = await renderApp("/inbox");
    const row = await stuck();
    expect(lines(row)).toHaveLength(1);
    expect(within(row).getByText("CI failed on the pull request")).toBeInTheDocument();
    expect(within(row).getByText(/Blocker · Alert/)).toBeInTheDocument();
    expect(within(row).getByRole("link", { name: /^Open CI status/ })).toHaveAttribute("href", "/tasks/t5#ci");
    expect(within(row).getByRole("button", { name: /^Got it: .*Settle payouts/ })).toBeInTheDocument();
    expect(within(menu()).getByRole("link", { name: "Waiting 1 item" })).toBeInTheDocument();
    const filters = screen.getByRole("navigation", { name: "Show what waits" });
    // Each filter counts its own page, and the alert is still in the Alert Center.
    expect(within(filters).getAllByRole("link").map((a) => a.textContent)).toEqual(["All 11 item", "Decisions", "Blockers 11 item", "Alerts 11 item"]);
    await expectAccessible(container);
  });

  it("acknowledges the alert from the joined entry; the blocker stays and keeps the focus", async () => {
    const writes = serve({ approvals: [], holds: [ci], alerts: [blocked] });
    await renderApp("/inbox");
    const user = userEvent.setup();
    await user.click(within(await stuck()).getByRole("button", { name: /^Got it/ }));
    await expectStatus("Alert marked as seen.");
    expect(writes).toEqual(["/api/alerts/A2/acknowledge"]);
    const row = await stuck();
    expect(within(row).queryByRole("button", { name: /^Got it/ })).not.toBeInTheDocument();
    expect(within(row).getByRole("link", { name: /^Open CI status/ })).toBeInTheDocument();
    await waitFor(() => expect(row.closest("li")!.contains(document.activeElement)).toBe(true));
  });

  it("says in the joined entry why the server refused", async () => {
    serve({ approvals: [], holds: [ci], alerts: [blocked] });
    server.use(http.post("/api/alerts/A2/acknowledge", () => apiError(403, "forbidden")));
    await renderApp("/inbox");
    await userEvent.setup().click(await screen.findByRole("button", { name: /^Got it/ }));
    expect(within(await stuck()).getByRole("alert")).toHaveTextContent(/permission/i);
    expect(lines(await stuck())).toHaveLength(1);
  });

  it.each([
    ["blockers", "/api/blockers", /^Got it/],
    ["alerts", "/api/alerts", /^Open CI status/],
  ])("shows the other list in full when the %s do not load", async (_, path, name) => {
    serve({ approvals: [], holds: [ci], alerts: [blocked] });
    server.use(http.get(path, () => apiError(500, "internal")));
    await renderApp("/inbox");
    const row = await stuck();
    expect(within(row).getByRole(path === "/api/blockers" ? "button" : "link", { name })).toBeInTheDocument();
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  // A list that has been loaded may be stale, as the notice says; parting the rows would pull them from under the user.
  it.each(["/api/blockers", "/api/alerts"])("keeps the entry, its open menu and the focus when a later load of %s fails", async (path) => {
    serve({ approvals: [], holds: [ci], alerts: [blocked] });
    const { client } = await renderApp("/inbox");
    await userEvent.setup().click(within(await stuck()).getByRole("button", { name: /^More actions/ }));
    const item = screen.getByRole("menuitem", { name: "Resolve" });
    await waitFor(() => expect(screen.getAllByRole("menuitem")).toContain(document.activeElement));
    const focused = document.activeElement;
    server.use(http.get(path, () => apiError(500, "internal")));
    await act(() => client.invalidateQueries());
    expect(await screen.findByText(/^The list is incomplete/)).toBeInTheDocument();
    expect(item).toBeInTheDocument();
    expect(document.activeElement).toBe(focused);
    expect(screen.getAllByRole("article", { hidden: true })).toHaveLength(1);
    expect(screen.getAllByRole("button", { name: /^Got it/, hidden: true })).toHaveLength(1);
  });
});

// KIN-274: an approval is a security boundary. The list shows requests; only the request's own page decides.
describe("deciding stays on the request's page", () => {
  it.each(["/inbox", "/approvals"])("%s has nothing that approves or rejects, whatever is pressed", async (route) => {
    const writes = serve({ alerts: [] });
    const { container } = await renderApp(route);
    const user = userEvent.setup();
    await entry("Add billing tables");
    const main = within(container.querySelector("main")!);
    expect(main.queryByRole("button", { name: /approve|reject/i })).not.toBeInTheDocument();
    for (const control of main.queryAllByRole("button")) if (control.isConnected) await user.click(control);
    expect(writes).toEqual([]);
  });

  it("opens the request on a double press without deciding it, and shows what exactly would be approved", async () => {
    const writes = serve({ alerts: [] });
    const user = userEvent.setup();
    await renderApp("/inbox");
    await user.dblClick(await screen.findByRole("link", { name: /^Review and decide \(Run the plan/ }));
    const approve = await screen.findByRole("button", { name: "Approve version 2" });
    const request = within(screen.getByRole("region", { name: "Run plan version 2" }));
    expect(request.getByText("Files the plan may change")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "Details" })).getByText(HASH)).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "Add billing tables" })).toBeInTheDocument();
    expect(document.activeElement).not.toHaveAccessibleName(/approve/i); // Enter pressed again decides nothing
    await user.keyboard("{Enter}");
    await user.click(approve); // KIN-277: the last tap of a burst, where the button has just appeared
    expect(writes).toEqual([]);
  });

  it("shows a project admin the requests, without offering the decision or counting them", async () => {
    const writes = serve({ me: alice, holds: [{ ...held, actionable: false }], alerts: [] });
    const first = await renderApp("/approvals");
    const task = await entry("Add billing tables");
    expect(screen.getByText("The Owner decides: only the Owner can approve or reject.")).toBeInTheDocument();
    expect(within(task).queryByRole("link", { name: /decide/ })).not.toBeInTheDocument();
    expect(within(task).getByRole("link", { name: "Open (Run the plan: Add billing tables)" })).toBeInTheDocument();
    expect(within(menu()).getByRole("link", { name: "Waiting" })).toBeInTheDocument(); // it waits for the Owner, not for them
    first.unmount();
    await renderApp("/inbox");
    expect(await screen.findByRole("region", { name: "Nothing waits for you" })).toBeInTheDocument();
    expect(writes).toEqual([]);
  });

  it("tells a member who decides", async () => {
    serve({ me: alice, approvals: [], holds: [], alerts: [] });
    await renderApp("/approvals");
    expect(await screen.findByText(/The Owner decides/)).toBeInTheDocument();
  });

  it("takes a decided request off the list and the counter at once", async () => {
    let decided = false;
    serve({ alerts: [] });
    server.use(
      http.get("/api/approvals", () => json(decided ? [] : [plan])),
      http.get("/api/blockers", () => json(blockers(decided ? [] : [held]))),
      http.post("/api/approvals/a1/approve", () => {
        decided = true;
        return json({ ...plan, state: "approved" });
      }),
    );
    await renderApp("/approvals/a1");
    await screen.findByRole("button", { name: "Approve version 2" });
    expect(await within(menu()).findByRole("link", { name: "Waiting 1 item" })).toBeInTheDocument();
    lookAtThePage();
    await userEvent.setup().click(screen.getByRole("button", { name: "Approve version 2" }));
    expect(await within(menu()).findByRole("link", { name: "Waiting" })).toBeInTheDocument();
  });
});
