import type { Alert, Approval, Blocker, BlockerKind, GitHubApp, RiskLevel, YouTrackConnection } from "../../api/types";

/** One thing that waits for the user: a task, an alert or an integration. */
export interface WaitingItem {
  key: string;
  /** What it is about; an alert without a title is told by its text (alerts/alertText). */
  title?: string;
  /** Why it waits: a blocker's kind (an approval is one too), a failed connection, or an alert. */
  what: BlockerKind | "integration" | "alert";
  alert?: Alert;
  project?: string;
  risk?: RiskLevel;
  since?: string;
  href: string;
}

interface Sources {
  owner: boolean;
  /** undefined: not loaded (or failed); the rest still shows. */
  approvals?: Approval[];
  blockers?: Blocker[];
  alerts?: Alert[];
  youtrack?: YouTrackConnection | null;
  github?: GitHubApp | null;
}

const ask = (a: Approval) => (a.reason === "scope_exceeded" ? "approval_scope" : a.scope === "execute" ? "approval_plan" : "approval_merge");
/** A task's approvals in the order they are decided. */
const ASKS = ["approval_scope", "approval_plan", "approval_merge"];
/** Alerts that say again what holds a task. */
const ABOUT_TASK = ["task_blocked", "ci_failed"];
const ALERT_RANK = { critical: 1, warning: 4, info: 5 };

/**
 * What waits for the user, the most urgent first: broken connections and critical alerts, decisions, blocked tasks,
 * warnings; the longest wait first in each. A task is there once, whatever asks about it: two approvals, a blocker and
 * an alert are one entry. Only the Owner decides approvals; others see them among the blockers of somebody else.
 */
export function waitingItems({ owner, approvals = [], blockers = [], alerts = [], youtrack, github }: Sources): WaitingItem[] {
  const ranked: { rank: number; item: WaitingItem }[] = [];
  const tasks = new Set<string | undefined>();
  const add = (rank: number, item: WaitingItem) => ranked.push({ rank, item });

  for (const [name, c] of [["YouTrack", youtrack], ["GitHub", github]] as const) {
    if (c?.check.status === "failed") {
      add(0, { key: `integration-${name}`, title: name, what: "integration", since: c.check.checkedAt ?? undefined, href: "/integrations" });
    }
  }
  if (owner) {
    for (const a of [...approvals].sort((x, y) => ASKS.indexOf(ask(x)) - ASKS.indexOf(ask(y)))) {
      if (tasks.has(a.taskId)) continue;
      tasks.add(a.taskId);
      add(2, { key: `approval-${a.taskId}`, title: a.taskTitle, what: ask(a), project: a.projectName, risk: a.risk, since: a.requestedAt,
        href: `/approvals/${encodeURIComponent(a.id)}` });
    }
  }
  for (const b of blockers) {
    const about = b.taskId ?? b.issue?.key ?? b.id;
    if (!b.actionable || tasks.has(about)) continue;
    tasks.add(about);
    add(ASKS.includes(b.kind) ? 2 : 3, { key: `blocker-${b.id}`, title: b.title, what: b.kind, project: b.projectName, since: b.since, href: b.where.href });
  }
  for (const a of alerts) {
    if (a.state !== "OPEN" || (ABOUT_TASK.includes(a.kind) && (tasks.has(a.details.taskId) || tasks.has(a.subject)))) continue;
    add(ALERT_RANK[a.severity], { key: `alert-${a.id}`, what: "alert", alert: a, project: a.projectName, since: a.firstSeenAt, href: "/alerts" });
  }
  const since = (i: WaitingItem) => (i.since ? Date.parse(i.since) : Number.MAX_VALUE);
  return ranked.sort((x, y) => x.rank - y.rank || since(x.item) - since(y.item)).map((r) => r.item);
}
