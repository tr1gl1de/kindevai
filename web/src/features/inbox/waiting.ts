import type { Alert, Approval, Blocker, BlockerKind, GitHubApp, YouTrackConnection } from "../../api/types";

// KIN-274: what waits for the user, one item per task. Part of the first visit (the menu's counter): types only, no imports.

export type WaitingEntry =
  /** ready: can be decided now; a merge into dev is requested with the plan but decided after verification. */
  | { type: "approval"; id: string; ready: boolean; approval: Approval; joined?: Alert }
  | { type: "blocker"; id: string; blocker: Blocker; joined?: Alert }
  | { type: "alert"; id: string; alert: Alert };

/** The alert an entry carries: its own, or (KIN-628) the one about the same stop that joined it. */
export const alertOf = (e: WaitingEntry) => (e.type === "alert" ? e.alert : e.joined);

/** KIN-628: the blockers each reason of a task_blocked alert can be (workflow/app/blockers.go). */
const REASON_BLOCKERS = new Map<string, readonly BlockerKind[]>([
  ["network", ["network"]],
  ["runner", ["runner_offline", "runner_disabled", "pinned_runner_offline", "pinned_runner_disabled", "runner_lost", "no_runner", "runners_at_limit"]],
  ["approval", ["approval_scope"]],
  ["cli_limit", ["cli_limit"]],
  ["agent", ["agent_unavailable"]],
  ["ci", ["ci_failing", "ci_no_checks", "merge_failed", "pr_failed"]],
  ["decision", ["decision"]],
]);

/** The blocker that certainly is the stop the alert tells of: the same task, still stopped, for the same reason code. */
function sameCause(a: Alert, blockers: readonly Blocker[]) {
  if (a.kind !== "task_blocked") return undefined;
  const task = alertTask(a);
  const kinds = REASON_BLOCKERS.get(a.details.reason ?? "");
  return blockers.find((b) => b.actionable && b.taskState === "BLOCKED" && b.taskId === task && kinds?.includes(b.kind));
}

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
export function collectWaiting({ approvals = [], blockers, alerts = [], owner, join = true }: {
  approvals?: readonly Approval[];
  blockers?: readonly Blocker[];
  alerts?: readonly Alert[];
  owner: boolean;
  /** false: the blockers or the alerts did not load, so what is left of them is not to be matched. */
  join?: boolean;
}): WaitingItem[] {
  const g = grouper(blockers ?? []);
  const shown = new Map<string, WaitingEntry>();
  if (owner) {
    for (const item of groupApprovals(approvals, blockers, owner).ready) {
      g.items.set(item.key, item);
      for (const e of item.entries) shown.set(approvalHref(e.id), e);
    }
  }
  /** The entry that stands for each blocker. */
  const standing = new Map<string, WaitingEntry>();
  for (const b of blockers ?? []) {
    if (!b.actionable) continue;
    // The request itself is in the list already: its blocker says the same.
    const request = APPROVAL_KINDS.test(b.kind) ? shown.get(b.where.href) : undefined;
    const entry: WaitingEntry = request ?? { type: "blocker", id: b.id, blocker: b };
    standing.set(b.id, entry);
    if (request) continue;
    const key = b.taskId ? g.task(b.taskId) : b.issue ? `card:${b.projectId}/${b.issue.key}` : `blocker:${b.id}`;
    g.add(key, entry);
  }
  for (const a of alerts.filter(isOpenFor)) {
    const cause = join ? sameCause(a, blockers ?? []) : undefined;
    const entry = cause && standing.get(cause.id);
    if (entry && entry.type !== "alert" && !entry.joined) {
      entry.joined = a;
      continue;
    }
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
