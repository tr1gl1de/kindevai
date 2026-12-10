import { describe, expect, it } from "vitest";
import { ghRunner } from "./fixtures";
import { canRun, filterRunners, summarize } from "./model";


describe("summarize", () => {
  it("counts runners by state, online = idle + busy + draining, and groups unavailable capacity by reason", () => {
    const s = summarize([
      ghRunner({ id: "a", actual: "idle" }),
      ghRunner({ id: "b", actual: "busy" }),
      ghRunner({ id: "c", actual: "draining" }),
      ghRunner({ id: "d", actual: "suspended", reason: "memory_pressure" }),
      ghRunner({ id: "e", actual: "suspended", reason: "memory_pressure" }),
      ghRunner({ id: "f", actual: "offline", reason: "connectivity" }),
      ghRunner({ id: "g", actual: "failed", reason: "image_pull_failed" }),
      ghRunner({ id: "h", actual: "disabled", manualOff: true, reason: "manual" }),
      ghRunner({ id: "i", actual: "offline" }),
    ]);
    expect(s).toMatchObject({ total: 9, online: 3, idle: 1, busy: 1, offline: 2, suspended: 2, failed: 1 });
    expect(s.cpuMillis).toBe(18000);
    expect(s.unavailable).toEqual([
      { key: "memory_pressure", count: 2 },
      { key: "connectivity", count: 1 },
      { key: "image_pull_failed", count: 1 },
      { key: "manual", count: 1 },
      { key: "state_offline", count: 1 },
    ]);
  });
});

describe("filterRunners", () => {
  it("filters by server, repository and state; empty values match all", () => {
    const rs = [ghRunner({ id: "a" }), ghRunner({ id: "b", nodeId: "n2", actual: "busy" }), ghRunner({ id: "c", repository: "acme/web" })];
    expect(filterRunners(rs, { node: "n2", repo: "", state: "" }).map((r) => r.id)).toEqual(["b"]);
    expect(filterRunners(rs, { node: "", repo: "acme/web", state: "" }).map((r) => r.id)).toEqual(["c"]);
    expect(filterRunners(rs, { node: "", repo: "", state: "idle" }).map((r) => r.id)).toEqual(["a", "c"]);
  });
});

describe("canRun", () => {
  it("allows nothing while an operation runs and only remove after removal", () => {
    const locked = ghRunner({ operation: { id: "x", op: "restart", since: "2026-12-01T08:58:00Z" } });
    expect(canRun(locked, "stop")).toBe(false);
    expect(canRun(locked, "remove")).toBe(false);
    const removed = ghRunner({ desired: "removed" });
    expect(canRun(removed, "start")).toBe(false);
    expect(canRun(removed, "remove")).toBe(true);
  });
  it("offers Start to a stopped runner and the stops to a running one", () => {
    expect(canRun(ghRunner({ actual: "disabled", manualOff: true }), "start")).toBe(true);
    expect(canRun(ghRunner({ actual: "disabled", manualOff: true }), "stop")).toBe(false);
    expect(canRun(ghRunner({ actual: "busy" }), "start")).toBe(false);
    expect(canRun(ghRunner({ actual: "busy" }), "force-stop")).toBe(true);
    expect(canRun(ghRunner({ actual: "suspended", reason: "cpu_pressure" }), "start")).toBe(true);
    expect(canRun(ghRunner({ repositoryGone: true, actual: "disabled", desired: "disabled" }), "start")).toBe(false);
  });
});
