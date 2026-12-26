import type { BlockerKind, PullRequest, TaskState, WaitReason } from "../../api/types";
import type { Stage } from "../../ui/StageTrack";

// KIN-691: the stage of an agent task, for ui/StageTrack, from its state, wait reason, holds and pull requests. A stage that cannot
// be told is not guessed: a finished-badly task, or one waiting for a machine before or during the work, draws no track.

/** A hold that names a place on the way; the others (a machine, a limit, a link, a note) do not. */
const BY_HOLD: Partial<Record<BlockerKind, Stage>> = {
  planning_queued: "plan",
  plan_needed: "plan",
  approval_plan: "approval",
  approval_scope: "work", // raised mid-work, by a step: the "approval" stage is the plan's
  decision: "work",
  ci_failing: "review",
  ci_no_checks: "review",
  review_findings: "review",
  pr_failed: "review",
  approval_merge: "merge",
  merge_failed: "merge",
};

const BY_STATE: Partial<Record<TaskState, Stage | "done">> = {
  CREATED: "plan",
  ANALYZING: "plan",
  AWAITING_APPROVAL: "approval",
  READY: "work",
  RUNNING: "work",
  VERIFYING: "review",
  COMPLETED: "done",
};

/** A blocked task by its reason; the other reasons may hold it anywhere. */
const BY_REASON: Partial<Record<WaitReason, Stage>> = { ci: "review", decision: "work" };

/** The current run's merge has begun. A pull request that is closed or was never opened counts only once merged. */
const merging = (p: Pick<PullRequest, "merge" | "current" | "state" | "mergeCause">) =>
  p.current !== false && !!p.merge && p.mergeCause !== "closed" && (p.state === "open" || p.merge === "merged");

export function stageOf(
  task: { state: TaskState; blockReason?: WaitReason },
  holds: readonly { kind: BlockerKind; taskState?: TaskState }[] = [],
  // KIN-690: the task page knows the pull requests too: a verified task whose merge has begun is at the merge.
  prs: readonly Pick<PullRequest, "merge" | "current" | "state" | "mergeCause">[] = [],
): Stage | "done" | undefined {
  const { state, blockReason } = task;
  if (state === "COMPLETED") return "done";
  if (state === "FAILED" || state === "CANCELLED") return undefined;
  for (const h of holds) {
    // A hold read before the task's last change no longer holds (ownerState.ts).
    const stage = (!h.taskState || h.taskState === state) && BY_HOLD[h.kind];
    if (stage) return stage;
  }
  if (state === "VERIFYING" && prs.some(merging)) return "merge";
  if (state === "BLOCKED") return blockReason && BY_REASON[blockReason];
  return BY_STATE[state];
}
