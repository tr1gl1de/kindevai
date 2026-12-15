import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import { MAX_COUNT, MIN_MEMORY_BYTES } from "./deploy";
import { FALLBACK, LIMITS, scaleEnd } from "./limits";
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
});
