import { describe, expect, it } from "vitest";
import type { ResourcePolicy } from "../../api/types";
import { blocking, defaultPolicy, memoryBands, policyIssues, recoveryMargins } from "./policy";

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

  it("warns about settings that leave runners unprotected or stopped", () => {
    expect(codes(withPolicy((x) => (x.autoResume = false)))).toContain("warning:noAutoResume");
    expect(codes(withPolicy((x) => (x.critical.forceStop = true)))).toContain("warning:forceStop");
    expect(codes(withPolicy((x) => (x.enabled = false)))).toContain("warning:disabled");
  });

  it("refuses a budget or a size the server would not accept (negative, over 1024 CPUs or 1 PiB)", () => {
    expect(codes(defaultPolicy(), { cpuMillis: -1, memoryBytes: 0 })).toContain("error:budgetRange");
    expect(codes(defaultPolicy(), { cpuMillis: 1_025_000, memoryBytes: 0 })).toContain("error:budgetRange");
    expect(codes(defaultPolicy(), { cpuMillis: 0, memoryBytes: 2 ** 51 })).toContain("error:budgetRange");
    expect(codes(withPolicy((x) => (x.disk.minFreeBytes = 2 ** 51)))).toContain("error:bytesRange");
  });
});

describe("recovery margins (KIN-215 hysteresis)", () => {
  it("raises memory recovery to the suspend threshold plus a quarter, at most 512 MiB", () => {
    // 16 GiB: suspend max(20% = 3.2 GiB, 1 GiB) = 3.2 GiB; margin min(0.8 GiB, 512 MiB) = 512 MiB → 3.7 GiB < 30% = 4.8 GiB.
    const m = recoveryMargins(defaultPolicy(), 16 * GiB);
    expect(m.memory).toEqual({ suspendBytes: Math.floor(16 * GiB * 0.2), recoveryBytes: Math.floor(16 * GiB * 0.3), raised: false });
    // 2 GiB: suspend max(0.4 GiB, 1 GiB) = 1 GiB; floor 1 GiB + 256 MiB beats 30% (0.6 GiB).
    expect(recoveryMargins(defaultPolicy(), 2 * GiB).memory).toEqual({ suspendBytes: GiB, recoveryBytes: GiB + 256 * MiB, raised: true });
    expect(recoveryMargins(defaultPolicy()).memory).toBeNull();
  });

  it("needs the disk minimum plus a quarter (at most 2 GiB) and PSI below half its threshold", () => {
    const m = recoveryMargins(defaultPolicy());
    expect(m.diskBytes).toBe(10 * GiB + 2 * GiB);
    expect(recoveryMargins(withPolicy((x) => (x.disk.minFreeBytes = 4 * GiB))).diskBytes).toBe(5 * GiB);
    expect(m.psiMemory).toBe(10);
    expect(m.psiIo).toBe(15);
    expect(m.cpu).toBe(50);
    expect(recoveryMargins(withPolicy((x) => (x.recovery.cpuBelowPercent = 0))).cpu).toBe(85);
  });
});

describe("memory bands as the governor uses them (KIN-409 review)", () => {
  it("puts percent and bytes rules and the recovery margin in percent of the machine", () => {
    expect(memoryBands(defaultPolicy(), 16 * GiB)).toEqual({ kind: "percent", critical: expect.closeTo(5, 6), suspend: expect.closeTo(20, 6), resume: expect.closeTo(30, 6) });
    // On a small machine the absolute minimums and the margin win: 1 GiB of 2 suspends, resume at 1.25 GiB.
    expect(memoryBands(defaultPolicy(), 2 * GiB)).toEqual({ kind: "percent", critical: expect.closeTo(12.5, 6), suspend: expect.closeTo(50, 6), resume: expect.closeTo(62.5, 6) });
  });

  it("draws a bytes-only rule and is off only when no memory rule is set", () => {
    const bytesOnly = withPolicy((x) => {
      x.suspend.memoryAvailableBelowPercent = 0;
      x.critical.memoryAvailableBelowPercent = 0;
      x.recovery.memoryAvailableAbovePercent = 0;
    });
    expect(memoryBands(bytesOnly, 16 * GiB)).toEqual({ kind: "percent", critical: expect.closeTo((256 / 16384) * 100, 6), suspend: expect.closeTo(6.25, 6), resume: expect.closeTo((1.25 / 16) * 100, 6) });
    expect(memoryBands(bytesOnly)).toEqual({ kind: "bytes", critical: 256 * MiB, suspend: GiB, resume: GiB + 256 * MiB });
    const off = withPolicy((x) => {
      x.suspend.memoryAvailableBelowPercent = 0;
      x.suspend.minAvailableMemoryBytes = 0;
      x.critical.memoryAvailableBelowPercent = 0;
      x.critical.minAvailableMemoryBytes = 0;
    });
    expect(memoryBands(off, 16 * GiB)).toEqual({ kind: "off" });
    const criticalOnly = withPolicy((x) => {
      x.suspend.memoryAvailableBelowPercent = 0;
      x.suspend.minAvailableMemoryBytes = 0;
    });
    expect(memoryBands(criticalOnly, 16 * GiB).kind).toBe("percent");
  });
});

