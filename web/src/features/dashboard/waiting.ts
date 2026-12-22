import type { Alert, Approval, BlockerKind, GitHubApp, RiskLevel, YouTrackConnection } from "../../api/types";
import { byUrgency } from "../inbox/order";
import { failedConnections, type WaitingItem as InboxItem } from "../inbox/waiting";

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

const ask = (a: Approval) => (a.reason === "scope_exceeded" ? "approval_scope" : a.scope === "execute" ? "approval_plan" : "approval_merge");

/** A task is told by the first thing that waits in it: its decision, its blocker, then its alert. */
function row({ entries }: InboxItem): WaitingItem {
  const e = entries[0]!;
  if (e.type === "approval") {
    const a = e.approval;
    return { key: `approval-${a.taskId}`, title: a.taskTitle, what: ask(a), project: a.projectName, risk: a.risk, since: a.requestedAt,
      href: `/approvals/${encodeURIComponent(a.id)}` };
  }
  if (e.type === "blocker") {
    const b = e.blocker;
    return { key: `blocker-${b.id}`, title: b.title, what: b.kind, project: b.projectName, since: b.since, href: b.where.href };
  }
  const a = e.alert;
  return { key: `alert-${a.id}`, what: "alert", alert: a, project: a.projectName, since: a.firstSeenAt, href: "/alerts" };
}

/** KIN-584: it started to wait after that moment. A broken connection's time is its latest check: it is never "new". */
export const newSince = (i: WaitingItem, since: string | undefined) =>
  !!since && !!i.since && i.what !== "integration" && Date.parse(i.since) > Date.parse(since);

/** The Owner's broken connections, then the entries of "Waiting for you" (features/inbox), the most urgent first. */
export function waitingItems(
  inbox: readonly InboxItem[],
  { youtrack, github }: { youtrack?: YouTrackConnection | null; github?: GitHubApp | null } = {},
): WaitingItem[] {
  const broken = failedConnections({ youtrack, github }).map(
    ({ name, since }): WaitingItem => ({ key: `integration-${name}`, title: name, what: "integration", since, href: "/integrations" }),
  );
  return [...broken, ...byUrgency(inbox).map(row)];
}
