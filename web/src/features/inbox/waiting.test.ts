import { describe, expect, it } from "vitest";
import type { Alert, Approval, Blocker } from "../../api/types";
import { byUrgency } from "./order";
import { collectWaiting, groupApprovals } from "./waiting";

const at = (h: number) => `2026-11-24T${String(h).padStart(2, "0")}:00:00Z`;
const approval = (a: Partial<Approval>): Approval => ({
  id: "a1", projectId: "p1", projectName: "Alpha", taskId: "t1", taskTitle: "Add billing", planRevision: 2, planHash: "2".repeat(64),
  scope: "execute", reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: at(10), decidedAt: null, ...a,
});
const blocker = (b: Partial<Blocker>): Blocker => ({
  id: "b1", kind: "ci_failing", projectId: "p1", projectName: "Alpha", title: "Add billing", taskId: "t1", since: at(10), who: { kind: "owner" },
  action: "resume_ci", where: { href: "/tasks/t1#ci" }, impact: 1, actionable: true, mine: true, ...b,
});
const holds = (approvalId: string, taskId = "t1") =>
  blocker({ id: `x/${approvalId}`, kind: "approval_plan", taskId, action: "approve_plan", where: { href: `/approvals/${approvalId}` } });
const alert = (a: Partial<Alert>): Alert => ({
  id: "A1", kind: "runner_unreachable", severity: "warning", subject: "r1", details: {}, state: "OPEN", occurrences: 1, firstSeenAt: at(9),
  lastSeenAt: at(12), ackedAt: null, closedAt: null, canManage: true, ...a,
});
const shape = (items: ReturnType<typeof collectWaiting>) => items.map((i) => i.entries.map((e) => `${e.type}:${e.id}`));

describe("what waits for the user", () => {
  it("counts a task once, however many things it waits with", () => {
    const items = collectWaiting({
      approvals: [approval({ id: "a1" }), approval({ id: "a2", scope: "integrate_dev" })],
      blockers: [holds("a1"), blocker({ id: "b2" })],
      alerts: [alert({ id: "A1", kind: "task_blocked", subject: "t1", details: { taskId: "t1" } })],
      owner: true,
    });
    expect(shape(items)).toEqual([["approval:a1", "approval:a2", "blocker:b2", "alert:A1"]]);
  });

  it("joins a card's blocker and its task's approval by the card", () => {
    const issue = { provider: "local" as const, key: "PAY-4" };
    const items = collectWaiting({
      approvals: [approval({})],
      blockers: [{ ...holds("a1"), issue }, blocker({ id: "m", kind: "manual", taskId: undefined, issue, where: { href: "/issues/PAY-4" } })],
      alerts: [],
      owner: true,
    });
    expect(shape(items)).toEqual([["approval:a1", "blocker:m"]]);
  });

  it("leaves out a merge that cannot be decided yet, unless its task waits anyway", () => {
    const merge = approval({ id: "a2", scope: "integrate_dev" });
    expect(collectWaiting({ approvals: [merge], blockers: [], alerts: [], owner: true })).toEqual([]);
    const ready = collectWaiting({ approvals: [merge], blockers: [holds("a2")], alerts: [], owner: true });
    expect(shape(ready)).toEqual([["approval:a2"]]);
    const [first] = collectWaiting({ approvals: [approval({}), merge], blockers: [holds("a1")], alerts: [], owner: true });
    expect(first!.entries.map((e) => e.type === "approval" && e.ready)).toEqual([true, false]);
  });

  it("shows only what the user can do something about", () => {
    const input = {
      approvals: [approval({})],
      blockers: [blocker({ id: "b9", taskId: "t9", actionable: false })],
      alerts: [alert({ id: "A2", canManage: false }), alert({ id: "A3", state: "ACKNOWLEDGED" })],
    };
    expect(collectWaiting({ ...input, owner: false })).toEqual([]);
    expect(shape(collectWaiting({ ...input, owner: true }))).toEqual([["approval:a1"]]);
  });

  it("puts a critical failure first, then decisions, blockers and other failures, the longest wait first", () => {
    const items = byUrgency(collectWaiting({
      approvals: [approval({ id: "new", taskId: "t2", requestedAt: at(11) }), approval({ id: "old", taskId: "t3", requestedAt: at(8) })],
      blockers: [blocker({ id: "b", taskId: "t4" })],
      alerts: [alert({ id: "warn" }), alert({ id: "crit", severity: "critical", subject: "r2" })],
      owner: true,
    }));
    expect(shape(items).flat()).toEqual(["alert:crit", "approval:old", "approval:new", "blocker:b", "alert:warn"]);
  });

  it("calls every request ready while it is unknown what holds the tasks", () => {
    const { ready, later } = groupApprovals([approval({ scope: "integrate_dev" })], undefined, true);
    expect([ready.length, later.length]).toEqual([1, 0]);
  });

  it("groups the pending requests of one task and keeps tasks whose merge comes later apart", () => {
    const { ready, later } = groupApprovals(
      [approval({ id: "a1" }), approval({ id: "a2", scope: "integrate_dev" }), approval({ id: "a3", taskId: "t2", scope: "integrate_dev" })],
      [holds("a1")],
      true,
    );
    expect(shape(ready)).toEqual([["approval:a1", "approval:a2"]]);
    expect(shape(later)).toEqual([["approval:a3"]]);
  });
});
