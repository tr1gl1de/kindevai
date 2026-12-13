import type { GitHubApp, Runner, RunnerCheck, SetupGuide } from "../../api/types";
import { incomplete } from "../integrations/status";
import { stepsOf } from "../machines/readiness";

/** The steps of the first run (KIN-282), in order: from the Owner's account to the first task. */
export const stepIds = ["owner", "github", "project", "machine", "cli", "task"] as const;
export type StepId = (typeof stepIds)[number];

/** What the installation really has; the steps' progress is derived from it, never stored as a flag. */
export interface SetupFacts {
  github: GitHubApp | null;
  guide: Pick<SetupGuide, "repository" | "hasPullRequest">;
  runners: Runner[];
  checks: RunnerCheck[];
}

export interface Step {
  id: StepId;
  done: boolean;
}

/** The App is connected and installed somewhere, with all it asks for. A running test does not undo that. */
export function githubReady(app: GitHubApp | null): boolean {
  if (!app || app.check.status === "failed") return false;
  return app.installations ? !incomplete(app) : app.check.status === "ok";
}

const works = (r: Runner, projectId: string | undefined) => !projectId || r.projects.some((p) => p.id === projectId);

/** Everything but the AI CLI, which is a step of its own; the rule is the machine's page's (KIN-275). */
const left = (r: Runner, check: RunnerCheck | undefined) => stepsOf(r, check).filter((s) => s.step !== "cli" && s.state !== "done").length;

export const cliReady = (r: Runner | undefined) => !!r?.clis?.some((c) => c.installed && c.login === "signed_in");

export interface Machine {
  runner: Runner;
  check: RunnerCheck | undefined;
  /** It may get the project's AI work as soon as a CLI is signed in. */
  ready: boolean;
}

/** The machine the guide works with: the one that is closest to taking the project's work. */
export function setupMachine(runners: Runner[], checks: RunnerCheck[], projectId: string | undefined): Machine | undefined {
  const score = (r: Runner, c: RunnerCheck | undefined) => left(r, c) * 4 + (works(r, projectId) ? 0 : 2) + (cliReady(r) ? 0 : 1);
  const all = runners
    .filter((r) => r.status !== "revoked")
    .map((runner) => ({ runner, check: checks.find((c) => c.runnerId === runner.id) }))
    .sort((a, b) => score(a.runner, a.check) - score(b.runner, b.check));
  const best = all[0];
  return best && { ...best, ready: left(best.runner, best.check) === 0 && works(best.runner, projectId) };
}

export function deriveSteps(f: SetupFacts): Step[] {
  const machine = setupMachine(f.runners, f.checks, f.guide.repository?.projectId);
  const done: Record<StepId, boolean> = {
    owner: true, // only the Owner sees the guide
    github: githubReady(f.github),
    project: f.guide.repository?.ready === true,
    machine: machine?.ready === true,
    cli: cliReady(machine?.runner),
    task: f.guide.hasPullRequest,
  };
  return stepIds.map((id) => ({ id, done: done[id] }));
}

/** Names of the steps before KIN-282, still in bookmarks. */
const OLD: Record<string, StepId> = { repository: "project", runner: "machine" };

/** The step a /setup?step=<id> link opens, or undefined for an unknown or missing id; the Owner's step has nothing to open. */
export function stepFromQuery(value: string | null): StepId | undefined {
  const id = OLD[value ?? ""] ?? stepIds.find((s) => s === value);
  return id === "owner" ? undefined : id;
}

/** The first step still open after `after` (from the start without it), wrapping around; undefined when none is. */
export function nextOpen(steps: Step[], after?: StepId): StepId | undefined {
  const i = steps.findIndex((s) => s.id === after) + 1;
  return [...steps.slice(i), ...steps.slice(0, i)].find((s) => !s.done && s.id !== after)?.id;
}

/** Finished for good once a task got as far as a pull request: a machine that goes offline later does not undo it. */
export const complete = (steps: Step[]) => steps.some((s) => s.id === "task" && s.done);

export const doneCount = (steps: Step[]) => steps.filter((s) => s.done).length;
