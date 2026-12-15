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
    drainTimeoutSecMin: 0,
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
  return `${numberFormat(lng, { maximumFractionDigits: 2 }).format(bytes / GIB)} ${unit}`;
}
