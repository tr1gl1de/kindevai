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

/** The paths typed one per line; the server trims and sorts them too. */
export const pathLines = (text: string) => text.split("\n").map((l) => l.trim()).filter((l) => l !== "");

/** The recommended paths a category does not have yet. */
export const missingPaths = (own: string[], recommended: string[]) => recommended.filter((p) => !own.includes(p));

/** Which category, and which of its paths, the server refused: "rules[2].patterns[0]", or "rules[2].patterns" for the list. */
export function wrongPath(field: string | undefined, sent: RiskRule[]): { category: RiskRule["category"]; path?: string } | undefined {
  const m = /^rules\[(\d+)\]\.patterns(?:\[(\d+)\])?$/.exec(field ?? "");
  const rule = m ? sent[Number(m[1])] : undefined;
  return rule && { category: rule.category, path: m?.[2] === undefined ? undefined : rule.patterns[Number(m[2])] };
}

/** The rule's paths the server marked, by their text: a mark goes with its line (KIN-593). */
export const suspects = (rule: RiskRule, marked: RiskRule["suspect"] = rule.suspect) => (marked ?? []).filter((s) => rule.patterns.includes(s.pattern));

/** Whether no path of the rule surely works, so that a category that is switched on may not wait. */
export const mayNotWait = (rule: RiskRule, marked?: RiskRule["suspect"]) =>
  matches(rule) && suspects(rule, marked).length === new Set(rule.patterns).size;

/** What returning to the default rules does to one category (KIN-597). */
export interface RuleChange {
  category: RiskRule["category"];
  removed: string[];
  added: string[];
  waited: boolean;
  waits: boolean;
  /** Both wait, and only one of the levels asks to confirm the identity for every approval (L3). */
  confirmation?: "stricter" | "looser";
}

const ruleWaits = (rule: RiskRule) => matches(rule) && waits(rule.risk);

/** The categories in which the defaults differ from the project's own rules in something the Owner would notice. */
export function resetChanges(own: RiskRule[], defaults: RiskRule[]): RuleChange[] {
  return own.flatMap((rule) => {
    const next = defaults.find((d) => d.category === rule.category) ?? { category: rule.category, risk: "L0" as const, patterns: [] };
    const c: RuleChange = {
      category: rule.category,
      removed: missingPaths(next.patterns, rule.patterns),
      added: missingPaths(rule.patterns, next.patterns),
      waited: ruleWaits(rule),
      waits: ruleWaits(next),
    };
    if (c.waited && c.waits && (rule.risk === "L3") !== (next.risk === "L3")) c.confirmation = next.risk === "L3" ? "stricter" : "looser";
    return c.removed.length || c.added.length || c.waited !== c.waits || c.confirmation ? [c] : [];
  });
}

/** Whether something that waits for the Owner now may stop waiting. */
export const mayStopWaiting = (changes: RuleChange[]) => changes.some((c) => c.waited && (!c.waits || c.removed.length > 0));
