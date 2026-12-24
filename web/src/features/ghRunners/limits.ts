import { numberFormat } from "../../ui/intl";

// KIN-409: the server's limits behind every slider of the server policy page, the runner settings and the deploy form.
// They mirror protocol.ResourcePolicy.Validate, protocol.WorkloadRunner.Validate and app.SetPolicy / app.Deploy;
// limits.contract.test.ts compares them with the Go golden file internal/ghrunners/app/testdata/limits.golden.json, so
// a change on one side fails the tests until the other follows.

export const GIB = 2 ** 30;

/** The ranges the server accepts, in its units (percent, seconds, bytes, millicores). */
export const LIMITS = {
  policy: {
    percentMin: 0,
    percentMax: 100,
    secondsMin: 0,
    secondsMax: 86_400,
    checkIntervalMinWhenEnabled: 1,
    bytesMin: 0,
    bytesMax: 2 ** 50,
    budgetCpuMillisMax: 1024 * 1000,
    budgetMemoryBytesMinWhenSet: 512 * 2 ** 20,
    budgetMemoryBytesMax: 2 ** 50,
  },
  runner: {
    cpuMillisMin: 1,
    cpuMillisMax: 1024 * 1000,
    memoryBytesMin: 512 * 2 ** 20,
    memoryBytesMax: 2 ** 50,
    swapBytesMin: 0,
    swapBytesMax: 2 ** 50,
    priorityMin: 0,
    priorityMax: 100,
    drainTimeoutSecMin: 60,
    drainTimeoutSecMax: 86_400,
    deployCountMin: 1,
    deployCountMax: 16,
    defaultCpuMillis: 2000,
    defaultMemoryBytes: 4 * GIB,
    defaultPriority: 50,
  },
} as const;

/** A slider's scale in the unit it shows (cores, GiB, %, s, min). */
export interface Scale {
  min: number;
  max: number;
  step: number;
}

/** Steps of the shown units: a quarter of a CPU or a GiB (512 MiB, the smallest runner, is two of them). */
export const CORE_STEP = 0.25;
export const GIB_STEP = 0.25;

/**
 * Where a size or CPU scale ends. The server's own maximum (1 PiB, 1024 CPUs) is no scale to drag on, so it ends at what
 * the machine has (or `fallback` while that is unknown), never below a value already set or the default (moving the
 * thumb must not cut it) and never above the server's maximum. The end lies on a step counted from `min`.
 */
export function scaleEnd(min: number, step: number, hardMax: number, practical: number, ...values: number[]): number {
  const want = Math.max(practical, ...values.filter((v) => Number.isFinite(v)));
  const steps = Math.ceil((want - min) / step - 1e-9);
  const end = Number((min + Math.max(1, steps) * step).toFixed(10));
  const cap = Number((min + Math.floor((hardMax - min) / step + 1e-9) * step).toFixed(10));
  return Math.min(end, cap);
}

/** Scale ends while the machine's size is unknown. */
export const FALLBACK = { cores: 64, memoryGib: 256, diskGib: 1024 } as const;

/** Bytes in GiB; millicores in CPUs (for a slider), and back. */
export const toGib = (bytes: number) => bytes / GIB;
export const fromGib = (gib: number) => Math.round(gib * GIB);
export const toCores = (millis: number) => millis / 1000;
export const fromCores = (cores: number) => Math.round(cores * 1000);

/** Bytes as GiB with its (translated) unit: every size beside a GiB slider reads in the same unit. */
export function formatGib(bytes: number, lng: string, unit: string): string {
  // A tiny non-zero size must not read as "0 GiB" (that looks like disabled).
  if (bytes > 0 && bytes / GIB < 0.005) return `<${numberFormat(lng, { maximumFractionDigits: 2 }).format(0.01)} ${unit}`;
  return `${numberFormat(lng, { maximumFractionDigits: 2 }).format(bytes / GIB)} ${unit}`;
}

/** The first figure that is a positive number: a machine that reports 0 bytes or threads does not know them. */
export function firstPositive(...values: (number | null | undefined)[]): number | undefined {
  return values.find((v): v is number => typeof v === "number" && Number.isFinite(v) && v > 0);
}

/**
 * The CPU scale of one runner: quarters of a CPU from 0.25. A stored limit below that (the server takes 1 millicore
 * up) starts the scale itself, with a step fine enough to stay on it, so it is shown and kept, never raised unseen.
 */
export function runnerCpuScale(storedMillis: number, practicalCores: number, ...keepCores: number[]): Scale {
  const stored = Number.isFinite(storedMillis) && storedMillis >= LIMITS.runner.cpuMillisMin ? storedMillis : LIMITS.runner.defaultCpuMillis;
  const low = stored < CORE_STEP * 1000;
  const min = low ? stored / 1000 : CORE_STEP;
  const step = !low ? CORE_STEP : stored % 10 === 0 ? 0.01 : 0.001;
  return { min, max: scaleEnd(min, step, LIMITS.runner.cpuMillisMax / 1000, practicalCores, toCores(stored), ...keepCores), step };
}

/**
 * A memory budget is none (0) or at least one runner (0.5 GiB, the server's minimum): the stop between them is skipped
 * in the direction of the move, and a typed value there goes to the nearer of the two.
 */
export function budgetMemoryStop(gib: number, current: number): number {
  const least = LIMITS.policy.budgetMemoryBytesMinWhenSet / GIB;
  if (gib <= 0 || gib >= least) return gib;
  if (Math.abs(gib - current) <= GIB_STEP) return gib > current ? least : 0;
  return gib >= least / 2 ? least : 0;
}
