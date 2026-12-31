import type { Blocker, BlockerKind, TaskDetail } from "../../api/types";
import { blockerDetail } from "../blockers/model";
import { mergeRefusalOf } from "./mergeRefusal";

/** The codes there are words for (blockers.kind_*). A newer server's kind is not guessed at. */
const KNOWN: Record<BlockerKind, true> = {
  decision: true, approval_plan: true, approval_scope: true, approval_merge: true, ci_failing: true, ci_no_checks: true,
  merge_failed: true, pr_failed: true, runner_offline: true, runner_disabled: true, pinned_runner_offline: true,
  pinned_runner_disabled: true, runner_lost: true, no_runner: true, sdk_install_failed: true, runners_at_limit: true, cli_limit: true,
  agent_unavailable: true, network: true, planning_queued: true, plan_needed: true, review_findings: true, failed: true,
  dependency: true, manual: true,
};

export interface Failure {
  /** The blocker that names the cause; absent when no known code does. */
  cause?: Blocker;
  /** What else holds the task. */
  others: Blocker[];
  /** What the platform, the agent's CLI or GitHub said. Untrusted: plain text, folded. */
  detail?: string;
  /** Where a FAILED task stopped, when the server's facts say (no reading of free text). */
  where?: FailedAt;
  attempts: number;
  ciRounds: number;
  ciMax: number;
}

export interface FailedAt {
  why: "tests" | "review" | "publish" | "error" | "planning" | "unanswered" | "unknown";
  step?: string;
  stepId?: string;
  /** The number of the step's failed attempt. */
  attempt?: number;
}

/** How the platform begins a step's reason when its question expired (workflow app `expireDecision`): its own words, not the agent's. */
const UNANSWERED = "the agent's decision request was not answered by ";

/** A planning that failed after the run began (a replan): the run's failed step is history then. */
function replanFailed(d: TaskDetail): boolean {
  return d.planning?.state === "FAILED" && (!d.execution || Date.parse(d.planning.createdAt) > Date.parse(d.execution.createdAt));
}

function failedAt(d: TaskDetail): FailedAt | undefined {
  if (replanFailed(d)) return { why: "planning" };
  const step = (d.execution?.steps ?? []).find((s) => s.state === "FAILED");
  if (!step) return d.planning?.state === "FAILED" ? { why: "planning" } : undefined;
  const last = step.attempts.at(-1);
  // A cancelled attempt did not fail: the step did, while it waited. No attempt to link.
  if (last?.state === "CANCELLED") {
    return { why: step.reason?.startsWith(UNANSWERED) ? "unanswered" : "unknown", step: step.title, stepId: step.id };
  }
  const why = last?.testStatus === "failed" ? "tests" : last?.role === "publisher" ? "publish" : last?.role === "reviewer" ? "review" : "error";
  return { why, step: step.title, stepId: step.id, attempt: last?.number };
}

/**
 * KIN-583: why a FAILED or BLOCKED task stands still and what was tried, from what the task and its blockers carry.
 * Nothing is read out of free text: a cause comes from a blocker's kind only.
 */
export function failureOf(d: TaskDetail, blockers: Blocker[]): Failure | undefined {
  const task = d.task;
  if (task.state !== "FAILED" && task.state !== "BLOCKED") return undefined;
  // A blocker read before the task's last change no longer holds.
  const held = blockers.filter((b) => b.taskId === task.id && (!b.taskState || b.taskState === task.state))
    .sort((x, y) => Number(y.actionable) - Number(x.actionable));
  const cause = held.find((b) => Object.hasOwn(KNOWN, b.kind));
  const steps = d.execution?.steps ?? [];
  const prs = (d.pullRequests ?? []).filter((p) => p.current !== false);
  const ci = prs.reduce((most, p) => ((p.ciRound ?? 0) > (most?.ciRound ?? 0) ? p : most), prs[0]);
  // A question of the agent is not a technical text: it stands on its own card with the answers.
  const said = cause && cause.kind !== "decision" ? blockerDetail(cause) : undefined;
  return {
    cause,
    others: held.filter((b) => b !== cause && Object.hasOwn(KNOWN, b.kind)),
    detail: said || task.reason || (replanFailed(d) ? undefined : steps.find((s) => s.state === "FAILED" && s.reason)?.reason),
    where: task.state === "FAILED" ? failedAt(d) : undefined,
    attempts: steps.reduce((n, s) => n + s.attempts.length, d.planning?.used ?? 0),
    ciRounds: ci?.ciRound ?? 0,
    ciMax: ci?.ciMaxRounds ?? 0,
  };
}

/**
 * The refused merge the header tells with its own link to GitHub (KIN-528): only when it is the cause that the header
 * explains. Anywhere else the pull request's row has to say it itself.
 */
export function refusalSaid(d: TaskDetail, failure: Failure | undefined) {
  return failure && (!failure.cause || failure.cause.kind === "merge_failed") ? mergeRefusalOf(d) : undefined;
}
