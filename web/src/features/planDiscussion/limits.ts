/**
 * The plan discussion limits' ranges (KIN-43 DiscussionLimits.Validate) and defaults (DefaultDiscussionLimits), as the
 * sliders offer them, with the task chat's per-answer cap and queue timeout (KIN-417/419, sliders KIN-421). Pinned
 * against the Go code by limits.contract.test.ts (KIN-408): change them together.
 */
export type PlanLimitKey = "maxMessageChars" | "maxMessagesPerPlan" | "maxMessagesPerHour" | "answerTimeoutMin";
export type ChatLimitKey = "chatAnswerTimeoutMin" | "chatAnswerKTokens" | "chatQueueTimeoutMin";
export type LimitKey = PlanLimitKey | ChatLimitKey;

export const PLAN_LIMIT_KEYS: readonly PlanLimitKey[] = ["maxMessageChars", "maxMessagesPerPlan", "maxMessagesPerHour", "answerTimeoutMin"];
export const CHAT_LIMIT_KEYS: readonly ChatLimitKey[] = ["chatAnswerTimeoutMin", "chatAnswerKTokens", "chatQueueTimeoutMin"];
export const LIMIT_KEYS: readonly LimitKey[] = [...PLAN_LIMIT_KEYS, ...CHAT_LIMIT_KEYS];

export const LIMIT_RANGES: Record<LimitKey, { min: number; max: number; step: number; default: number }> = {
  maxMessageChars: { min: 1, max: 8000, step: 1, default: 4000 },
  maxMessagesPerPlan: { min: 1, max: 1000, step: 1, default: 20 },
  maxMessagesPerHour: { min: 1, max: 1000, step: 1, default: 30 },
  answerTimeoutMin: { min: 1, max: 60, step: 1, default: 10 },
  chatAnswerTimeoutMin: { min: 1, max: 60, step: 1, default: 5 },
  chatAnswerKTokens: { min: 1, max: 5000, step: 1, default: 200 },
  chatQueueTimeoutMin: { min: 5, max: 10080, step: 1, default: 60 },
};
