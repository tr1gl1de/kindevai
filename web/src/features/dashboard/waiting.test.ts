import { describe, expect, it } from "vitest";
import type { Alert, Approval, Blocker, GitHubApp } from "../../api/types";
import { collectWaiting } from "../inbox/waiting";
import { waitingItems as rows } from "./waiting";

const approval = (a: Partial<Approval>): Approval => ({
  id: "a1", projectId: "p1", projectName: "Web", taskId: "t1", taskTitle: "Add login", planRevision: 1, planHash: "h", scope: "execute",
  reason: "plan", paths: [], risk: "L2", findings: [], state: "pending", requestedAt: "2026-12-07T10:00:00Z", decidedAt: null, ...a,
});
const blocker = (b: Partial<Blocker>): Blocker => ({
  id: "b1", kind: "failed", projectId: "p1", projectName: "Web", title: "Fix VAT export", taskId: "t2", since: "2026-12-06T10:00:00Z",
  who: { kind: "role", id: "project_admin" }, action: "retry_task", where: { href: "/tasks/t2" }, impact: 1, actionable: true, mine: true, ...b,
});
const alert = (a: Partial<Alert>): Alert => ({
  id: "l1", kind: "runner_unreachable", severity: "warning", subject: "r1", details: {}, state: "OPEN", occurrences: 1,
  firstSeenAt: "2026-12-07T09:00:00Z", lastSeenAt: "2026-12-07T09:30:00Z", ackedAt: null, closedAt: null, canManage: true, ...a,
});
type Sources = Parameters<typeof collectWaiting>[0] & { github?: GitHubApp };
const waitingItems = ({ github, ...inbox }: Sources) => rows(collectWaiting(inbox), { github });
const none = { owner: true, approvals: [], blockers: [], alerts: [] };
const keys = (o: Partial<Parameters<typeof waitingItems>[0]>) => waitingItems({ ...none, ...o }).map((i) => i.key);

describe("what waits for the user (KIN-273)", () => {
  it("counts one task once, whatever asks about it: two approvals, a blocker and an alert", () => {
    const items = waitingItems({
      ...none,
      approvals: [approval({ id: "merge", scope: "integrate_dev" }), approval({ id: "run", scope: "execute" })],
      blockers: [blocker({ id: "b-plan", kind: "approval_plan", taskId: "t1", where: { href: "/approvals/run" } })],
      alerts: [alert({ id: "l-task", kind: "task_blocked", subject: "t1", details: { taskId: "t1", reason: "approval" } })],
    });
    expect(items).toHaveLength(1);
    // The plan is decided before the merge it leads to.
    expect(items[0]).toMatchObject({ what: "approval_plan", href: "/approvals/run", title: "Add login", risk: "L2" });
  });

  it("puts what is on fire first, then decisions, blockers and warnings, the longest wait first", () => {
    expect(keys({
      approvals: [approval({ id: "new", taskId: "t5", requestedAt: "2026-12-07T12:00:00Z" }), approval({ id: "old" })],
      blockers: [blocker({})],
      alerts: [alert({ id: "warn" }), alert({ id: "crit", severity: "critical" })],
      github: { check: { status: "failed" } } as GitHubApp,
    })).toEqual(["integration-GitHub", "alert-crit", "approval-t1", "approval-t5", "blocker-b1", "alert-warn"]);
  });

  it("orders by the moment, however precisely it is written", () => {
    expect(keys({ blockers: [blocker({ id: "late", taskId: "x", since: "2026-12-06T10:00:00.500Z" }), blocker({ id: "early", taskId: "y", since: "2026-12-06T10:00:00Z" })] }))
      .toEqual(["blocker-early", "blocker-late"]);
  });

  it("leaves out what waits for somebody else, is acknowledged or belongs to the Owner", () => {
    expect(keys({ blockers: [blocker({ actionable: false })], alerts: [alert({ state: "ACKNOWLEDGED" })] })).toEqual([]);
    // A project admin sees the approvals of their project but cannot decide them.
    expect(keys({ owner: false, approvals: [approval({})] })).toEqual([]);
  });

  it("keeps an approval the blockers know about when the approvals did not load", () => {
    const b = blocker({ id: "b9", kind: "approval_merge", where: { href: "/approvals/a9" } });
    expect(waitingItems({ ...none, approvals: undefined, blockers: [b] })[0]).toMatchObject({ what: "approval_merge", href: "/approvals/a9" });
  });

  it("tells an approval of extra files from one of a plan or a merge", () => {
    const what = (a: Partial<Approval>) => waitingItems({ ...none, approvals: [approval(a)] })[0]!.what;
    expect(what({ reason: "scope_exceeded" })).toBe("approval_scope");
    // A merge waits once the work is verified: then a blocker names it.
    const merge = { approvals: [approval({ scope: "integrate_dev" })], blockers: [blocker({ kind: "approval_merge", taskId: "t1", where: { href: "/approvals/a1" } })] };
    expect(waitingItems({ ...none, ...merge })[0]!.what).toBe("approval_merge");
    expect(waitingItems({ ...none, ...merge, blockers: [] })).toEqual([]);
  });
});
