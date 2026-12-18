import type { Alert, Approval, Blocker, GitHubApp, YouTrackConnection } from "../../api/types";

// KIN-274: what waits for the user, one item per task. Part of the first visit (the menu's counter): types only, no imports.

export type WaitingEntry =
  /** ready: can be decided now; a merge into dev is requested with the plan but decided after verification. */
  | { type: "approval"; id: string; ready: boolean; approval: Approval }
  | { type: "blocker"; id: string; blocker: Blocker }
  | { type: "alert"; id: string; alert: Alert };

/** A task (or a card, or a failure that belongs to neither) with everything about it that waits. */
export interface WaitingItem {
  key: string;
  entries: WaitingEntry[];
}

const approvalHref = (id: string) => `/approvals/${encodeURIComponent(id)}`;
const APPROVAL_KINDS = /^approval_/;

/** Items in the order of their first entry. A task and its card are one item: the blockers know both. */
function grouper(blockers: readonly Blocker[]) {
  const cards = new Map(blockers.flatMap((b) => (b.taskId && b.issue ? [[b.taskId, `card:${b.projectId}/${b.issue.key}`]] : [])));
  const items = new Map<string, WaitingItem>();
  return {
    items,
    task: (id: string) => cards.get(id) ?? `task:${id}`,
    add(key: string, entry: WaitingEntry) {
      const item = items.get(key) ?? { key, entries: [] };
      item.entries.push(entry);
      items.set(key, item);
    },
  };
}

/**
 * The pending requests, the decisions of one task together. `later` holds the tasks where nothing can be decided yet.
 * The blockers name the requests that hold a task now; without them, or for someone who does not decide, all are ready.
 */
export function groupApprovals(approvals: readonly Approval[], blockers: readonly Blocker[] | undefined, owner: boolean) {
  const g = grouper(blockers ?? []);
  const holding = blockers && owner ? new Set(blockers.map((b) => b.where.href)) : undefined;
  const isReady = (a: Approval) => a.scope !== "integrate_dev" || !holding || holding.has(approvalHref(a.id));
  // In a task the plan is decided before the merge it leads to, whatever order the API has.
  for (const scope of ["execute", "integrate_dev"]) {
    for (const approval of approvals.filter((a) => a.scope === scope)) {
      g.add(g.task(approval.taskId), { type: "approval", id: approval.id, ready: isReady(approval), approval });
    }
  }
  const all = [...g.items.values()];
  const canDecide = (i: WaitingItem) => i.entries.some((e) => e.type === "approval" && e.ready);
  return { ready: all.filter(canDecide), later: all.filter((i) => !canDecide(i)) };
}

export const alertTask = (a: Alert) => a.details.taskId ?? (a.kind === "task_blocked" ? a.subject : undefined);
export const isOpenFor = (a: Alert) => a.state === "OPEN" && a.canManage;

/**
 * Everything the user can act on now: the Owner's decisions, the blockers they can lift, the open failures they manage.
 * In no order of importance: the page sorts it (order.ts), the menu only counts.
 */
export function collectWaiting({ approvals = [], blockers, alerts = [], owner }: {
  approvals?: readonly Approval[];
  blockers?: readonly Blocker[];
  alerts?: readonly Alert[];
  owner: boolean;
}): WaitingItem[] {
  const g = grouper(blockers ?? []);
  const shown = new Set<string>();
  if (owner) {
    for (const item of groupApprovals(approvals, blockers, owner).ready) {
      g.items.set(item.key, item);
      for (const e of item.entries) shown.add(approvalHref(e.id));
    }
  }
  for (const b of blockers ?? []) {
    // The request itself is in the list already: its blocker says the same.
    if (!b.actionable || (APPROVAL_KINDS.test(b.kind) && shown.has(b.where.href))) continue;
    const key = b.taskId ? g.task(b.taskId) : b.issue ? `card:${b.projectId}/${b.issue.key}` : `blocker:${b.id}`;
    g.add(key, { type: "blocker", id: b.id, blocker: b });
  }
  for (const a of alerts.filter(isOpenFor)) {
    const task = alertTask(a);
    g.add(task ? g.task(task) : `alert:${a.id}`, { type: "alert", id: a.id, alert: a });
  }
  return [...g.items.values()];
}

/** KIN-359: the Owner's connections whose last check failed; each waits for them as one row, in every counter. */
export function failedConnections({ youtrack, github }: { youtrack?: YouTrackConnection | null; github?: GitHubApp | null } = {}) {
  return ([["YouTrack", youtrack], ["GitHub", github]] as const).flatMap(([name, c]) =>
    c?.check.status === "failed" ? [{ name, since: c.check.checkedAt ?? undefined }] : [],
  );
}
