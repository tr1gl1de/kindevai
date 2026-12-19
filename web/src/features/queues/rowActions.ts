import type { Project, QueueItem } from "../../api/types";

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
