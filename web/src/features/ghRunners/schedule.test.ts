import { describe, expect, it } from "vitest";
import { crossesMidnight, newWindow, scheduleIssues, scheduleOpen, validTimezone } from "./schedule";

describe("schedule rules (KIN-216 contract)", () => {
  it("a window whose stop is before its start crosses midnight", () => {
    expect(crossesMidnight({ days: ["fri"], start: "22:00", stop: "06:00" })).toBe(true);
    expect(crossesMidnight({ days: ["mon"], start: "08:00", stop: "20:00" })).toBe(false);
  });

  it("accepts IANA timezones only (no Local, no offsets)", () => {
    expect(validTimezone("Europe/Moscow")).toBe(true);
    expect(validTimezone("UTC")).toBe(true);
    expect(validTimezone("Mars/Base")).toBe(false);
    expect(validTimezone("Local")).toBe(false);
    expect(validTimezone("")).toBe(false);
  });

  it("finds the mistakes the server refuses and warns about a schedule that never runs", () => {
    const ok = { timezone: "Europe/Berlin", windows: [newWindow()] };
    expect(scheduleIssues(ok)).toEqual([]);
    expect(scheduleIssues({ timezone: "Nowhere/City", windows: [newWindow()] })).toEqual([{ level: "error", code: "timezone", window: null }]);
    expect(scheduleIssues({ timezone: "UTC", windows: [] })).toEqual([{ level: "warning", code: "never", window: null }]);
    expect(scheduleIssues({ timezone: "UTC", windows: [{ days: [], start: "08:00", stop: "18:00" }] })).toEqual([
      { level: "error", code: "days", window: 0 },
    ]);
    expect(scheduleIssues({ timezone: "UTC", windows: [newWindow(), { days: ["mon"], start: "09:00", stop: "09:00" }] })).toEqual([
      { level: "error", code: "sameTime", window: 1 },
    ]);
    expect(scheduleIssues({ timezone: "UTC", windows: [{ days: ["mon"], start: "25:00", stop: "09:00" }] })).toEqual([
      { level: "error", code: "time", window: 0 },
    ]);
    expect(scheduleIssues({ timezone: "UTC", windows: Array.from({ length: 8 }, newWindow) })).toContainEqual({
      level: "error",
      code: "tooMany",
      window: null,
    });
  });

  it("starts a new window on working days, 08:00–20:00", () => {
    expect(newWindow()).toEqual({ days: ["mon", "tue", "wed", "thu", "fri"], start: "08:00", stop: "20:00" });
  });
});

describe("scheduleOpen (mirrors the agent's Schedule.Allows)", () => {
  const at = (iso: string) => new Date(iso); // 2026-12-01 is a Tuesday
  const s = (windows: Parameters<typeof scheduleOpen>[0]["windows"], timezone = "UTC") => ({ timezone, windows });

  it("is open inside a window of the zone's wall clock", () => {
    const work = s([{ days: ["tue"], start: "08:00", stop: "20:00" }], "Europe/Moscow");
    expect(scheduleOpen(work, at("2026-12-01T05:00:00Z"))).toBe(true);
    expect(scheduleOpen(work, at("2026-12-01T04:59:00Z"))).toBe(false);
    expect(scheduleOpen(work, at("2026-12-01T17:00:00Z"))).toBe(false);
  });

  it("carries a window past midnight into the next morning", () => {
    const night = s([{ days: ["mon"], start: "22:00", stop: "02:00" }]);
    expect(scheduleOpen(night, at("2026-12-01T01:00:00Z"))).toBe(true);
    expect(scheduleOpen(night, at("2026-12-01T23:00:00Z"))).toBe(false);
    expect(scheduleOpen(s([]), at("2026-12-01T12:00:00Z"))).toBe(false);
  });
});
