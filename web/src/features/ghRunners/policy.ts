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
const MAX_MEMORY_MARGIN = 512 * 2 ** 20;
const MAX_DISK_MARGIN = 2 * 2 ** 30;
const PSI_RECOVERY_FACTOR = 0.5;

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
  | "enabled"
  | "autoResume"
  | "forceStop"
  | "disk";

export type PolicyIssueCode =
  | "budgetRange" | "checkInterval" | "percentRange" | "secondsRange" | "criticalAboveSuspend" | "recoveryMemoryBelowSuspend"
  | "bytesRange" | "recoveryMemoryNotAbove" | "recoveryCpuAboveSuspend" | "recoveryCpuNotBelow" | "criticalBytesAboveSuspend" | "disabled"
  | "noAutoResume" | "forceStop";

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
  if (!p.enabled) warn("disabled", "enabled");
  else if (!p.autoResume) warn("noAutoResume", "autoResume");
  if (p.enabled && c.forceStop) warn("forceStop", "forceStop");
  return [...out.filter((i) => i.level === "error"), ...out.filter((i) => i.level === "warning")];
}

/** Whether saving must wait: the server would refuse the policy. */
export const blocking = (issues: PolicyIssue[]) => issues.some((i) => i.level === "error");

export interface RecoveryMargins {
  /** With the server's memory size: available memory below suspendBytes suspends, above recoveryBytes resumes. */
  memory: { suspendBytes: number; recoveryBytes: number; raised: boolean } | null;
  /** CPU use below which the server has recovered (the suspend threshold when recovery is off); 0: not checked. */
  cpu: number;
  /** Free disk space needed before a start; 0: not checked. */
  diskBytes: number;
  /** Pressure stall averages must fall below these (half the suspend threshold); 0: not checked. */
  psiMemory: number;
  psiIo: number;
}

const percentOf = (total: number, p: number) => (p <= 0 || total <= 0 ? 0 : Math.floor((total * p) / 100));

/** The thresholds the governor really uses to bring runners back, hysteresis included (KIN-215). */
export function recoveryMargins(p: ResourcePolicy, memoryTotalBytes?: number): RecoveryMargins {
  let memory: RecoveryMargins["memory"] = null;
  if (memoryTotalBytes && memoryTotalBytes > 0) {
    const suspendBytes = Math.max(percentOf(memoryTotalBytes, p.suspend.memoryAvailableBelowPercent), p.suspend.minAvailableMemoryBytes);
    const floor = suspendBytes > 0 ? suspendBytes + Math.min(Math.floor(suspendBytes / 4), MAX_MEMORY_MARGIN) : 0;
    const byPercent = percentOf(memoryTotalBytes, p.recovery.memoryAvailableAbovePercent);
    memory = { suspendBytes, recoveryBytes: Math.max(byPercent, floor), raised: floor > byPercent };
  }
  const disk = p.disk.minFreeBytes;
  return {
    memory,
    cpu: p.recovery.cpuBelowPercent > 0 ? p.recovery.cpuBelowPercent : p.suspend.cpuAbovePercent,
    diskBytes: disk > 0 ? disk + Math.min(Math.floor(disk / 4), MAX_DISK_MARGIN) : 0,
    psiMemory: p.suspend.psiMemorySomeAvg60 * PSI_RECOVERY_FACTOR,
    psiIo: p.suspend.psiIoFullAvg60 * PSI_RECOVERY_FACTOR,
  };
}

export type MemoryBands = { kind: "off" } | { kind: "percent" | "bytes"; critical: number; suspend: number; resume: number };

/**
 * The available-memory edges as the governor uses them (KIN-215): the larger of percent and bytes for critical and
 * suspend, resume at the recovery threshold raised by the built-in margin. In percent of the machine's memory when its
 * size is known; otherwise in bytes, where only the bytes rules and the margin can be said. Off when nothing is set.
 */
export function memoryBands(p: ResourcePolicy, totalMemory?: number): MemoryBands {
  const s = p.suspend;
  const c = p.critical;
  if (s.memoryAvailableBelowPercent <= 0 && s.minAvailableMemoryBytes <= 0 && c.memoryAvailableBelowPercent <= 0 && c.minAvailableMemoryBytes <= 0) return { kind: "off" };
  if (totalMemory && totalMemory > 0) {
    const m = recoveryMargins(p, totalMemory).memory!;
    const of = (b: number) => Math.min(100, (b / totalMemory) * 100);
    const criticalBytes = Math.max(Math.floor((totalMemory * Math.max(0, c.memoryAvailableBelowPercent)) / 100), c.minAvailableMemoryBytes);
    const suspend = of(m.suspendBytes);
    const critical = Math.min(of(criticalBytes), suspend);
    return { kind: "percent", critical, suspend, resume: Math.max(of(m.recoveryBytes), suspend) };
  }
  const suspend = s.minAvailableMemoryBytes;
  const critical = Math.min(c.minAvailableMemoryBytes, suspend);
  if (s.memoryAvailableBelowPercent > 0 || c.memoryAvailableBelowPercent > 0) {
    // Without the machine's size the percent rules cannot be put in bytes: say them in percent.
    const sp = s.memoryAvailableBelowPercent;
    return { kind: "percent", critical: Math.min(c.memoryAvailableBelowPercent, sp), suspend: sp, resume: Math.max(p.recovery.memoryAvailableAbovePercent, sp) };
  }
  return { kind: "bytes", critical, suspend, resume: suspend > 0 ? suspend + Math.min(Math.floor(suspend / 4), MAX_MEMORY_MARGIN) : 0 };
}
