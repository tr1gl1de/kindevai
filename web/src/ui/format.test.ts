import { describe, expect, it } from "vitest";
import { formatBytes, formatDuration, formatRelative, formatWhen } from "./format";

describe("formatBytes", () => {
  it("picks a unit that never rounds a small size down to zero", () => {
    expect(formatBytes(4 * 1e9, "en")).toBe("4 GB");
    expect(formatBytes(8192, "en")).toBe("8.2 kB");
    expect(formatBytes(512, "en")).toBe("512 bytes");
    expect(formatBytes(0, "en")).toBe("0 bytes");
    expect(formatBytes(1, "en")).toBe("1 byte"); // KIN-184: pluralised
    expect(formatBytes(1, "ru")).toBe("1 байт");
    expect(formatBytes(2, "ru")).toBe("2 байта");
    expect(formatBytes(169, "ru")).toBe("169 байт");
  });
});

describe("formatDuration", () => {
  it("shows hours and minutes, or minutes and seconds, in the UI language", () => {
    expect(formatDuration(3_900_000, "en")).toBe("1 hr 5 min");
    expect(formatDuration(65_000, "en")).toBe("1 min 5 sec");
    expect(formatDuration(1_500, "en")).toBe("2 sec");
    expect(formatDuration(0, "en")).toBe("0 sec");
    expect(formatDuration(3_600_000, "ru")).toBe("1 ч");
  });
});

describe("formatRelative", () => {
  const now = new Date("2026-12-07T12:00:00Z");
  it("says how long ago in the UI language, in the largest whole unit", () => {
    expect(formatRelative("2026-12-07T11:59:40Z", "en", now)).toBe("now");
    expect(formatRelative("2026-12-07T11:57:00Z", "en", now)).toBe("3 min. ago");
    expect(formatRelative("2026-12-07T09:00:00Z", "en", now)).toBe("3 hr. ago");
    expect(formatRelative("2026-12-06T12:00:00Z", "en", now)).toBe("yesterday");
    expect(formatRelative("2026-11-20T12:00:00Z", "en", now)).toBe("2 wk. ago");
    expect(formatRelative("2026-12-07T11:57:00Z", "ru", now)).toBe("3 мин. назад");
    expect(formatRelative("2026-12-07T12:05:00Z", "en", now)).toBe("in 5 min.");
  });
});

// KIN-165: lists and details show recent moments relatively and older ones as a date.
describe("formatWhen", () => {
  const now = new Date("2026-12-07T12:00:00Z");
  it("is relative within a week and absolute beyond it", () => {
    expect(formatWhen("2026-12-07T09:00:00Z", "en", now)).toBe("3 hr. ago");
    expect(formatWhen("2026-11-30T12:00:01Z", "ru", now)).toBe("6 дн. назад");
    expect(formatWhen("2026-11-20T12:00:00Z", "en", now)).toBe(formatDateTimeIn("2026-11-20T12:00:00Z", "en"));
    expect(formatWhen("2026-12-20T12:00:00Z", "en", now)).toBe(formatDateTimeIn("2026-12-20T12:00:00Z", "en"));
  });
});

function formatDateTimeIn(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
}
