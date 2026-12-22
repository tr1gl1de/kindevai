import { useEffect, useState } from "react";

/**
 * KIN-584: when the person was last here, kept in this browser and per person, so one device never uses up another's
 * news. A visit ends after 30 minutes without activity on the Overview, and lasts four hours at most.
 */
export interface Visit {
  /** The server's moment this visit's summary starts from; absent on a first visit. */
  since?: string;
  /** The server's moment this visit first showed its summary: the next visit starts from it. */
  look?: string;
  /** The last activity and the visit's beginning, by this device's clock. */
  at: number;
  start: number;
}

export const VISIT_GAP_MS = 30 * 60_000;
export const VISIT_MAX_MS = 4 * 60 * 60_000;
const VISIT_PREFIX = "kindevai.visit.";

/**
 * The visit as of activity at `now`. A visit that never showed its summary (it failed to load, the tab stayed in the
 * background) does not move the start: nothing goes away unread.
 */
export function arrive(v: Visit | undefined, now: number): Visit {
  if (v && now - v.at <= VISIT_GAP_MS && now - v.start <= VISIT_MAX_MS) return { ...v, at: now };
  const since = v?.look ?? v?.since;
  return since ? { since, at: now, start: now } : { at: now, start: now };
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

/**
 * The visit this page was opened in, which it keeps showing: a visit that begins while the tab stays open is only noted,
 * so nothing moves under the person, and the next opening of the page reads from it. A tab in the background reads but
 * writes nothing: nobody is there.
 */
export function useVisit(userId: string): Visit {
  const [visit] = useState(() => arrive(readVisit(userId), Date.now()));
  useEffect(() => {
    const here = () => {
      if (document.visibilityState === "hidden") return;
      const now = Date.now();
      const before = readVisit(userId); // another tab may have moved it
      const next = arrive(before, now);
      if (!before || next.start !== before.start || now - before.at >= WRITE_EVERY_MS) writeVisit(userId, next);
    };
    here();
    for (const e of ACTIVITY) window.addEventListener(e, here, { capture: true, passive: true });
    return () => {
      for (const e of ACTIVITY) window.removeEventListener(e, here, { capture: true });
    };
  }, [userId]);
  return visit;
}
