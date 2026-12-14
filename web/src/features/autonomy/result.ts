import type { AutonomySwitches } from "../../api/types";

/** Keys under `autonomy.` of the sentences that say what a setting amounts to, the main one first. */
export function resultKeys(s: AutonomySwitches) {
  const main = s.start ? (s.merge ? (s.releasePr ? "result_main" : "result_dev") : "result_start") : s.merge ? "result_merge" : "result_ask";
  return [
    main,
    ...(s.start && s.merge ? [] : ["resultLowRisk" as const]),
    ...(s.releasePr && main !== "result_main" ? ["resultReleasePr" as const] : []),
    ...(s.mergeWithoutCi ? ["resultWithoutCi" as const] : []),
  ] as const;
}

/** A switch that is on in b and off in a. */
export const loosens = (a: AutonomySwitches, b: AutonomySwitches) =>
  (b.start && !a.start) || (b.merge && !a.merge) || (b.mergeWithoutCi && !a.mergeWithoutCi) || (b.releasePr && !a.releasePr);

/** A setting's switches alone, as the API takes them back. */
export const pick = ({ start, merge, mergeWithoutCi, releasePr }: AutonomySwitches): AutonomySwitches => ({ start, merge, mergeWithoutCi, releasePr });
