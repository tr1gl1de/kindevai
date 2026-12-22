import type { ResourcePolicy } from "../../api/types";
import { LIMITS } from "./limits";

// KIN-220: the rules of the Resource Governor policy editor. They mirror protocol.ResourcePolicy.Validate (errors:
// the server answers 422) and the governor's hysteresis (KIN-215, internal/runner/governor/domain/policy.go).

/** The node policy of KB KIN-A-30 §9.3 (app.DefaultPolicy): what "Reset to defaults" restores. */
export function defaultPolicy(): ResourcePolicy {
  return {
    enabled: true,
    checkIntervalSec: 15,
    cooldownSec: 60,
    autoSuspend: true,
    autoResume: true,
    suspend: { cpuAbovePercent: 85, memoryAvailableBelowPercent: 20, minAvailableMemoryBytes: 2 ** 30, psiMemorySomeAvg60: 20, psiIoFullAvg60: 30, sustainedSec: 120 },
    critical: { memoryAvailableBelowPercent: 5, minAvailableMemoryBytes: 256 * 2 ** 20, forceStop: false },
    recovery: { cpuBelowPercent: 50, memoryAvailableAbovePercent: 30, sustainedSec: 300, startupIntervalSec: 60 },
    disk: { minFreeBytes: 10 * 2 ** 30 },
  };
}

export const MAX_POLICY_SECONDS = LIMITS.policy.secondsMax;
/** protocol.MaxResourceBytes and MaxCPUMillis: the largest sizes and CPU the server accepts. */
export const MAX_RESOURCE_BYTES = LIMITS.policy.bytesMax;
export const MAX_CPU_MILLIS = LIMITS.policy.budgetCpuMillisMax;
/** The editor's fields an issue points at (the form focuses the first one). */
export type PolicyField =
  | "checkInterval"
  | "suspendCpu"
  | "suspendMemory"
  | "suspendMemoryBytes"
  | "criticalMemory"
  | "criticalMemoryBytes"
  | "recoveryCpu"
  | "recoveryMemory"
  | "cooldown"
  | "budgetCpu"
  | "budgetMemory"
  | "disk";

export type PolicyIssueCode =
  | "budgetRange" | "checkInterval" | "percentRange" | "secondsRange" | "criticalAboveSuspend" | "recoveryMemoryBelowSuspend"
  | "bytesRange" | "recoveryMemoryNotAbove" | "recoveryCpuAboveSuspend" | "recoveryCpuNotBelow" | "criticalBytesAboveSuspend";

export interface PolicyIssue {
  /** error: the server refuses it (saving is blocked); warning: allowed, but probably not what is meant. */
  level: "error" | "warning";
  code: PolicyIssueCode;
  field: PolicyField;
}

const pct = (v: number) => v >= 0 && v <= 100;
const secs = (v: number) => Number.isFinite(v) && v >= 0 && v <= MAX_POLICY_SECONDS;

/** Every problem of the policy and budget, errors first, in the order of the form. */
export function policyIssues(p: ResourcePolicy, budget: { cpuMillis: number; memoryBytes: number }): PolicyIssue[] {
  const out: PolicyIssue[] = [];
  const err = (code: PolicyIssueCode, field: PolicyField) => out.push({ level: "error", code, field });
  const warn = (code: PolicyIssueCode, field: PolicyField) => out.push({ level: "warning", code, field });
  const { suspend: s, critical: c, recovery: r } = p;

  const bytesOk = (v: number) => Number.isFinite(v) && v >= 0 && v <= MAX_RESOURCE_BYTES;
  if (!(budget.cpuMillis >= 0 && budget.cpuMillis <= MAX_CPU_MILLIS)) err("budgetRange", "budgetCpu");
  else if (!bytesOk(budget.memoryBytes) || (budget.memoryBytes > 0 && budget.memoryBytes < LIMITS.policy.budgetMemoryBytesMinWhenSet)) err("budgetRange", "budgetMemory");
  const bytes: [number, PolicyField][] = [[s.minAvailableMemoryBytes, "suspendMemoryBytes"], [p.critical.minAvailableMemoryBytes, "criticalMemoryBytes"], [p.disk.minFreeBytes, "disk"]];
  const badBytes = bytes.find(([v]) => !bytesOk(v));
  if (badBytes) err("bytesRange", badBytes[1]);
  if (!secs(p.checkIntervalSec) || (p.enabled && p.checkIntervalSec < 1)) err("checkInterval", "checkInterval");
  const percents: [number, PolicyField][] = [
    [s.cpuAbovePercent, "suspendCpu"], [s.memoryAvailableBelowPercent, "suspendMemory"], [c.memoryAvailableBelowPercent, "criticalMemory"],
    [r.cpuBelowPercent, "recoveryCpu"], [r.memoryAvailableAbovePercent, "recoveryMemory"],
    [s.psiMemorySomeAvg60, "suspendMemory"], [s.psiIoFullAvg60, "suspendMemory"],
  ];
  const badPct = percents.find(([v]) => !pct(v));
  if (badPct) err("percentRange", badPct[1]);
  if (![s.sustainedSec, r.sustainedSec, r.startupIntervalSec, p.cooldownSec].every(secs)) err("secondsRange", "cooldown");

  if (s.memoryAvailableBelowPercent > 0 && c.memoryAvailableBelowPercent > s.memoryAvailableBelowPercent) err("criticalAboveSuspend", "criticalMemory");
  if (s.memoryAvailableBelowPercent > 0 && r.memoryAvailableAbovePercent > 0) {
    if (r.memoryAvailableAbovePercent < s.memoryAvailableBelowPercent) err("recoveryMemoryBelowSuspend", "recoveryMemory");
    else if (r.memoryAvailableAbovePercent === s.memoryAvailableBelowPercent) warn("recoveryMemoryNotAbove", "recoveryMemory");
  }
  if (s.cpuAbovePercent > 0 && r.cpuBelowPercent > 0) {
    if (r.cpuBelowPercent > s.cpuAbovePercent) err("recoveryCpuAboveSuspend", "recoveryCpu");
    else if (r.cpuBelowPercent === s.cpuAbovePercent) warn("recoveryCpuNotBelow", "recoveryCpu");
  }
  if (s.minAvailableMemoryBytes > 0 && c.minAvailableMemoryBytes > s.minAvailableMemoryBytes) warn("criticalBytesAboveSuspend", "criticalMemoryBytes");
  return [...out.filter((i) => i.level === "error"), ...out.filter((i) => i.level === "warning")];
}

/** Whether saving must wait: the server would refuse the policy. */
export const blocking = (issues: PolicyIssue[]) => issues.some((i) => i.level === "error");

/** What the person decides on the page about the governor's policy (KIN-587); everything else stays as stored. */
export interface PolicyChange {
  /** "Pause under load"; undefined: as stored. */
  pause?: boolean;
  /** The force stop can only be switched off here, never on. */
  forceStopOff?: boolean;
  /** Back to the standard values of everything ownSettings lists. */
  standard?: boolean;
}

export const pauses = (p: ResourcePolicy) => p.enabled && p.autoSuspend;

/** Whether any threshold can suspend a runner at all (governor/domain check: a 0 leaves its rule out). */
export function triggers({ suspend: s, critical: c, disk }: ResourcePolicy) {
  return [s.cpuAbovePercent, s.memoryAvailableBelowPercent, s.minAvailableMemoryBytes, s.psiMemorySomeAvg60, s.psiIoFullAvg60,
    c.memoryAvailableBelowPercent, c.minAvailableMemoryBytes, disk.minFreeBytes].some((v) => v > 0);
}

/** The stored policy with the person's changes on it; a value nobody changed is the stored one. */
export function changedPolicy(stored: ResourcePolicy, change: PolicyChange): ResourcePolicy {
  let p = stored;
  if (change.standard) {
    const d = defaultPolicy();
    p = {
      ...p, checkIntervalSec: d.checkIntervalSec, cooldownSec: d.cooldownSec, autoResume: d.autoResume,
      suspend: d.suspend, critical: { ...d.critical, forceStop: p.critical.forceStop }, recovery: d.recovery, disk: d.disk,
    };
  }
  // On: all that suspending needs. Off: only the automatic suspension; the rest keeps protecting as set.
  if (change.pause !== undefined) p = change.pause ? { ...p, enabled: true, autoSuspend: true, autoResume: true } : { ...p, autoSuspend: false };
  // A policy that was off may have no check interval, which the server refuses once it is on.
  if (change.pause && p.checkIntervalSec < 1) p = { ...p, checkIntervalSec: defaultPolicy().checkIntervalSec };
  if (change.forceStopOff) p = { ...p, critical: { ...p.critical, forceStop: false } };
  return p;
}

export type SettingUnit = "percent" | "seconds" | "bytes" | "yesNo";

/** The values the page has no field for: each with how to read it off a policy, in the order it is listed. */
const HIDDEN = [
  ["suspendCpu", "percent", (p: ResourcePolicy) => p.suspend.cpuAbovePercent],
  ["suspendMemory", "percent", (p: ResourcePolicy) => p.suspend.memoryAvailableBelowPercent],
  ["suspendMemoryBytes", "bytes", (p: ResourcePolicy) => p.suspend.minAvailableMemoryBytes],
  ["psiMemory", "percent", (p: ResourcePolicy) => p.suspend.psiMemorySomeAvg60],
  ["psiIo", "percent", (p: ResourcePolicy) => p.suspend.psiIoFullAvg60],
  ["suspendSustained", "seconds", (p: ResourcePolicy) => p.suspend.sustainedSec],
  ["criticalMemory", "percent", (p: ResourcePolicy) => p.critical.memoryAvailableBelowPercent],
  ["criticalMemoryBytes", "bytes", (p: ResourcePolicy) => p.critical.minAvailableMemoryBytes],
  ["recoveryCpu", "percent", (p: ResourcePolicy) => p.recovery.cpuBelowPercent],
  ["recoveryMemory", "percent", (p: ResourcePolicy) => p.recovery.memoryAvailableAbovePercent],
  ["recoverySustained", "seconds", (p: ResourcePolicy) => p.recovery.sustainedSec],
  ["startupInterval", "seconds", (p: ResourcePolicy) => p.recovery.startupIntervalSec],
  ["disk", "bytes", (p: ResourcePolicy) => p.disk.minFreeBytes],
  ["checkInterval", "seconds", (p: ResourcePolicy) => p.checkIntervalSec],
  ["cooldown", "seconds", (p: ResourcePolicy) => p.cooldownSec],
  ["autoResume", "yesNo", (p: ResourcePolicy) => Number(p.autoResume)],
] as const satisfies readonly (readonly [string, SettingUnit, (p: ResourcePolicy) => number])[];

export interface OwnSetting {
  key: (typeof HIDDEN)[number][0];
  unit: SettingUnit;
  value: number;
  standard: number;
}

/** The stored values that differ from the standard ones and have no field on the page. */
export function ownSettings(p: ResourcePolicy): OwnSetting[] {
  const d = defaultPolicy();
  return HIDDEN.flatMap(([key, unit, of]) => (of(p) === of(d) ? [] : [{ key, unit, value: of(p), standard: of(d) }]));
}
