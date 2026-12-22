import type { DockerMode, GHDeployRequest, GHRunner, NodeBudget } from "../../api/types";
import { CORE_STEP, GIB, GIB_STEP, LIMITS } from "./limits";

// KIN-220: the deploy form's rules (KIN-A-30 §14.4), mirroring the server's checks (KIN-214 app.Deploy,
// protocol.WorkloadRunner.Validate; the ranges in limits.ts). Memory and swap are in GiB, like the sliders (KIN-409).

export const MAX_COUNT = LIMITS.runner.deployCountMax; // a server runs at most 16 runners
/** The drain timeout a new runner gets, in minutes (the form's default). */
export const DEFAULT_DRAIN_MINUTES = 60;
const MAX_CPU_MILLIS = LIMITS.runner.cpuMillisMax;
export const MIN_MEMORY_BYTES = LIMITS.runner.memoryBytesMin;
const MAX_RESOURCE_BYTES = LIMITS.runner.memoryBytesMax;
const MAX_LABELS = 10;
const MAX_LABEL_LEN = 48;
const LABEL = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
export const DEFAULT_LABELS = ["self-hosted", "kindevai"];

/** The form's state; text fields keep what the Owner typed. */
export interface DeployForm {
  nodeId: string;
  repositoryId: number | null;
  count: string;
  cpu: string;
  memory: string;
  labels: string;
  /** Advanced (§14.4: kept off the main path, KIN-588). */
  dockerMode: DockerMode;
  trusted: boolean;
  swap: string;
  priority: string;
  drainMinutes: string;
}

export const initialDeploy = (): DeployForm => ({
  nodeId: "",
  repositoryId: null,
  count: "1",
  cpu: "2",
  memory: "4",
  labels: DEFAULT_LABELS.join(", "),
  dockerMode: "dind",
  trusted: false,
  swap: "0",
  priority: String(LIMITS.runner.defaultPriority),
  drainMinutes: String(DEFAULT_DRAIN_MINUTES),
});

const num = (s: string) => {
  const t = s.trim().replace(",", ".");
  return /^\d+(?:\.\d+)?$/.test(t) ? Number(t) : NaN;
};

/** CPUs, fractional ("1.5", "0,25") → millicores; null when not a valid limit. */
export function parseCores(s: string): number | null {
  const v = Math.round(num(s) * 1000);
  return Number.isFinite(v) && v >= 1 && v <= MAX_CPU_MILLIS ? v : null;
}

/** GiB → bytes, at least the runner minimum (512 MiB); null otherwise. */
export function parseGiB(s: string): number | null {
  const v = Math.round(num(s) * GIB);
  return Number.isFinite(v) && v >= MIN_MEMORY_BYTES && v <= MAX_RESOURCE_BYTES ? v : null;
}

/** GiB → bytes, 0 allowed (swap). */
function parseGiBOrZero(s: string): number | null {
  const v = Math.round(num(s) * GIB);
  return Number.isFinite(v) && v >= 0 && v <= MAX_RESOURCE_BYTES ? v : null;
}

const int = (s: string, min: number, max: number): number | null => {
  const t = s.trim();
  if (!/^\d+$/.test(t)) return null;
  const v = Number(t);
  return v >= min && v <= max ? v : null;
};

const drainMinutes = (f: DeployForm) => int(f.drainMinutes, LIMITS.runner.drainTimeoutSecMin / 60, LIMITS.runner.drainTimeoutSecMax / 60);

export type LabelError = "empty" | "invalid" | "duplicate" | "tooMany";

/** Labels separated by commas or spaces; GitHub matches them case-insensitively. */
export function parseLabels(s: string): { labels: string[]; error?: LabelError } {
  const labels = s.split(/[\s,]+/).filter(Boolean);
  if (labels.length === 0) return { labels, error: "empty" };
  if (labels.length > MAX_LABELS) return { labels, error: "tooMany" };
  if (labels.some((l) => l.length > MAX_LABEL_LEN || !LABEL.test(l))) return { labels, error: "invalid" };
  if (new Set(labels.map((l) => l.toLowerCase())).size !== labels.length) return { labels, error: "duplicate" };
  return { labels };
}

export type DeployField = "server" | "repository" | "count" | "cpu" | "memory" | "labels" | "swap" | "priority" | "drain" | "trusted" | "mode";

export type DeployIssue = "required" | "range" | "invalid" | LabelError;

/** The form's errors by field (an i18n code each); empty when it can be sent. */
export function deployIssues(f: DeployForm): Partial<Record<DeployField, DeployIssue>> {
  const out: Partial<Record<DeployField, DeployIssue>> = {};
  if (!f.nodeId) out.server = "required";
  if (f.repositoryId === null) out.repository = "required";
  if (int(f.count, 1, MAX_COUNT) === null) out.count = "range";
  if (parseCores(f.cpu) === null) out.cpu = "invalid";
  if (parseGiB(f.memory) === null) out.memory = "invalid";
  const l = parseLabels(f.labels);
  if (l.error) out.labels = l.error;
  if (parseGiBOrZero(f.swap) === null) out.swap = "invalid";
  if (int(f.priority, LIMITS.runner.priorityMin, LIMITS.runner.priorityMax) === null) out.priority = "range";
  if (drainMinutes(f) === null) out.drain = "range";
  if (f.dockerMode === "host-socket" && !f.trusted) out.trusted = "required";
  return out;
}

/** The request for a valid form (call deployIssues first). */
export function toDeployRequest(f: DeployForm, confirm: { oversubscription?: boolean; criticalApps?: boolean } = {}): GHDeployRequest {
  return {
    nodeIds: [f.nodeId],
    count: int(f.count, 1, MAX_COUNT) ?? 1,
    repositoryId: f.repositoryId ?? 0,
    labels: parseLabels(f.labels).labels,
    dockerMode: f.dockerMode,
    trustedHostSocket: f.dockerMode === "host-socket" && f.trusted,
    cpuMillis: parseCores(f.cpu) ?? 0,
    memoryBytes: parseGiB(f.memory) ?? 0,
    swapBytes: parseGiBOrZero(f.swap) ?? 0,
    priority: int(f.priority, 0, 100) ?? 50,
    drainTimeoutSec: (drainMinutes(f) ?? DEFAULT_DRAIN_MINUTES) * 60,
    confirmOversubscription: !!confirm.oversubscription,
    confirmCriticalApps: !!confirm.criticalApps,
  };
}

export interface PlanFit {
  /** What the new runners are given in total. */
  cpuMillis: number;
  memoryBytes: number;
  /** The CI capacity left after them (negative: oversubscribed); null where the server has no limit. */
  cpuLeft: number | null;
  memoryLeft: number | null;
  over: boolean;
  /** Whether the server has a CI capacity at all (budget or hardware). */
  limited: boolean;
}

/** The plan against the server's CI capacity (0 = no limit on that resource), as the server checks it (409 oversubscribed). */
export function planFit(b: NodeBudget, count: number, cpuMillis: number, memoryBytes: number): PlanFit {
  const cpu = count * cpuMillis;
  const mem = count * memoryBytes;
  const cpuLeft = b.capacity.cpuMillis > 0 ? b.capacity.cpuMillis - b.allocated.cpuMillis - cpu : null;
  const memoryLeft = b.capacity.memoryBytes > 0 ? b.capacity.memoryBytes - b.allocated.memoryBytes - mem : null;
  return {
    cpuMillis: cpu,
    memoryBytes: mem,
    cpuLeft,
    memoryLeft,
    over: (cpuLeft ?? 0) < 0 || (memoryLeft ?? 0) < 0,
    limited: cpuLeft !== null || memoryLeft !== null,
  };
}

/** One resource of which the plan takes more than is free, and what would make it fit (KIN-588). */
export interface Shortfall {
  resource: "cpu" | "memory";
  /** How much more than is free: millicores or bytes. */
  over: number;
  /** The most runners of this size that fit; 0: not even one. */
  maxCount: number;
  /** The biggest size each of these runners could have; null: below what the server takes. */
  maxEach: number | null;
}

/** What to reduce, per resource that is short; a resource without a limit is never short. */
export function shortfall(b: NodeBudget, count: number, cpuMillis: number, memoryBytes: number): Shortfall[] {
  const one = (resource: Shortfall["resource"], capacity: number, allocated: number, each: number, step: number, least: number) => {
    const free = Math.max(0, capacity - allocated);
    if (capacity <= 0 || count * each <= capacity - allocated) return [];
    const max = Math.floor(free / count / step) * step;
    return [{ resource, over: count * each - (capacity - allocated), maxCount: Math.floor(free / each), maxEach: max >= least ? max : null }];
  };
  return [
    ...one("cpu", b.capacity.cpuMillis, b.allocated.cpuMillis, cpuMillis, CORE_STEP * 1000, CORE_STEP * 1000),
    ...one("memory", b.capacity.memoryBytes, b.allocated.memoryBytes, memoryBytes, GIB_STEP * GIB, MIN_MEMORY_BYTES),
  ];
}

/** The runners of this machine and repository that `before` did not have: what a request with a lost answer created. */
export function newRunnerIds(before: readonly string[], after: readonly GHRunner[], nodeId: string, repositoryId: number): string[] {
  const known = new Set(before);
  return after.filter((r) => r.nodeId === nodeId && r.repositoryId === repositoryId && !known.has(r.id)).map((r) => r.id);
}
