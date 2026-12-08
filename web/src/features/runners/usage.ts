import type { TFunction } from "i18next";
import type { CLIUsageSnapshot, CLIUsageWindow } from "../../api/types";
import { meterTone, type MeterTone } from "../../ui/Meter";
import { formatDuration } from "../../ui/format";

// KIN-143: how CLI usage limits (KIN-142 snapshots) read in the UI — window names, tones, reset and age texts.
// Pure functions of the snapshot, the clock and the language, so the cards stay thin and the rules testable.

/** Product names of the CLIs (not translated). */
const CLI_NAMES: Record<string, string> = { claude: "Claude Code", codex: "Codex" };
export const cliName = (cli: string) => CLI_NAMES[cli] ?? cli;

/** A window's name: 5-hour, Weekly, Weekly · Opus (seven_day_<model>), short-/long-term limit (a Codex window of another length), else its kind. */
export function windowLabel(t: TFunction, kind: string): string {
  switch (kind) {
    case "five_hour":
    case "seven_day":
    case "primary":
    case "secondary":
      return t(`cliUsage.window_${kind}`);
  }
  const model = /^seven_day_([a-z0-9_]+)$/.exec(kind)?.[1];
  if (model) {
    const name = model.replace(/_/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
    return t("cliUsage.window_seven_day_model", { model: name });
  }
  return kind;
}

/** The meter tone of a window: used up (full) is danger whatever the percent; unknown (reset) or stale is muted. */
export function windowTone(w: CLIUsageWindow, stale = false): MeterTone {
  if (stale) return "muted";
  if (w.state === "full") return "danger";
  return meterTone(w.usedPercent);
}

/** A snapshot's state for its badge: full (rejected or a window used up), danger (≥95%), warning (≥80%) or ok. */
export type UsageLevel = "ok" | "warning" | "danger" | "full";

export function snapshotLevel(s: CLIUsageSnapshot): UsageLevel {
  if (s.status === "rejected" || s.windows.some((w) => w.state === "full")) return "full";
  const tones = s.windows.map((w) => windowTone(w));
  if (tones.includes("danger")) return "danger";
  if (tones.includes("warning") || s.status === "allowed_warning") return "warning";
  return "ok";
}

/** The highest known used percent of a snapshot's windows (null when none is known). */
export function highestWindow(s: CLIUsageSnapshot): CLIUsageWindow | null {
  return s.windows.reduce<CLIUsageWindow | null>(
    (best, w) => (w.usedPercent !== null && (best === null || w.usedPercent > (best.usedPercent ?? -1)) ? w : best),
    null,
  );
}

/** "68%" / "68 %" in the UI language; unknown when null. */
export function formatPercent(t: TFunction, p: number | null, lng: string): string {
  if (p === null) return t("cliUsage.unknown");
  return new Intl.NumberFormat(lng, { style: "percent", maximumFractionDigits: 0 }).format(p / 100);
}

/** A wait in whole minutes ("2 hr 14 min"; never "0 min"); from a day on in days and hours ("1 day 6 hr"). */
export function formatWait(ms: number, lng: string): string {
  const minutes = Math.max(1, Math.ceil(ms / 60_000));
  if (minutes < 24 * 60) return formatDuration(minutes * 60_000, lng);
  const days = Math.floor(minutes / (24 * 60));
  const hours = Math.floor((minutes % (24 * 60)) / 60);
  const unit = (n: number, u: "day" | "hour") => new Intl.NumberFormat(lng, { style: "unit", unit: u, unitDisplay: "long" }).format(n);
  return hours > 0 ? `${unit(days, "day")} ${unit(hours, "hour")}` : unit(days, "day");
}

/** The clock time of an instant: "2:30 PM" / "14:30" today, with the day otherwise ("Mon, 8 Dec, 14:30"), in the user's zone. */
export function formatClock(at: Date, now: Date, lng: string, timeZone?: string): string {
  const day = (d: Date) => new Intl.DateTimeFormat("en-CA", { timeZone, dateStyle: "short" }).format(d);
  const opts: Intl.DateTimeFormatOptions = day(at) === day(now)
    ? { timeZone, hour: "numeric", minute: "2-digit" }
    : { timeZone, weekday: "short", day: "numeric", month: "short", hour: "numeric", minute: "2-digit" };
  return new Intl.DateTimeFormat(lng, opts).format(at);
}

/** "resets in 2 hr 14 min (14:30)"; a reset already due waits for the next snapshot; unknown when not reported. */
export function formatReset(t: TFunction, w: CLIUsageWindow, now: Date, lng: string, timeZone?: string): string {
  if (!w.resetsAt) return t("cliUsage.noReset");
  const at = new Date(w.resetsAt);
  const ms = at.getTime() - now.getTime();
  if (ms <= 0 || w.state === "reset") return t("cliUsage.resetDue");
  return t("cliUsage.resetsIn", { in: formatWait(ms, lng), at: formatClock(at, now, lng, timeZone) });
}

/** "3 hr ago" / "3 ч назад" (largest whole unit), "just now" under a minute. */
export function formatAgo(t: TFunction, seconds: number, lng: string): string {
  if (seconds < 60) return t("cliUsage.justNow");
  const rtf = new Intl.RelativeTimeFormat(lng, { numeric: "always", style: "short" });
  if (seconds < 3600) return rtf.format(-Math.floor(seconds / 60), "minute");
  if (seconds < 2 * 86_400) return rtf.format(-Math.floor(seconds / 3600), "hour");
  return rtf.format(-Math.floor(seconds / 86_400), "day");
}
