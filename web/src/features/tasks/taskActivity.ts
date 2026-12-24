import type { Approval, Attempt, DiscussionMessage, PullRequest, Step, TaskDetail } from "../../api/types";
import { isTerminal } from "./api";

/** An action of the task header (KIN-159). */
export type TaskActionId = "approve" | "resumeCI" | "retry" | "planAI" | "replanAI" | "retryMerge" | "mergeWithoutCI" | "cancel";

/** The caller starts, answers, cancels, retries and resumes this task: those who manage it, or the member who made it (KIN-384). */
export const canWork = (d: TaskDetail) => d.canWork ?? d.canManage;

/** KIN-551: the caller pauses and resumes this task: its managers and its creator, also when members' starts are off. */
export const canStop = (d: TaskDetail) => d.canStop ?? canWork(d);

/** One primary next action (the Honey button) and the rest for the overflow menu, each of which confirms. */
export interface TaskActions {
  primary?: TaskActionId;
  more: TaskActionId[];
}

const PLANNING_ACTIVE = ["PREPARING", "QUEUED", "RUNNING"];
const CAN_PLAN = ["CREATED", "FAILED", "READY", "AWAITING_APPROVAL", "ANALYZING"];

/** KIN-551: the controls of a working task, beside the header's actions: the viewer works with the task. */
export interface TaskControls {
  /** KIN-532: a message to a task that works (running, verifying, blocked): the attempt stops at a safe point. */
  interrupt: boolean;
  /** KIN-533: a queued or running task that is not paused. */
  pause: boolean;
  /** KIN-533: a paused task. */
  resume: boolean;
}

export function taskControls(d: TaskDetail): TaskControls {
  const s = d.task.state;
  const paused = !!d.task.paused;
  const stop = canStop(d);
  return {
    interrupt: canWork(d) && (s === "RUNNING" || s === "VERIFYING" || s === "BLOCKED"),
    pause: stop && !paused && (s === "READY" || s === "RUNNING"),
    resume: stop && paused && !isTerminal(s),
  };
}

/**
 * The request to decide now: the plan (or the files beyond it) before the merge it leads to. A merge into dev is
 * requested together with the plan, but the server refuses it before verification, so until then it is no next step.
 */
export function decidable(d: TaskDetail, approvals: Approval[] | undefined): Approval | undefined {
  const pending = (approvals ?? []).filter((a) => a.state === "pending");
  return pending.find((a) => a.scope === "execute") ?? (d.task.state === "VERIFYING" ? pending[0] : undefined);
}

/**
 * What the viewer can do with the task now, the next step first: approve what waits, retry a refused merge, resume CI,
 * retry, plan. Replanning is the next step only for a failed task that cannot be retried; otherwise it stays in the menu.
 */
export function taskActions(d: TaskDetail, approvals: Approval[] | undefined): TaskActions {
  if (!canWork(d)) return { more: [] };
  const task = d.task;
  const planning = !!d.planning && PLANNING_ACTIVE.includes(d.planning.state);
  const canPlan = !planning && CAN_PLAN.includes(task.state);
  const blockedOnCI = task.state === "BLOCKED" && task.blockReason === "ci";
  const prs = d.pullRequests ?? [];
  const possible = new Set<TaskActionId>();
  if (decidable(d, approvals)) possible.add("approve");
  if (blockedOnCI) possible.add("resumeCI");
  if (task.state === "FAILED" && task.planRevision > 0) possible.add("retry");
  if (canPlan) possible.add(d.revision ? "replanAI" : "planAI");
  if (blockedOnCI && prs.some((p) => p.merge === "failed")) possible.add("retryMerge");
  if (blockedOnCI && d.canMergeWithoutCI && withoutCI(prs)) possible.add("mergeWithoutCI");
  if (!isTerminal(task.state)) possible.add("cancel");

  const order: TaskActionId[] = ["approve", "resumeCI", "retry", "planAI"];
  // CI is fine and only the merge was refused: the merge is the next step, not another look at CI.
  if (!prs.some((p) => p.ci === "failed")) order.splice(1, 0, "retryMerge");
  if (task.state === "FAILED") order.push("replanAI");
  const primary = order.find((a) => possible.has(a));
  const more = (["replanAI", "resumeCI", "retryMerge", "mergeWithoutCI", "cancel"] as const).filter((a) => a !== primary && possible.has(a));
  return primary ? { primary, more } : { more };
}

/**
 * The "No CI checks" case of KIN-113: every open, unmerged pull request has green CI or no check run at all on its
 * head (at least one without), and no merge was refused. Red or running CI never offers a merge without CI.
 */
export function withoutCI(prs: PullRequest[]): boolean {
  const open = prs.filter((p) => p.state === "open" && p.merge !== "merged");
  const none = (p: PullRequest) => p.ci === "pending" && !!p.ciNoChecksSince;
  return open.some(none) && open.every((p) => p.merge !== "failed" && (none(p) || p.ci === "passed"));
}

/** One entry of the task's timeline (KIN-159). */
export type TimelineEvent =
  | { kind: "created"; id: string; at: string }
  | { kind: "planning"; id: string; at: string }
  | { kind: "revision"; id: string; at: string }
  | { kind: "approval"; id: string; at: string; approval: Approval; decided: boolean }
  | { kind: "message"; id: string; at: string; message: DiscussionMessage }
  | { kind: "attempt"; id: string; at: string; step: Step; attempt: Attempt }
  | { kind: "execution"; id: string; at: string }
  | { kind: "pr"; id: string; at: string; pr: PullRequest };

/**
 * Everything that happened to the task in time order: creation, the planner's run, the plan revision (unless the chat
 * already shows it), approvals asked and decided, chat messages, attempts (review rounds are reviewer attempts), the
 * end of the execution and the pull requests. Equal times keep this order.
 */
export function buildTimeline(d: TaskDetail, approvals: Approval[], messages: DiscussionMessage[]): TimelineEvent[] {
  const out: TimelineEvent[] = [{ kind: "created", id: "created", at: d.task.createdAt }];
  if (d.planning) out.push({ kind: "planning", id: `planning-${d.planning.id}`, at: d.planning.createdAt });
  const rev = d.revision;
  if (rev && !messages.some((m) => m.notice === "revision_created" && m.revision === rev.number)) {
    out.push({ kind: "revision", id: `revision-${rev.number}`, at: rev.createdAt });
  }
  for (const a of approvals) {
    out.push({ kind: "approval", id: `approval-${a.id}`, at: a.requestedAt, approval: a, decided: false });
    if (a.decidedAt && a.state !== "pending") {
      out.push({ kind: "approval", id: `approval-${a.id}-decided`, at: a.decidedAt, approval: a, decided: true });
    }
  }
  for (const m of messages) out.push({ kind: "message", id: `message-${m.id}`, at: m.createdAt, message: m });
  const e = d.execution;
  if (e) {
    for (const s of e.steps) {
      for (const a of s.attempts) out.push({ kind: "attempt", id: `attempt-${s.id}-${a.number}`, at: a.startedAt, step: s, attempt: a });
    }
    if (e.finishedAt) out.push({ kind: "execution", id: `execution-${e.id}`, at: e.finishedAt });
  }
  for (const p of d.pullRequests ?? []) {
    // The API has no opening time for a pull request: its last update places it (it moves on CI and merge news).
    if (p.state !== "opening") out.push({ kind: "pr", id: `pr-${p.repository}-${p.branch}`, at: p.updatedAt, pr: p });
  }
  return out
    .map((ev, i) => ({ ev, i, t: new Date(ev.at).getTime() }))
    .sort((a, b) => a.t - b.t || a.i - b.i)
    .map((x) => x.ev);
}

/** The local calendar day of a moment, as a grouping key. */
export function dayKey(iso: string): string {
  const d = new Date(iso);
  return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`;
}

/** The key of the calendar day before `now`: not 24 hours ago, a day of a clock change is longer or shorter. */
export function yesterdayKey(now: Date): string {
  const d = new Date(now);
  d.setDate(d.getDate() - 1);
  return dayKey(d.toISOString());
}
