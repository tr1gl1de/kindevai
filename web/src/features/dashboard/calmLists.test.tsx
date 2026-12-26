// KIN-680: the calm Overview and lists. A row is a title, one meta line and one action; no lines between rows.
import { readFileSync } from "node:fs";
import { screen, waitFor, within } from "@testing-library/react";
import { http } from "msw";
import { parse, type Rule } from "postcss";
import { beforeEach, describe, expect, it } from "vitest";
import type { AgentQueues, Alert, Approval, Blocker, BlockerList, Overview, QueueItem } from "../../api/types";
import { json, owner, server } from "../../test/msw";
import { expectAccessible, renderApp } from "../../test/render";
import { stubContainerWidth, stubViewport } from "../../test/viewport";

const approval: Approval = {
  id: "a1", projectId: "p1", projectName: "Web", taskId: "t1", taskTitle: "Add login", planRevision: 1, planHash: "h", scope: "execute",
  reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-07T10:00:00Z", decidedAt: null,
};
const blocker = (n: number): Blocker => ({
  id: `b${n}`, kind: "failed", projectId: "p1", projectName: "Web", title: `Fix ${n}`, taskId: `x${n}`, since: "2026-12-06T10:00:00Z",
  who: { kind: "role", id: "project_admin" }, action: "retry_task", where: { href: `/tasks/x${n}` }, impact: 3, actionable: true, mine: true,
});
const list = (blockers: Blocker[]): BlockerList => ({
  generatedAt: "2026-12-07T15:00:00Z", blockers, truncated: false,
  summary: { total: blockers.length, mine: blockers.length, byKind: {}, byWho: {} },
});
const rules = (file: string) => {
  const out: Rule[] = [];
  parse(readFileSync(`src/features/${file}`, "utf8")).walkRules((r) => void out.push(r));
  return out;
};

const trend = { current: 1, previous: 1 };
const overview: Overview = {
  period: "7d", from: "2026-12-01T00:00:00Z", to: "2026-12-07T15:00:00Z", projects: 1, tasksCompleted: trend, prsMerged: trend, agentSeconds: trend,
  leadTimeSeconds: { current: null, previous: null }, approvalsWaiting: 0, openAlerts: 0, runners: null, tasksByState: [],
  agentSecondsByDay: [{ day: "2026-12-07", seconds: 0 }], activity: [],
};
beforeEach(() => server.use(http.get("/api/auth/me", () => json(owner)), http.get("/api/overview", () => json(overview))));

const serveWaiting = () =>
  server.use(
    http.get("/api/approvals", () => json([approval])),
    http.get("/api/blockers", () => json(list([1, 2, 3, 4].map(blocker)))),
  );

describe("overview: what waits comes first", () => {
  it("shows at most three rows, one Honey action on the first, and one link to the rest", async () => {
    const restore = stubViewport(1440);
    try {
      serveWaiting();
      const { container } = await renderApp("/");
      const card = await screen.findByRole("region", { name: "Waiting for you · 5" });
      const rows = within(card).getAllByRole("listitem");
      expect(rows).toHaveLength(3);
      const primary = document.querySelectorAll("main .button.primary");
      expect(primary).toHaveLength(1);
      expect(rows[0]).toContainElement(primary[0] as HTMLElement);
      expect(within(card).getAllByRole("link").filter((a) => !a.closest("li")).map((a) => a.textContent)).toEqual(["Show all 5"]);
      await expectAccessible(container);
    } finally {
      restore();
    }
  });

  it("puts what runs right after what waits", async () => {
    serveWaiting();
    await renderApp("/");
    await screen.findByRole("region", { name: "Waiting for you · 5" });
    const names = screen.getAllByRole("region").map((r) => r.querySelector("h2")?.textContent);
    expect(names.indexOf("Working now")).toBe(names.indexOf("Waiting for you · 5") + 1);
  });

  it("parts the rows by space, not by lines", () => {
    const lines = (file: string, rows: RegExp) =>
      rules(file).filter((r) => rows.test(r.selector)).flatMap((r) =>
        r.nodes.filter((n) => n.type === "decl" && /^border(?!-radius)/.test(n.prop) && n.value !== "0").map((n) => `${r.selector} ${n.toString()}`));
    expect(lines("dashboard/dashboard.css", /overview-list|since-list|\.activity\b|waiting-row|working-row/)).toEqual([]);
    expect(lines("inbox/inbox.css", /inbox-entry/)).toEqual([]);
    expect(lines("queues/queues.css", /queue-item\b/)).toEqual([]);
  });
});

describe("lists: a title, one meta line, one action", () => {
  it("tells an inbox entry in one meta line without a state badge of the task", async () => {
    server.use(http.get("/api/blockers", () => json(list([{ ...blocker(1), taskState: "BLOCKED" }]))));
    await renderApp("/inbox");
    const item = await screen.findByRole("article", { name: "Fix 1" });
    expect(item.querySelectorAll(".inbox-meta")).toHaveLength(1);
    expect(item.querySelector(".inbox-meta")).toHaveTextContent(/The agent's work failed.*Web.*3 tasks/);
    expect(item.querySelectorAll(".badge")).toHaveLength(0);
  });

  it("keeps a blocker's long story folded", async () => {
    server.use(http.get("/api/blockers", () => json(list([blocker(1)]))));
    await renderApp("/blockers");
    const item = await screen.findByRole("article", { name: "Fix 1" });
    const fold = within(item).getByText("Details").closest("details")!;
    expect(fold).not.toHaveAttribute("open");
    expect(within(fold).getByText("3 tasks")).toBeInTheDocument();
    expect(within(item).getByText("You").closest("details")).toBeNull();
    expect(item.querySelectorAll(".blocker-meta")).toHaveLength(1);
  });

  it("shows a queue row with one button and the rest behind a menu", async () => {
    const since = new Date(Date.now() - 60_000).toISOString();
    const item: QueueItem = {
      id: "t4", taskId: "t4", taskTitle: "Second in line", kind: "step", canStop: true, canWork: true, projectId: "p1", status: "waiting",
      position: 2, eligibleRunners: [], since, elapsedMs: 0, eta: null, waitReason: "runners_busy",
    };
    const q: AgentQueues = { generatedAt: since, paused: false, truncated: false, runners: [], agents: [], running: [], queue: [item] };
    server.use(
      http.get("/api/agent-queues", () => json(q)),
      http.get("/api/projects", () => json([{ id: "p1", slug: "a", name: "Alpha", createdAt: since, myRole: "owner" }])),
    );
    await renderApp("/queues");
    const row = await screen.findByRole("article", { name: "Second in line" });
    const bar = await within(row).findByRole("group", { name: "Actions for Second in line" });
    expect(within(bar).getAllByRole("button").map((b) => b.getAttribute("aria-label") ?? b.textContent)).toEqual([
      "Pause", "More actions for Second in line",
    ]);
    expect(row.querySelectorAll(".queue-meta")).toHaveLength(1);
  });

  it("shows the failures as a list even where there is room for columns", async () => {
    const width = stubContainerWidth(1440);
    try {
      const alert: Alert = {
        id: "A1", kind: "runner_unreachable", severity: "warning", subject: "r1", details: { runnerId: "r1" }, state: "OPEN", occurrences: 1,
        firstSeenAt: "2026-11-25T10:00:00Z", lastSeenAt: "2026-11-25T10:20:00Z", ackedAt: null, closedAt: null, canManage: true,
      };
      server.use(http.get("/api/alerts", () => json([alert])));
      await renderApp("/alerts");
      await waitFor(() => expect(screen.getByRole("list", { name: "Alerts" })).toBeInTheDocument());
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
    } finally {
      width.restore();
    }
  });
});
