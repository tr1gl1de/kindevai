import type { GHRunner, GHRunnerActual, GHRunnerOp } from "../../api/types";
import { numberFormat } from "../../ui/intl";

/** KIN-219: the actual states that take jobs or finish one (the "online" tile of KIN-A-30 §14.1). */
export const ONLINE_STATES: readonly GHRunnerActual[] = ["idle", "busy", "draining"];

/** Every actual state, in the order the state filter lists them. */
export const ACTUAL_STATES: readonly GHRunnerActual[] = [
  "idle", "busy", "draining", "starting", "provisioning", "updating", "stopping",
  "suspended", "disabled", "offline", "failed", "pending",
];

/** States whose capacity is not available to GitHub, grouped by reason on the dashboard. */
const UNAVAILABLE = ["suspended", "disabled", "offline", "failed"] as const;
const unavailable = (s: GHRunnerActual): s is (typeof UNAVAILABLE)[number] => (UNAVAILABLE as readonly string[]).includes(s);

/** Reasons the UI explains (KIN-A-31 §3.8); any other code is shown as "Other". */
export const REASONS = [
  "cpu_pressure", "memory_pressure", "disk_pressure", "io_pressure", "network_pressure", "schedule", "manual",
  "host_shutdown", "unknown_metrics", "registration_lost", "connectivity", "image_pull_failed", "repo_unavailable",
  "public_repository", "job_force_terminated",
] as const;
export type Reason = (typeof REASONS)[number];

/** The reason's i18n key part: a known code, or "other". */
export const reasonCode = (reason: string | undefined): Reason | "other" | null =>
  !reason ? null : (REASONS as readonly string[]).includes(reason) ? (reason as Reason) : "other";

/** A reason code, or the state of a runner that is unavailable without one. */
export type UnavailableKey = Reason | "other" | `state_${"suspended" | "disabled" | "offline" | "failed"}`;

export interface Summary {
  total: number;
  online: number;
  idle: number;
  busy: number;
  offline: number;
  suspended: number;
  failed: number;
  /** Sum of the runners' limits. */
  cpuMillis: number;
  memoryBytes: number;
  /** Why capacity is unavailable: a reason code (or state_<actual> without one) and its runner count, most first. */
  unavailable: { key: UnavailableKey; count: number }[];
}

/** The dashboard's figures (KIN-A-30 §14.1), computed from the runner list (≤16 runners a server). */
export function summarize(rs: GHRunner[]): Summary {
  const count = (s: GHRunnerActual) => rs.filter((r) => r.actual === s).length;
  const reasons = new Map<UnavailableKey, number>();
  for (const r of rs) {
    const actual = r.actual;
    if (!unavailable(actual)) continue;
    const key: UnavailableKey = reasonCode(r.reason) ?? `state_${actual}`;
    reasons.set(key, (reasons.get(key) ?? 0) + 1);
  }
  return {
    total: rs.length,
    online: rs.filter((r) => ONLINE_STATES.includes(r.actual)).length,
    idle: count("idle"),
    busy: count("busy"),
    offline: count("offline"),
    suspended: count("suspended"),
    failed: count("failed"),
    cpuMillis: rs.reduce((a, r) => a + r.resources.cpuMillis, 0),
    memoryBytes: rs.reduce((a, r) => a + r.resources.memoryBytes, 0),
    // Stable sort: equal counts keep the order they were first seen in.
    unavailable: [...reasons].map(([key, n]) => ({ key, count: n })).sort((a, b) => b.count - a.count),
  };
}

export interface Filters {
  node: string;
  repo: string;
  state: string;
}

export function filterRunners(rs: GHRunner[], f: Filters): GHRunner[] {
  return rs.filter((r) => (!f.node || r.nodeId === f.node) && (!f.repo || r.repository === f.repo) && (!f.state || r.actual === f.state));
}

/** States in which the runner's container runs (a stop has something to stop). */
export const RUNNING: readonly GHRunnerActual[] = ["provisioning", "starting", "idle", "busy", "draining", "updating"];

/**
 * Whether the Owner may ask for op now. The server has the last word (409 invalid_state / operation_in_progress);
 * this only keeps buttons that cannot work disabled: nothing while an operation runs, only Remove once removed.
 */
export function canRun(r: GHRunner, op: GHRunnerOp): boolean {
  if (r.operation) return false;
  if (r.desired === "removed") return op === "remove";
  const running = RUNNING.includes(r.actual);
  switch (op) {
    case "start":
      return !r.repositoryGone && (r.manualOff || r.desired !== "enabled" || !running);
    case "stop":
    case "drain":
    case "force-stop":
      return !r.manualOff && running;
    default:
      return true;
  }
}

/** CPU in cores from millicores: "2", "0.5". */
export const cores = (millis: number, lng: string) => numberFormat(lng, { maximumFractionDigits: 2 }).format(millis / 1000);
