import type { RiskLevel, RiskRule } from "../../api/types";

/** Whether a merge of a change the category matches waits for the Owner: the gate asks at L2 and L3 only (KIN-570). */
export const waits = (risk: RiskLevel) => risk === "L2" || risk === "L3";

/**
 * The level a category's switch stands for. A switch left as the stored level reads keeps that level, so saving never
 * changes what the Owner did not; turned on it is L2 (security L3), turned off L0.
 */
export function nextRisk(stored: RiskLevel, category: RiskRule["category"], on: boolean): RiskLevel {
  if (on === waits(stored)) return stored;
  if (!on) return "L0";
  return category === "security" ? "L3" : "L2";
}

/** A rule without paths matches nothing (the evaluator skips it), so no level stored with it makes a merge wait. */
export const matches = (rule: RiskRule) => rule.patterns.length > 0;
