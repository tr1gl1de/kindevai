import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { MAX_COUNT, MIN_MEMORY_BYTES } from "./deploy";
import { snap } from "../../ui/Slider";
import { budgetMemoryStop, FALLBACK, firstPositive, LIMITS, runnerCpuScale, scaleEnd } from "./limits";
import { defaultPolicy, MAX_CPU_MILLIS, MAX_POLICY_SECONDS, MAX_RESOURCE_BYTES } from "./policy";

// KIN-409 AC 1: the sliders' ranges are the server's. The golden is written by internal/ghrunners/app/limits_test.go
// from the Go constants (go test -update); a drift on either side fails here.
const golden = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/ghrunners/app/testdata/limits.golden.json"), "utf8"),
) as { policy: Record<string, number>; runner: Record<string, number>; defaultPolicy: unknown };

describe("GH runner and server policy limits match the backend validation (KIN-409 AC 1)", () => {
  it("has the server's ranges and defaults", () => {
    expect(LIMITS.policy).toEqual(golden.policy);
    expect(LIMITS.runner).toEqual(golden.runner);
    expect(defaultPolicy()).toEqual(golden.defaultPolicy);
  });

  it("feeds the form rules the same bounds", () => {
    expect(MAX_POLICY_SECONDS).toBe(golden.policy.secondsMax);
    expect(MAX_RESOURCE_BYTES).toBe(golden.policy.bytesMax);
    expect(MAX_CPU_MILLIS).toBe(golden.policy.budgetCpuMillisMax);
    expect(MAX_COUNT).toBe(golden.runner.deployCountMax);
    expect(MIN_MEMORY_BYTES).toBe(golden.runner.memoryBytesMin);
  });

  it("ends a size scale at the machine, never below a set value and never above the server's maximum", () => {
    expect(scaleEnd(0, 0.25, 1024, 16)).toBe(16);
    expect(scaleEnd(0, 0.25, 1024, 16, 20.1)).toBe(20.25);
    expect(scaleEnd(0.5, 0.25, 1024, 0)).toBe(0.75);
    expect(scaleEnd(0, 0.25, 1024, 5000)).toBe(1024);
    expect(scaleEnd(0, 0.25, 1024, FALLBACK.cores, Number.NaN)).toBe(64);
  });

  it("treats a size of 0 as unknown and takes the next one", () => {
    expect(firstPositive(0, 16)).toBe(16);
    expect(firstPositive(undefined, null, Number.NaN, 8)).toBe(8);
    expect(firstPositive(0)).toBeUndefined();
  });

  it("keeps a stored runner CPU below a quarter on the scale, never under the server's minimum (KIN-409 review)", () => {
    const usual = runnerCpuScale(2000, 16);
    expect(usual).toEqual({ min: 0.25, max: 16, step: 0.25 });
    for (const millis of [100, 1, 125, 2000]) {
      const s = runnerCpuScale(millis, 16, 2);
      expect(s.min).toBeGreaterThanOrEqual(LIMITS.runner.cpuMillisMin / 1000);
      expect(snap(millis / 1000, s.min, s.max, s.step)).toBe(millis / 1000);
      expect(snap(2, s.min, s.max, s.step)).toBe(2); // the default stays reachable
    }
    expect(runnerCpuScale(100, 16).min).toBe(0.1);
  });

  it("has no memory budget stop the server refuses: none, then one runner's minimum (KIN-409 review)", () => {
    const least = golden.policy.budgetMemoryBytesMinWhenSet! / 2 ** 30;
    expect(budgetMemoryStop(0.25, 0)).toBe(least); // a step up from none
    expect(budgetMemoryStop(0.25, least)).toBe(0); // a step down from the minimum
    expect(budgetMemoryStop(0.25, 12)).toBe(least); // typed: the nearer one
    expect(budgetMemoryStop(0.1, 12)).toBe(0);
    expect(budgetMemoryStop(12, 0)).toBe(12);
  });
});
