import type { TaskDetail } from "../../api/types";

/** The attempt a task is on (or last was on): the runner it uses, its number, CLI and step. */
export interface CurrentRun {
  runnerId: string;
  attempt: number;
  agent?: string;
  model?: string;
  /** The execution step's title; absent for the planner. */
  step?: string;
  /** The attempt is running now. */
  live: boolean;
}

/**
 * The task's current attempt for the context panel (KIN-136): a running attempt (execution step or planner) first,
 * otherwise the most recently started one; null while nothing has run on a runner.
 */
export function currentRun(d: TaskDetail): CurrentRun | null {
  const candidates: (CurrentRun & { at: string })[] = [];
  for (const s of d.execution?.steps ?? []) {
    for (const a of s.attempts) {
      candidates.push({ runnerId: a.runnerId, attempt: a.number, agent: a.agent, model: a.model, step: s.title,
        live: a.state === "RUNNING", at: a.startedAt });
    }
  }
  const p = d.planning;
  if (p?.runnerId) {
    candidates.push({ runnerId: p.runnerId, attempt: p.attempt, agent: p.agent, model: p.model,
      live: p.state === "RUNNING", at: p.updatedAt });
  }
  candidates.sort((x, y) => Number(y.live) - Number(x.live) || Date.parse(y.at) - Date.parse(x.at));
  const top = candidates[0];
  if (!top) return null;
  const { at: _at, ...run } = top;
  return run;
}
