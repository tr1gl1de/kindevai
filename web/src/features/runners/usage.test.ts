import type { TFunction } from "i18next";
import { describe, expect, it } from "vitest";
import type { CLIUsageSnapshot, CLIUsageWindow } from "../../api/types";
import { createI18n } from "../../i18n";
import { formatAgo, formatClock, formatWait, formatPercent, formatReset, highestWindow, snapshotLevel, windowLabel, windowTone } from "./usage";

const tFor = async (lng: "en" | "ru") => (await createI18n({ lng })).t as TFunction;
const NOW = new Date("2026-12-07T12:16:00Z");
const win = (over: Partial<CLIUsageWindow> = {}): CLIUsageWindow => ({
  kind: "five_hour", usedPercent: 50, resetsAt: "2026-12-07T14:30:00Z", windowMinutes: 300, state: "ok", ...over,
});
const snap = (windows: CLIUsageWindow[], over: Partial<CLIUsageSnapshot> = {}): CLIUsageSnapshot => ({
  cli: "claude", account: "", status: "allowed", source: "stream", observedAt: "2026-12-07T12:00:00Z",
  receivedAt: "2026-12-07T12:00:00Z", ageSeconds: 60, stale: false, nearLimit: false, heldUntil: null, windows, ...over,
});

describe("CLI usage formatting (KIN-143)", () => {
  it("names the windows in EN and RU", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(windowLabel(en, "five_hour")).toBe("5-hour");
    expect(windowLabel(en, "seven_day")).toBe("Weekly");
    expect(windowLabel(en, "seven_day_opus")).toBe("Weekly · Opus");
    expect(windowLabel(en, "primary")).toBe("Short-term limit");
    expect(windowLabel(ru, "secondary")).toBe("Долгосрочный лимит");
    expect(windowLabel(en, "something_else")).toBe("something_else");
    expect(windowLabel(ru, "five_hour")).toBe("5 часов");
    expect(windowLabel(ru, "seven_day")).toBe("Неделя");
    expect(windowLabel(ru, "seven_day_sonnet")).toBe("Неделя · Sonnet");
  });

  it("says when a window resets, in the user's language and time zone", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(formatReset(en, win(), NOW, "en", "UTC")).toBe("resets in 2 hr 14 min (2:30 PM)");
    expect(formatReset(ru, win(), NOW, "ru", "UTC")).toBe("сброс через 2 ч 14 мин (14:30)");
    // The same instant in another zone shows that zone's clock.
    expect(formatReset(en, win(), NOW, "en", "Europe/Moscow")).toBe("resets in 2 hr 14 min (5:30 PM)");
    // Another day carries the day; a reset already due or unknown says so.
    expect(formatClock(new Date("2026-12-09T08:00:00Z"), NOW, "en", "UTC")).toMatch(/Wed.*Dec.*9.*8:00/);
    expect(formatReset(en, win({ resetsAt: "2026-12-07T12:00:00Z", usedPercent: null, state: "reset" }), NOW, "en", "UTC"))
      .toBe("reset — waiting for the next update");
    expect(formatReset(en, win({ resetsAt: null }), NOW, "en", "UTC")).toBe("reset time unknown");
  });

  it("counts long waits in days and hours", () => {
    expect(formatWait(30 * 3_600_000, "en")).toBe("1 day 6 hours");
    expect(formatWait(5 * 86_400_000, "en")).toBe("5 days");
    expect(formatWait(30 * 3_600_000, "ru")).toBe("1 день 6 часов");
  });

  it("formats percent and age", async () => {
    const en = await tFor("en");
    const ru = await tFor("ru");
    expect(formatPercent(en, 68.4, "en")).toBe("68%");
    expect(formatPercent(en, null, "en")).toBe("Unknown");
    expect(formatAgo(en, 30, "en")).toBe("just now");
    expect(formatAgo(en, 3 * 3600 + 600, "en")).toBe("3 hr. ago");
    expect(formatAgo(ru, 3 * 3600, "ru")).toBe("3 ч назад");
    expect(formatAgo(en, 5 * 86_400, "en")).toBe("5 days ago");
  });

  it("picks tones and the badge level by thresholds: warning ≥ 80%, danger ≥ 95%, full when used up or rejected", () => {
    expect(windowTone(win({ usedPercent: 79 }))).toBe("ok");
    expect(windowTone(win({ usedPercent: 80 }))).toBe("warning");
    expect(windowTone(win({ usedPercent: 95, state: "high" }))).toBe("danger");
    expect(windowTone(win({ usedPercent: 100, state: "full" }))).toBe("danger");
    expect(windowTone(win({ usedPercent: null, state: "reset" }))).toBe("muted");
    expect(windowTone(win({ usedPercent: 99 }), true)).toBe("muted"); // stale data is greyed

    expect(snapshotLevel(snap([win({ usedPercent: 20 }), win({ kind: "seven_day", usedPercent: 40 })]))).toBe("ok");
    expect(snapshotLevel(snap([win({ usedPercent: 85 })]))).toBe("warning");
    expect(snapshotLevel(snap([win({ usedPercent: 96, state: "high" })]))).toBe("danger");
    expect(snapshotLevel(snap([win({ usedPercent: 100, state: "full" })]))).toBe("full");
    expect(snapshotLevel(snap([win({ usedPercent: 10 })], { status: "rejected" }))).toBe("full");
  });

  it("finds the highest known window", () => {
    const s = snap([win({ usedPercent: null, state: "reset" }), win({ kind: "seven_day", usedPercent: 41 }), win({ kind: "x", usedPercent: 12 })]);
    expect(highestWindow(s)?.kind).toBe("seven_day");
    expect(highestWindow(snap([win({ usedPercent: null, state: "reset" })]))).toBeNull();
  });
});
