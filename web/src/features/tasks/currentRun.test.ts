// KIN-136: the context panel's runner status follows the task's current attempt (execution step or planner run).
import { describe, expect, it } from "vitest";
import type { Attempt, PlanningRun, Step, TaskDetail } from "../../api/types";
import { currentRun } from "./currentRun";

const attempt = (over: Partial<Attempt>): Attempt => ({
  number: 1, runnerId: "r1", fence: 1, state: "SUCCEEDED", startedAt: "2026-12-07T10:00:00Z",
  finishedAt: "2026-12-07T10:01:00Z", agent: "claude", workStartedAt: null, workEndedAt: null, workStatus: "complete",
  workMs: 0, ...over,
});
const step = (id: string, attempts: Attempt[]): Step => ({
  id, key: id, title: `Step ${id}`, repository: "acme/app", dependsOn: [], state: "SUCCEEDED", fence: 1, attempts,
  agentTime: { ms: 0, status: "none" },
});
const planning = (over: Partial<PlanningRun>): PlanningRun => ({
  id: "pl1", state: "SUCCEEDED", stepId: "plan", attempt: 1, used: 1, maxAttempts: 3, agent: "codex", runnerId: "r9",
  hasSession: false, notBefore: null, revision: 1, issueText: false, articles: [], createdAt: "2026-12-07T09:00:00Z",
  updatedAt: "2026-12-07T09:05:00Z", ...over,
});
const detail = (steps: Step[], plan: PlanningRun | null = null): TaskDetail => ({
  task: { id: "t1", projectId: "p1", title: "T", state: "RUNNING", planRevision: 1, createdAt: "", updatedAt: "" },
  revision: null, planning: plan, canManage: false,
  execution: steps.length ? { id: "e1", planRevision: 1, planHash: "", state: "RUNNING", createdAt: "", finishedAt: null,
    steps, agentTime: { ms: 0, status: "none" } } : null,
  time: { agentMs: 0, agentStatus: "none", calendarMs: 0, running: false, started: false },
});

describe("currentRun", () => {
  it("is null for a task that never ran", () => {
    expect(currentRun(detail([]))).toBeNull();
  });

  it("prefers a running attempt over a later finished one", () => {
    const d = detail([
      step("a", [attempt({ number: 2, runnerId: "r1", state: "RUNNING", startedAt: "2026-12-07T10:00:00Z", finishedAt: null })]),
      step("b", [attempt({ number: 1, runnerId: "r2", startedAt: "2026-12-07T11:00:00Z" })]),
    ]);
    expect(currentRun(d)).toEqual({ runnerId: "r1", attempt: 2, agent: "claude", model: undefined, step: "Step a", live: true });
  });

  it("falls back to the latest attempt of the execution", () => {
    const d = detail([
      step("a", [attempt({ number: 1, runnerId: "r1", startedAt: "2026-12-07T10:00:00Z" })]),
      step("b", [attempt({ number: 3, runnerId: "r2", startedAt: "2026-12-07T11:00:00Z", model: "gpt" })]),
    ]);
    expect(currentRun(d)).toMatchObject({ runnerId: "r2", attempt: 3, model: "gpt", live: false });
  });

  it("uses the planner run while it runs, and when there is no execution", () => {
    expect(currentRun(detail([], planning({})))).toMatchObject({ runnerId: "r9", attempt: 1, agent: "codex", live: false });
    const d = detail([step("a", [attempt({ startedAt: "2026-12-07T10:00:00Z" })])], planning({ state: "RUNNING", attempt: 2 }));
    expect(currentRun(d)).toMatchObject({ runnerId: "r9", attempt: 2, live: true });
  });

  it("skips a planner run that has no runner yet", () => {
    expect(currentRun(detail([], planning({ runnerId: undefined, state: "QUEUED" })))).toBeNull();
  });
});
