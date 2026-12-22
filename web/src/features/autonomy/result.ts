import type { TFunction } from "i18next";
import type { AutonomySetting, AutonomySwitches } from "../../api/types";

/**
 * Keys under `autonomy.` of the sentences that say what a setting amounts to, the main one first. The agent always starts
 * on its own (the backend asks only for "ask me"), so what differs is who merges (KIN-514, KIN-570).
 */
export function resultKeys(s: AutonomySwitches) {
  const main = !s.merge ? "result_review" : s.releasePr ? "result_main" : "result_dev";
  return [
    main,
    ...(s.releasePr && main !== "result_main" ? ["resultReleasePr" as const] : []),
    ...(s.requireCi ? ["resultRequireCi" as const] : []),
    ...(s.bypassPermissions ? ["resultBypass" as const] : []),
    ...(s.autoDecide ? ["resultAutoDecide" as const] : []),
  ] as const;
}

/**
 * A switch that is on in b and off in a (the CLI permission bypass, KIN-479, and taking the agent's recommendation,
 * KIN-482, too), or CI that a requires and b does not (KIN-436).
 */
export const loosens = (a: AutonomySwitches, b: AutonomySwitches) =>
  (b.start && !a.start) || (b.merge && !a.merge) || (a.requireCi && !b.requireCi) || (b.releasePr && !a.releasePr) ||
  (!!b.bypassPermissions && !a.bypassPermissions) || (!!b.autoDecide && !a.autoDecide);

/** A setting's switches alone, as the API takes them back. */
export const pick = ({ start, merge, requireCi, releasePr, bypassPermissions, autoDecide }: AutonomySwitches): AutonomySwitches =>
  ({ start, merge, requireCi, releasePr, bypassPermissions: !!bypassPermissions, autoDecide: !!autoDecide });

/**
 * The level in plain words (KIN-511). A stored combination that is neither level (the legacy "dev": start and merge
 * without a release PR) keeps its own name until the next save turns it into a level.
 */
export function levelLabel(t: TFunction, s: AutonomySetting): string {
  if (s.level !== "custom") return t(`autonomy.level_${s.level}`);
  return t(s.start && s.merge && !s.releasePr ? "autonomy.level_fullNoRelease" : "autonomy.level_custom");
}
