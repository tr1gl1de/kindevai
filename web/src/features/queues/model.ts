import type { TFunction } from "i18next";
import type { AgentQueues, IssuePriority, Project, QueueItem, QueueRunnerAvailability, QueueWaitReason } from "../../api/types";

// KIN-247: the queues view's model over GET /api/agent-queues. codes.test.ts compares the lists with the Go sources.

export const WAIT_REASONS = [
  "no_compatible_runner", "runners_busy", "runner_offline", "runner_disabled", "pinned_runner_busy",
  "pinned_runner_offline", "pinned_runner_disabled", "runner_lost", "execution_limit", "no_agent", "cli_limit",
  "network", "approval", "ci", "decision", "planning_context", "paused",
] as const satisfies readonly QueueWaitReason[];

export const RUNNER_AVAILABILITY = ["online", "offline", "disabled", "pending", "revoked"] as const satisfies readonly QueueRunnerAvailability[];

export const VIEWS = ["order", "runners", "agents"] as const;
export type QueueView = (typeof VIEWS)[number];

export const readView = (p: URLSearchParams): QueueView => VIEWS.find((v) => v === p.get("view")) ?? "order";

/** Held work has no place in the start order: position 0 (an approval, CI, a limit or network retry not due yet). */
export const isHeld = (it: QueueItem) => it.position === 0;

/** The queue in the API's order, never sorted again here: what starts next, and what is held. */
export function splitQueue(q: Pick<AgentQueues, "queue">): { waiting: QueueItem[]; held: QueueItem[] } {
  return { waiting: q.queue.filter((it) => !isHeld(it)), held: q.queue.filter(isHeld) };
}

/** Queued work listed under none of the groups (no runner can take it, no CLI is known). */
export function unplaced(waiting: QueueItem[], groups: { queued: QueueItem[] }[]): QueueItem[] {
  const placed = new Set(groups.flatMap((g) => g.queued.map((it) => it.id)));
  return waiting.filter((it) => !placed.has(it.id));
}

/** The priorities worth a badge: normal is what everything else is, as on the board. */
export const shownPriority = (p: IssuePriority | undefined) => (p === undefined || p === "normal" ? null : p);

/** An estimate or a running time reads in whole minutes from a minute on: seconds would jump with every poll. */
export const coarse = (ms: number) => (ms < 60_000 ? ms : Math.round(ms / 60_000) * 60_000);

/** Wait reasons whose detail from the scheduler adds something the reason does not say (a CLI, a date, an error). */
const WITH_DETAIL: readonly QueueWaitReason[] = ["no_compatible_runner", "no_agent", "cli_limit", "network", "ci"];
const known = (r: string) => (WAIT_REASONS as readonly string[]).includes(r);
/** A reason this UI has no words for yet (the scheduler learned a new one) shows the scheduler's own detail. */
export const waitDetail = (it: QueueItem) =>
  it.waitReason && (WITH_DETAIL.includes(it.waitReason) || !known(it.waitReason)) ? it.waitDetail : undefined;

/** A wait reason in words; a reason from a newer server than this page reads as a plain "Waiting", never as a key. */
export const waitLabel = (t: TFunction, reason: string) => t(`queues.wait_${reason}`, { defaultValue: t("queues.wait_other") });

/** What a person may do with one queue row; the server decides again (a creator who is no manager may pause, KIN-533). */
export interface RowActions {
  raise: boolean;
  pin: boolean;
  unpin: boolean;
  pause: boolean;
  resume: boolean;
  interrupt: boolean;
}

/**
 * Raise and pin are for the Owner and project admins (KIN-538: the project role); pause and resume follow the row's
 * `canStop` (managers and the task's creator, KIN-551) and interrupt its `canWork`, both from the server.
 */
export function rowActions(it: QueueItem, project: Pick<Project, "myRole"> | undefined): RowActions {
  const manage = project?.myRole === "owner" || project?.myRole === "project_admin";
  const queued = it.position > 0 && it.status !== "running";
  const task = it.kind === "step" || it.kind === "task";
  return {
    raise: manage && queued && it.position > 1 && !it.pinned && !it.paused,
    pin: manage && queued && !it.pinned,
    unpin: manage && !!it.pinned && it.status !== "running",
    pause: it.canStop && task && !it.paused,
    resume: it.canStop && !!it.paused,
    interrupt: it.canWork && it.status === "running" && task,
  };
}

/** Whether any action is on offer: no bar is drawn for a row with none. */
export const hasActions = (a: RowActions) => Object.values(a).some(Boolean);

/** A runner's slots as pips: busy ones first; unlimited (0) shows only the busy ones. */
export const slotPips = (busy: number, max: number) => Array.from({ length: Math.max(max, busy) }, (_, i) => i < busy);
