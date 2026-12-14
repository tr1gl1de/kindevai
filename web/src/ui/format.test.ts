import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import { createI18n } from "../i18n";
import { formatBytes, formatDuration, formatRelative, formatTime, formatWhen } from "./format";

const tFor = async (lng: "en" | "ru") => (await createI18n({ lng })).t as TFunction;

describe("formatBytes", () => {
  it("picks a unit that never rounds a small size down to zero", () => {
    expect(formatBytes(4 * 1e9, "en")).toBe("4 GB");
    expect(formatBytes(8192, "en")).toBe("8.2 kB");
    expect(formatBytes(1.1e9, "ru")).toBe("1,1 ГБ");
  });

  it("moves up a unit when rounding reaches 1,000", () => {
    expect(formatBytes(999_950, "en")).toBe("1 MB");
    expect(formatBytes(999_940, "en")).toBe("999.9 kB");
  });

  // KIN-186: plain bytes are counted words with their plural forms, never "107 byte".
  it("spells bytes with EN and RU plurals", () => {
    expect(formatBytes(1, "en")).toBe("1 byte");
    expect(formatBytes(2, "en")).toBe("2 bytes");
    expect(formatBytes(0, "en")).toBe("0 bytes");
    expect(formatBytes(107, "en")).toBe("107 bytes");
    expect(formatBytes(1, "ru")).toBe("1 байт");
    expect(formatBytes(2, "ru")).toBe("2 байта");
    expect(formatBytes(5, "ru")).toBe("5 байт");
    expect(formatBytes(21, "ru")).toBe("21 байт");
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

  it("shows days and hours from a day on, in the same short units", () => {
    expect(formatDuration(30 * 3_600_000, "en")).toBe("1 day 6 hr");
    expect(formatDuration(5 * 86_400_000, "en")).toBe("5 days");
    expect(formatDuration(30 * 3_600_000, "ru")).toBe("1 дн. 6 ч");
  });
});

// KIN-186: one duration style app-wide: "3 min" in a duration and "3 min ago" in a relative time.
describe("formatRelative", () => {
  const now = new Date("2026-12-07T12:00:00Z");
  it("says how long ago in the UI language, in the largest whole unit and the duration's units", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(formatRelative("2026-12-07T11:59:40Z", en, "en", now)).toBe("just now");
    expect(formatRelative("2026-12-07T11:57:00Z", en, "en", now)).toBe("3 min ago");
    expect(formatRelative("2026-12-07T09:00:00Z", en, "en", now)).toBe("3 hr ago");
    expect(formatRelative("2026-12-06T12:00:00Z", en, "en", now)).toBe("1 day ago");
    expect(formatRelative("2026-11-20T12:00:00Z", en, "en", now)).toBe("2 wks ago");
    expect(formatRelative("2026-12-07T11:57:00Z", ru, "ru", now)).toBe("3 мин назад");
    expect(formatRelative("2026-12-07T11:59:40Z", ru, "ru", now)).toBe("только что");
    expect(formatRelative("2026-12-07T12:05:00Z", en, "en", now)).toBe("in 5 min");
    expect(formatRelative("2026-12-07T12:05:00Z", ru, "ru", now)).toBe("через 5 мин");
  });

  // KIN-195: a month counts 30 days, so 12 of them are a year: never "12 mo ago".
  it("says years from 12 months on, with the plural of the UI language", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    const daysAgo = (d: number) => new Date(now.getTime() - d * 86_400_000).toISOString();
    const year = (n: number, lng: string) => new Intl.NumberFormat(lng, { style: "unit", unit: "year", unitDisplay: "short" }).format(n);
    const month = (n: number, lng: string) => new Intl.NumberFormat(lng, { style: "unit", unit: "month", unitDisplay: "short" }).format(n);
    expect(formatRelative(daysAgo(359), en, "en", now)).toBe(`${month(11, "en")} ago`);
    expect(formatRelative(daysAgo(360), en, "en", now)).toBe("1 yr ago");
    expect(formatRelative(daysAgo(400), en, "en", now)).toBe("1 yr ago");
    expect(formatRelative(daysAgo(730), en, "en", now)).toBe(`${year(2, "en")} ago`);
    expect(formatRelative(daysAgo(360), ru, "ru", now)).toBe("1 г. назад");
    expect(formatRelative(daysAgo(730), ru, "ru", now)).toBe("2 г. назад");
    expect(formatRelative(daysAgo(1825), ru, "ru", now)).toBe("5 л. назад");
    expect(formatRelative(new Date(now.getTime() + 360 * 86_400_000).toISOString(), en, "en", now)).toBe("in 1 yr");
  });

  it("uses the same unit text as a duration", async () => {
    const en = await tFor("en");
    expect(formatRelative("2026-12-07T11:58:00Z", en, "en", now)).toBe(`${formatDuration(120_000, "en")} ago`);
  });
});

// KIN-165: lists and details show recent moments relatively and older ones as a date.
describe("formatWhen", () => {
  const now = new Date("2026-12-07T12:00:00Z");
  it("is relative within a week and absolute beyond it", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(formatWhen("2026-12-07T09:00:00Z", en, "en", now)).toBe("3 hr ago");
    expect(formatWhen("2026-11-30T12:00:01Z", ru, "ru", now)).toBe("6 дн. назад");
    expect(formatWhen("2026-11-20T12:00:00Z", en, "en", now)).toBe(formatDateTimeIn("2026-11-20T12:00:00Z", "en"));
    expect(formatWhen("2026-12-20T12:00:00Z", en, "en", now)).toBe(formatDateTimeIn("2026-12-20T12:00:00Z", "en"));
  });
});

// KIN-186: a timeline item under its day header shows the time only.
describe("formatTime", () => {
  it("is the clock time in the UI language", () => {
    const iso = "2026-11-30T16:17:00Z";
    expect(formatTime(iso, "en")).toBe(new Intl.DateTimeFormat("en", { timeStyle: "short" }).format(new Date(iso)));
    expect(formatTime(iso, "en")).not.toMatch(/2026/);
  });
});

function formatDateTimeIn(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
}
