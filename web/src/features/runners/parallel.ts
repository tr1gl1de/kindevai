/**
 * The Owner's parallel-step limit of a runner as the slider offers it (KIN-116: 1..domain.ParallelCeiling(), default 6, KIN-537; clearing is
 * null, not 0). Pinned against the Go code by parallel.contract.test.ts (KIN-408): change them together.
 */
export const PARALLEL_RANGE = { min: 1, max: 6, step: 1 } as const;

/** One-click values under the slider. */
export const PARALLEL_PRESETS: readonly number[] = [1, 2, 3, 4, 6];

/** The slider's range for a runner: the platform's ceiling the API reports (KIN-537), else the default range. */
export const parallelRange = (ceiling?: number) => ({ ...PARALLEL_RANGE, max: ceiling && ceiling > 0 ? ceiling : PARALLEL_RANGE.max });
