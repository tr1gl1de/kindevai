import type { WaitingItem } from "./waiting";

// KIN-584: the little of "since your last visit" that the first load needs; the rest (since.ts) comes with the summary.

export const VISIT_PREFIX = "kindevai.visit.";

/** Signing out leaves nothing of the visits on the device. */
export function forgetVisits(): void {
  try {
    for (const k of Object.keys(localStorage)) if (k.startsWith(VISIT_PREFIX)) localStorage.removeItem(k);
  } catch {
    // storage is closed to the page: nothing was kept
  }
}

/** A broken connection's time is its latest check, not when it broke: it is never "new". */
export const newSince = (i: WaitingItem, since: string | undefined) =>
  !!since && !!i.since && i.what !== "integration" && Date.parse(i.since) > Date.parse(since);
