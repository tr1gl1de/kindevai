import { describe, expect, it } from "vitest";
import type { GHRunner, GHRunnerOp } from "../../api/types";
import { ghRunner } from "./fixtures";
import { ACTUAL_STATES, canRun } from "./model";
import { runnerActions } from "./runnerActions";

const offered = (r: GHRunner) => {
  const a = runnerActions(r);
  return [a.primary, a.secondary, ...a.menu].filter((op): op is GHRunnerOp => !!op);
};

/** What the server takes (ghrunners/domain BeginConfirmed; app: no reregister while the App is suspended). */
function accepted(r: GHRunner, op: GHRunnerOp): boolean {
  if (r.operation) return false;
  if (r.desired === "removed") return op === "remove";
  if (op === "start" && r.repositoryGone) return false;
  return !(op === "reregister" && r.installationSuspended);
}

// KIN-623: what the head and the menu offer in each state of a runner.
describe("the actions of a runner", () => {
  const rest = ["drain", "restart", "update", "reregister", "force-stop", "remove"] as const;
  const stopped = { manualOff: true, actual: "disabled" } as const;
  it.each<[string, Partial<GHRunner>, GHRunnerOp | undefined, GHRunnerOp | undefined, readonly GHRunnerOp[]]>([
    ["working", { actual: "busy" }, undefined, "stop", rest],
    ["idle", { actual: "idle" }, undefined, "stop", rest],
    ["stopped by the Owner", stopped, "start", undefined, ["update", "reregister", "remove"]],
    ["stopped by the Owner, the stop ended as failed", { manualOff: true, actual: "failed" }, "start", undefined, ["update", "reregister", "remove"]],
    ["stopped by the Owner, image not pulled", { manualOff: true, actual: "failed", reason: "image_pull_failed" }, "start", undefined, ["update", "reregister", "remove"]],
    ["disabled", { desired: "disabled", actual: "disabled" }, "start", undefined, ["update", "reregister", "remove"]],
    ["stopped by the schedule", { actual: "suspended", reason: "schedule" }, "start", undefined, ["restart", "update", "reregister", "remove"]],
    ["suspended by the machine", { actual: "suspended", reason: "memory_pressure" }, "start", undefined, ["restart", "update", "reregister", "remove"]],
    ["failed", { actual: "failed" }, "restart", "start", ["update", "reregister", "remove"]],
    ["image not pulled", { actual: "failed", reason: "image_pull_failed" }, "update", "start", ["restart", "reregister", "remove"]],
    ["offline", { actual: "offline", reason: "connectivity" }, "restart", "start", ["update", "reregister", "remove"]],
    ["registration lost", { actual: "offline", registration: "lost" }, "reregister", "start", ["restart", "update", "remove"]],
    ["removed", { desired: "removed", actual: "stopping" }, undefined, undefined, ["remove"]],
  ])("%s", (_, over, primary, secondary, menu) => {
    const r = ghRunner(over);
    expect(runnerActions(r)).toEqual({ primary, secondary, menu: [...menu] });
    expect(offered(r).filter((op) => !accepted(r, op))).toEqual([]);
  });

  it("offers only what the server takes, and no restart of a runner that stays off, for every pair of states", () => {
    const pairs = ACTUAL_STATES.flatMap((actual) =>
      ([["enabled", false], ["enabled", true], ["disabled", false], ["removed", false]] as const).flatMap(([desired, manualOff]) =>
        [false, true].map((installationSuspended) => ghRunner({ actual, desired, manualOff, installationSuspended })),
      ),
    );
    const wrong = pairs.flatMap((r) => {
      const ops = offered(r);
      const stays = r.manualOff || r.desired !== "enabled";
      const bad = ops.filter((op) => !accepted(r, op) || !canRun(r, op) || (op === "restart" && stays));
      const twice = new Set(ops).size !== ops.length;
      return bad.length || twice || !ops.includes("remove") ? [{ desired: r.desired, manualOff: r.manualOff, actual: r.actual, ops }] : [];
    });
    expect(wrong).toEqual([]);
  });

  it("offers Re-register again once the suspension is lifted", () => {
    const lost = { actual: "offline", registration: "lost" } as const;
    expect(offered(ghRunner({ ...lost, installationSuspended: true }))).not.toContain("reregister");
    expect(runnerActions(ghRunner({ ...lost, installationSuspended: false })).primary).toBe("reregister");
  });
});
