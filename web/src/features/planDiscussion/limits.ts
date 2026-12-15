/**
 * The plan discussion limits' ranges (KIN-43 DiscussionLimits.Validate) and defaults (DefaultDiscussionLimits), as the
 * sliders offer them. Pinned against the Go code by limits.contract.test.ts (KIN-408): change them together.
 */
export type LimitKey = "maxMessageChars" | "maxMessagesPerPlan" | "maxMessagesPerHour" | "answerTimeoutMin";

export const LIMIT_KEYS: readonly LimitKey[] = ["maxMessageChars", "maxMessagesPerPlan", "maxMessagesPerHour", "answerTimeoutMin"];

export const LIMIT_RANGES: Record<LimitKey, { min: number; max: number; step: number; default: number }> = {
  maxMessageChars: { min: 1, max: 8000, step: 1, default: 4000 },
  maxMessagesPerPlan: { min: 1, max: 1000, step: 1, default: 20 },
  maxMessagesPerHour: { min: 1, max: 1000, step: 1, default: 30 },
  answerTimeoutMin: { min: 1, max: 60, step: 1, default: 10 },
};
