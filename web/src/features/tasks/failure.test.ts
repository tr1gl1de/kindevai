// KIN-583: why a FAILED or BLOCKED task stands still, from the codes the server sends.
import { describe, expect, it } from "vitest";
import type { Blocker, TaskDetail } from "../../api/types";
import { failureOf } from "./failure";

const detail = (over: Partial<TaskDetail["task"]> = {}, more: Partial<TaskDetail> = {}): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "T", state: "BLOCKED", planRevision: 1, createdAt: "", updatedAt: "", ...over },
  execution: null, pullRequests: [], ...more,
}) as TaskDetail;
const blocker = (over: Partial<Blocker> = {}): Blocker => ({
  id: "b", kind: "merge_failed", taskId: "t1", actionable: true, who: { kind: "owner" }, action: "retry_merge",
  where: { href: "/tasks/t1#ci" }, detail: "Pull Request is not mergeable", ...over,
}) as Blocker;

describe("failureOf", () => {
  it.each(["CREATED", "RUNNING", "VERIFYING", "COMPLETED", "CANCELLED"] as const)("is nothing for %s", (state) => {
    expect(failureOf(detail({ state }), [blocker()])).toBeUndefined();
  });

  it("takes the cause from a known blocker, the actionable one first", () => {
    const f = failureOf(detail(), [blocker({ id: "a", kind: "cli_limit", actionable: false }), blocker()]);
    expect(f?.cause?.kind).toBe("merge_failed");
    expect(f?.others.map((b) => b.kind)).toEqual(["cli_limit"]);
    expect(f?.detail).toBe("Pull Request is not mergeable");
  });

  it.each<[string, Blocker[]]>([
    ["no blocker", []],
    ["a kind it does not know", [blocker({ kind: "new_thing" as Blocker["kind"] })]],
    ["a blocker of another task or of a state that is gone", [blocker({ taskId: "t2" }), blocker({ taskState: "RUNNING" })]],
  ])("has no cause with %s", (_, blockers) => {
    expect(failureOf(detail({ state: "FAILED", reason: "boom" }), blockers)?.cause).toBeUndefined();
    expect(failureOf(detail({ state: "FAILED", reason: "boom" }), blockers)?.detail).toBe("boom");
  });

  it("falls back to the task's reason, then the failed step's, for the technical text", () => {
    const execution = { steps: [{ state: "FAILED", reason: "exit status 2", attempts: [{}, {}] }] } as unknown as TaskDetail["execution"];
    expect(failureOf(detail({ state: "FAILED" }, { execution }), [])?.detail).toBe("exit status 2");
    expect(failureOf(detail({ state: "FAILED", reason: "why" }, { execution }), [])?.detail).toBe("why");
  });

  it("counts what was tried: attempts and CI fixes", () => {
    const execution = { steps: [{ attempts: [{}, {}] }, { attempts: [{}] }] } as unknown as TaskDetail["execution"];
    const pullRequests = [{ current: true, ciRound: 2, ciMaxRounds: 3 }] as TaskDetail["pullRequests"];
    expect(failureOf(detail({}, { execution, pullRequests }), [])).toMatchObject({ attempts: 3, ciRounds: 2, ciMax: 3 });
  });

  it("counts the planner's attempts too", () => {
    const planning = { used: 3, state: "FAILED" } as TaskDetail["planning"];
    expect(failureOf(detail({ state: "FAILED" }, { planning }), [])).toMatchObject({ attempts: 3, where: { why: "planning" } });
  });

  it.each([
    ["tests", { testStatus: "failed", role: "implementer" }],
    ["publish", { role: "publisher" }],
    ["review", { role: "reviewer" }],
    ["error", { role: "implementer" }],
  ] as const)("says which step failed and how: %s", (why, last) => {
    const execution = { steps: [{ id: "s1", title: "API", state: "FAILED", attempts: [{ number: 1 }, { number: 2, state: "FAILED", ...last }] }] } as unknown as TaskDetail["execution"];
    expect(failureOf(detail({ state: "FAILED" }, { execution }), [])?.where).toEqual({ why, step: "API", stepId: "s1", attempt: 2 });
  });

  it.each([
    ["unanswered", "the agent's decision request was not answered by 2026-12-22T10:00:00Z"],
    ["unknown", "the agent asked for a decision, but decision requests are not configured"],
  ])("never calls a cancelled attempt an error and links none: %s", (why, reason) => {
    const execution = { steps: [{ id: "s1", title: "API", state: "FAILED", reason, attempts: [{ number: 1, state: "CANCELLED", role: "implementer" }] }] } as unknown as TaskDetail["execution"];
    expect(failureOf(detail({ state: "FAILED" }, { execution }), [])?.where).toEqual({ why, step: "API", stepId: "s1" });
  });

  it("shows a planning failure newer than the run, not the old run's step (KIN-583)", () => {
    const execution = { createdAt: "2026-12-20T10:00:00Z", steps: [{ id: "s1", title: "API", state: "FAILED", reason: "old", attempts: [{ number: 1 }] }] } as unknown as TaskDetail["execution"];
    const planning = (createdAt: string) => ({ used: 1, state: "FAILED", createdAt }) as TaskDetail["planning"];
    const newer = failureOf(detail({ state: "FAILED" }, { execution, planning: planning("2026-12-21T10:00:00Z") }), []);
    expect(newer?.where).toEqual({ why: "planning" });
    expect(newer?.detail).toBeUndefined();
    const older = failureOf(detail({ state: "FAILED" }, { execution, planning: planning("2026-12-19T10:00:00Z") }), []);
    expect(older?.where?.step).toBe("API");
  });

  it("names no place when the server names none, and none for a blocked task", () => {
    expect(failureOf(detail({ state: "FAILED" }), [])?.where).toBeUndefined();
    const execution = { steps: [{ id: "s1", title: "API", state: "FAILED", attempts: [] }] } as unknown as TaskDetail["execution"];
    expect(failureOf(detail({ state: "BLOCKED" }, { execution }), [])?.where).toBeUndefined();
  });

});
