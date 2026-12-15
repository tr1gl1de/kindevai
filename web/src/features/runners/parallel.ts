/**
 * The Owner's parallel-step limit of a runner as the slider offers it (KIN-116: 1..domain.MaxParallelSteps; clearing is
 * null, not 0). Pinned against the Go code by parallel.contract.test.ts (KIN-408): change them together.
 */
export const PARALLEL_RANGE = { min: 1, max: 64, step: 1 } as const;

/** One-click values under the slider. */
export const PARALLEL_PRESETS: readonly number[] = [1, 2, 4, 8, 16];
