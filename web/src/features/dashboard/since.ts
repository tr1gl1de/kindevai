import { useEffect, useState } from "react";
import { VISIT_PREFIX } from "./visitStore";

/**
 * KIN-584: when the person was last here, kept in this browser and per person, so one device never uses up another's
 * news. A visit goes on until 30 minutes pass without activity on the Overview.
 */
export interface Visit {
  /** The server's moment this visit's summary starts from; absent on a first visit. */
  since?: string;
  /** The server's moment this visit first showed its summary: the next visit starts from it. */
  look?: string;
  /** The last activity, by this device's clock. */
  at: number;
}

export const VISIT_GAP_MS = 30 * 60_000;

/**
 * The visit as of activity at `now`. A visit that never showed its summary (it failed to load, the tab stayed in the
 * background) does not move the start: nothing goes away unread.
 */
export function arrive(v: Visit | undefined, now: number): Visit {
  if (v && now - v.at <= VISIT_GAP_MS) return { ...v, at: now };
  const since = v?.look ?? v?.since;
  return since ? { since, at: now } : { at: now };
}

/** The summary of the visit was on screen, with the server's time of what it showed. */
export const looked = (v: Visit, serverNow: string): Visit => (v.look ? v : { ...v, look: serverNow });

// Storage can be closed to a page (a private window): then every visit is a first one and there is no summary.
export function readVisit(userId: string): Visit | undefined {
  try {
    const v = JSON.parse(localStorage.getItem(VISIT_PREFIX + userId) ?? "null") as Visit | null;
    return typeof v?.at === "number" ? v : undefined;
  } catch {
    return undefined;
  }
}

export function writeVisit(userId: string, v: Visit): void {
  try {
    localStorage.setItem(VISIT_PREFIX + userId, JSON.stringify(v));
  } catch {
    // nothing is kept: see readVisit
  }
}

/** What counts as the person being here: an input, or coming back to the tab. Polling and an idle tab do not. */
const ACTIVITY = ["pointerdown", "keydown", "wheel", "touchstart", "focus", "visibilitychange"] as const;
const WRITE_EVERY_MS = 5000;

/** The person's visit, moved on by their activity; undefined until the tab has been seen. */
export function useVisit(userId: string | undefined): Visit | undefined {
  const [visit, setVisit] = useState<Visit>();
  useEffect(() => {
    if (!userId) return;
    const here = () => {
      if (document.visibilityState === "hidden") return;
      const now = Date.now();
      const before = readVisit(userId); // another tab may have moved it
      const next = arrive(before, now);
      if (!before || now - before.at >= WRITE_EVERY_MS) writeVisit(userId, next);
      setVisit((v) => (v && v.since === next.since ? v : next));
    };
    here();
    for (const e of ACTIVITY) window.addEventListener(e, here, { capture: true, passive: true });
    return () => {
      for (const e of ACTIVITY) window.removeEventListener(e, here, { capture: true });
    };
  }, [userId]);
  return visit;
}
