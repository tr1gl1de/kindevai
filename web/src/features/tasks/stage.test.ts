// KIN-691: the stage an agent task is at, from its state, wait reason and holds; never guessed.
import { describe, expect, it } from "vitest";
import type { BlockerKind, TaskState, WaitReason } from "../../api/types";
import { stageOf } from "./stage";

describe("the stage of a card's task", () => {
  it.each<[TaskState, string | undefined]>([
    ["CREATED", "plan"],
    ["ANALYZING", "plan"],
    ["AWAITING_APPROVAL", "approval"],
    ["READY", "work"],
    ["RUNNING", "work"],
    ["VERIFYING", "review"],
    ["COMPLETED", "done"],
    ["BLOCKED", undefined],
    ["FAILED", undefined],
    ["CANCELLED", undefined],
  ])("is told by the state %s alone", (state, stage) => {
    expect(stageOf({ state })).toBe(stage);
  });

  it.each<[WaitReason, string | undefined]>([
    ["ci", "review"],
    ["decision", "work"],
    ["approval", undefined],
    ["runner", undefined],
    ["network", undefined],
    ["cli_limit", undefined],
    ["agent", undefined],
  ])("of a blocked task follows the reason %s", (blockReason, stage) => {
    expect(stageOf({ state: "BLOCKED", blockReason })).toBe(stage);
  });

  it.each<[BlockerKind, string]>([
    ["approval_plan", "approval"],
    ["approval_scope", "work"],
    ["approval_merge", "merge"],
    ["merge_failed", "merge"],
    ["ci_failing", "review"],
    ["ci_no_checks", "review"],
    ["pr_failed", "review"],
    ["review_findings", "review"],
    ["planning_queued", "plan"],
    ["plan_needed", "plan"],
    ["decision", "work"],
  ])("takes the hold %s over the state", (kind, stage) => {
    expect(stageOf({ state: "BLOCKED", blockReason: "approval" }, [{ kind }])).toBe(stage);
  });

  it("ignores holds of another card and holds read before the task changed", () => {
    expect(stageOf({ state: "RUNNING" }, [{ kind: "dependency" }, { kind: "manual" }, { kind: "ci_failing", taskState: "BLOCKED" }])).toBe("work");
  });

  it.each<["waiting" | "merged" | "failed"]>([["waiting"], ["merged"], ["failed"]])("is at the merge once a current pull request's merge is %s", (merge) => {
    expect(stageOf({ state: "VERIFYING" }, [], [{ merge }])).toBe("merge");
  });

  it("takes a pull request's merge only while the task is verified, and only of the current run", () => {
    expect(stageOf({ state: "VERIFYING" }, [], [{ merge: "waiting", current: false }, {}])).toBe("review");
    expect(stageOf({ state: "RUNNING" }, [], [{ merge: "merged" }])).toBe("work");
    expect(stageOf({ state: "BLOCKED", blockReason: "runner" }, [], [{ merge: "waiting" }])).toBeUndefined();
    expect(stageOf({ state: "FAILED" }, [], [{ merge: "failed" }])).toBeUndefined();
    expect(stageOf({ state: "VERIFYING" }, [{ kind: "ci_failing" }], [{ merge: "waiting" }])).toBe("review");
  });

  it("is not told for a finished task by an old hold", () => {
    expect(stageOf({ state: "FAILED" }, [{ kind: "ci_failing" }])).toBeUndefined();
  });
});
