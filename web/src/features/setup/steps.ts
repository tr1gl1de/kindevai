/** The four first-run setup steps (KIN-146), in order. */
export const stepIds = ["project", "repository", "runner", "telegram"] as const;
export type StepId = (typeof stepIds)[number];

/** What the installation really has; the steps' progress is derived from it, never stored as a flag. */
export interface SetupFacts {
  projects: number;
  /** The GitHub App is configured. */
  githubApp: boolean;
  /** A repository is registered in some project (checked by the server, KIN-162). */
  hasRepository: boolean;
  runnersApproved: number;
  /** Bot token and Mini App settings saved. */
  telegramConfigured: boolean;
  /** The Owner's own account is linked to Telegram. */
  telegramLinked: boolean;
}

export interface Step {
  id: StepId;
  done: boolean;
  /** Its name: the Telegram step names what is left once the bot is connected (KIN-298). */
  name: StepId | "telegram_link";
}

export type StepStatus = "done" | "skipped" | "current" | "todo";

export function deriveSteps(f: SetupFacts): Step[] {
  const done: Record<StepId, boolean> = {
    project: f.projects > 0,
    repository: f.githubApp && f.hasRepository,
    runner: f.runnersApproved > 0,
    telegram: f.telegramConfigured && f.telegramLinked,
  };
  const linkLeft = f.telegramConfigured && !f.telegramLinked;
  return stepIds.map((id) => ({ id, done: done[id], name: id === "telegram" && linkLeft ? "telegram_link" : id }));
}

/** The step a /setup?step=<id> link opens, or null for an unknown or missing id. */
export function stepFromQuery(value: string | null): number | null {
  const i = stepIds.indexOf(value as StepId);
  return i === -1 ? null : i;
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
