import type { AgentCooldown } from "../../api/types";

/**
 * How long a CLI hold lasts (internal/routing/domain/hold.go NextHold): a rate limit without a reported reset waits
 * 30 min, a logged-out or billing hold backs off by its strike and then waits for the Owner. Pinned against the Go
 * code by holds.contract.test.ts (KIN-408): change them together.
 */
export const HOLD_WINDOWS = { rateLimitMin: 30, humanBackoffMin: [30, 120, 360], maxHoldMin: 10080 } as const;

const MIN = 60_000;

/**
 * The window the time left of a hold is measured against (KIN-408): a back-off hold's strike step; a rate limit's
 * default wait, or the time left when the CLI reported a later reset (the API gives only the end, not the start). A
 * parked hold has no timer: null.
 */
export function holdWindowMs(h: AgentCooldown, leftMs: number): number | null {
  if (h.parked) return null;
  const steps = HOLD_WINDOWS.humanBackoffMin;
  const window = h.cause === "rate_limit" ? HOLD_WINDOWS.rateLimitMin : steps[Math.min(steps.length, Math.max(1, h.strikes)) - 1]!;
  return Math.max(window * MIN, leftMs);
}
