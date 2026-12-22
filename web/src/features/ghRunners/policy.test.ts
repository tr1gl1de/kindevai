import { describe, expect, it } from "vitest";
import type { ResourcePolicy } from "../../api/types";
import { blocking, changedPolicy, defaultPolicy, ownSettings, policyIssues } from "./policy";

const GiB = 2 ** 30;
const MiB = 2 ** 20;
const withPolicy = (f: (x: ResourcePolicy) => void): ResourcePolicy => {
  const x = defaultPolicy();
  f(x);
  return x;
};
const codes = (pol: ResourcePolicy, budget = { cpuMillis: 0, memoryBytes: 0 }) => policyIssues(pol, budget).map((i) => `${i.level}:${i.code}`);

describe("policy issues (KIN-220 AC: conflicting thresholds warn)", () => {
  it("has none for the defaults of KIN-A-30 §9.3", () => {
    expect(policyIssues(defaultPolicy(), { cpuMillis: 0, memoryBytes: 0 })).toEqual([]);
  });

  it("refuses a memory budget below one runner's minimum, as app.SetPolicy does (KIN-409 AC 1)", () => {
    expect(codes(defaultPolicy(), { cpuMillis: 0, memoryBytes: 256 * MiB })).toContain("error:budgetRange");
    expect(codes(defaultPolicy(), { cpuMillis: 0, memoryBytes: 512 * MiB })).toEqual([]);
  });

  it("refuses a memory recovery threshold below the suspend threshold (the server answers 422)", () => {
    const p = withPolicy((x) => (x.recovery.memoryAvailableAbovePercent = 10));
    expect(codes(p)).toContain("error:recoveryMemoryBelowSuspend");
    expect(blocking(policyIssues(p, { cpuMillis: 0, memoryBytes: 0 }))).toBe(true);
  });

  it("warns when the memory recovery threshold is not above the suspend threshold (only the margin keeps them apart)", () => {
    const p = withPolicy((x) => (x.recovery.memoryAvailableAbovePercent = 20));
    expect(codes(p)).toEqual(["warning:recoveryMemoryNotAbove"]);
    expect(blocking(policyIssues(p, { cpuMillis: 0, memoryBytes: 0 }))).toBe(false);
  });

  it("refuses CPU recovery above the suspend threshold and warns when they are equal", () => {
    expect(codes(withPolicy((x) => (x.recovery.cpuBelowPercent = 90)))).toContain("error:recoveryCpuAboveSuspend");
    expect(codes(withPolicy((x) => (x.recovery.cpuBelowPercent = 85)))).toEqual(["warning:recoveryCpuNotBelow"]);
  });

  it("refuses a critical memory threshold above the suspend one and warns on absolute minimums out of order", () => {
    expect(codes(withPolicy((x) => (x.critical.memoryAvailableBelowPercent = 25)))).toContain("error:criticalAboveSuspend");
    expect(codes(withPolicy((x) => (x.critical.minAvailableMemoryBytes = 2 * GiB)))).toContain("warning:criticalBytesAboveSuspend");
  });

  it("checks ranges: percent 0..100, seconds 0..86400, a check interval when enabled", () => {
    expect(codes(withPolicy((x) => (x.suspend.cpuAbovePercent = 120)))).toContain("error:percentRange");
    expect(codes(withPolicy((x) => (x.cooldownSec = 100_000)))).toContain("error:secondsRange");
    expect(codes(withPolicy((x) => (x.checkIntervalSec = 0)))).toContain("error:checkInterval");
    expect(codes(withPolicy((x) => ((x.checkIntervalSec = 0), (x.enabled = false))))).not.toContain("error:checkInterval");
  });

  it("refuses a budget or a size the server would not accept (negative, over 1024 CPUs or 1 PiB)", () => {
    expect(codes(defaultPolicy(), { cpuMillis: -1, memoryBytes: 0 })).toContain("error:budgetRange");
    expect(codes(defaultPolicy(), { cpuMillis: 1_025_000, memoryBytes: 0 })).toContain("error:budgetRange");
    expect(codes(defaultPolicy(), { cpuMillis: 0, memoryBytes: 2 ** 51 })).toContain("error:budgetRange");
    expect(codes(withPolicy((x) => (x.disk.minFreeBytes = 2 ** 51)))).toContain("error:bytesRange");
  });
});

describe("what the page changes and what it only shows (KIN-587)", () => {
  const stored = withPolicy((x) => {
    x.suspend.cpuAbovePercent = 70;
    x.critical.forceStop = true;
    x.autoResume = false;
  });

  it("changes nothing when nothing was decided", () => {
    expect(changedPolicy(stored, {})).toEqual(stored);
  });

  it("keeps the force stop through the pause and the standard values, and never turns it on", () => {
    expect(changedPolicy(stored, { pause: true, standard: true }).critical.forceStop).toBe(true);
    expect(changedPolicy(stored, { forceStopOff: true }).critical.forceStop).toBe(false);
    expect(changedPolicy(defaultPolicy(), { pause: true, standard: true }).critical.forceStop).toBe(false);
  });

  it("lists every stored value that differs from the standard one", () => {
    expect(ownSettings(defaultPolicy())).toEqual([]);
    expect(ownSettings(stored).map((s) => s.key)).toEqual(["suspendCpu", "autoResume"]);
    expect(ownSettings(changedPolicy(stored, { standard: true }))).toEqual([]);
  });
});
