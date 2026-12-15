import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import type { AgentCooldown } from "../../api/types";
import { HOLD_WINDOWS, holdWindowMs } from "./holds";

// KIN-408 criterion 2: the time left of a cool-down is measured against the window NextHold gave it, pinned by a Go
// golden file (internal/routing/domain/testdata/hold_windows.golden.json, TestHoldWindowsContract).
const golden = JSON.parse(
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), "../../../../internal/routing/domain/testdata/hold_windows.golden.json"), "utf8"),
) as unknown;

const hold = (h: Partial<AgentCooldown>): AgentCooldown => ({
  runnerId: "r1", agent: "claude", until: "2026-12-15T12:30:00Z", reason: "", cause: "rate_limit", strikes: 1, parked: false, ...h,
});
const MIN = 60_000;

describe("cool-down windows (KIN-408)", () => {
  it("criterion 1: the windows equal the Go hold rules", () => {
    expect(HOLD_WINDOWS).toEqual(golden);
  });

  it("criterion 2: a back-off hold's window is its strike's step; a rate limit's is 30 min or the time left if longer", () => {
    expect(holdWindowMs(hold({ cause: "auth", strikes: 2 }), 10 * MIN)).toBe(120 * MIN);
    expect(holdWindowMs(hold({ cause: "billing", strikes: 9 }), 10 * MIN)).toBe(360 * MIN);
    expect(holdWindowMs(hold({ cause: "rate_limit" }), 10 * MIN)).toBe(30 * MIN);
    expect(holdWindowMs(hold({ cause: "rate_limit" }), 90 * MIN)).toBe(90 * MIN);
    expect(holdWindowMs(hold({ parked: true }), 10 * MIN)).toBeNull();
  });
});
