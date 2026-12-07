/** The four first-run setup steps (KIN-146), in order. */
export const stepIds = ["project", "repository", "runner", "telegram"] as const;
export type StepId = (typeof stepIds)[number];

/** What the installation really has; the steps' progress is derived from it, never stored as a flag. */
export interface SetupFacts {
  projects: number;
  /** The GitHub App is configured. */
  githubApp: boolean;
  /** Repositories registered in the Owner's projects. */
  repositories: number;
  runnersApproved: number;
  /** Bot token and Mini App settings saved. */
  telegramConfigured: boolean;
  /** The Owner's own account is linked to Telegram. */
  telegramLinked: boolean;
}

export interface Step {
  id: StepId;
  done: boolean;
}

export type StepStatus = "done" | "skipped" | "current" | "todo";

export function deriveSteps(f: SetupFacts): Step[] {
  const done: Record<StepId, boolean> = {
    project: f.projects > 0,
    repository: f.githubApp && f.repositories > 0,
    runner: f.runnersApproved > 0,
    telegram: f.telegramConfigured && f.telegramLinked,
  };
  return stepIds.map((id) => ({ id, done: done[id] }));
}

/** Index of the first step still open, or -1 when all are done: where the guide resumes. */
export function firstIncomplete(steps: Step[]): number {
  return steps.findIndex((s) => !s.done);
}

export function doneCount(steps: Step[]): number {
  return steps.filter((s) => s.done).length;
}

/** The step "Skip" moves to: the next open one after i, wrapping around; -1 when no other step is open. */
export function nextAfter(steps: Step[], i: number): number {
  for (let k = 1; k < steps.length; k++) {
    const j = (i + k) % steps.length;
    if (!steps[j]!.done) return j;
  }
  return -1;
}

/** Done wins; a step left without finishing it is skipped; the shown one is current; the rest are still to do. */
export function stepStatus(steps: Step[], i: number, current: number, visited: ReadonlySet<number>): StepStatus {
  if (steps[i]!.done) return "done";
  if (i === current) return "current";
  return visited.has(i) ? "skipped" : "todo";
}
