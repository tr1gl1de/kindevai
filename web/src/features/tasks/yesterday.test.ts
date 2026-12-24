import { afterEach, describe, expect, it, vi } from "vitest";
import { dayKey, yesterdayKey } from "./taskActivity";

// KIN-635: "Yesterday" is the calendar day before, not 24 hours ago: a day of a clock change is 23 or 25 hours long.
describe("yesterdayKey", () => {
  afterEach(() => vi.unstubAllEnvs());

  it.each([
    ["just after midnight, after a 23-hour day", "2026-03-30T00:30:00+02:00", "2026-03-29T12:00:00+02:00"],
    ["late on a 25-hour day", "2026-10-25T23:30:00+01:00", "2026-10-24T12:00:00+02:00"],
  ])("%s", (_, now, yesterday) => {
    vi.stubEnv("TZ", "Europe/Berlin");
    expect(yesterdayKey(new Date(now))).toBe(dayKey(yesterday));
  });
});
