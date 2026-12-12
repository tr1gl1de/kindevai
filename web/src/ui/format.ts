import type { TFunction } from "i18next";

/** Date and time in the UI language, e.g. "24 Nov 2026, 15:00" / "24 нояб. 2026 г., 15:00". */
/** A date in words, without the time. */
export function formatDay(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { dateStyle: "long" }).format(new Date(iso));
}

export function formatDateTime(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
}

/** The clock time alone, e.g. "4:17 PM" / "16:17": under a day header that already names the date (KIN-186). */
export function formatTime(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { timeStyle: "short" }).format(new Date(iso));
}

/**
 * Bytes in decimal units of the UI language, e.g. "4 GB" / "4 ГБ" (small sizes in kB or bytes, never "0 MB"). Plain
 * bytes are a counted word with its plural form (KIN-186): "1 byte", "107 bytes" / "1 байт", "2 байта", "5 байт" —
 * the CLDR plural rules i18next uses too.
 */
export function formatBytes(bytes: number, lng: string): string {
  const units = [
    ["terabyte", 1e12],
    ["gigabyte", 1e9],
    ["megabyte", 1e6],
    ["kilobyte", 1e3],
  ] as const;
  let i = units.findIndex(([, s]) => bytes >= s);
  // A value that rounds up to 1,000 moves up a unit: 999,950 bytes is "1 MB", not "1,000 kB".
  if (i > 0 && Math.round((bytes / units[i]![1]) * 10) / 10 >= 1000) i -= 1;
  const found = i < 0 ? undefined : units[i];
  if (!found) {
    return new Intl.NumberFormat(lng, { style: "unit", unit: "byte", unitDisplay: "long", maximumFractionDigits: 0 }).format(bytes);
  }
  const [name, size] = found;
  return new Intl.NumberFormat(lng, { style: "unit", unit: name, maximumFractionDigits: 1 }).format(bytes / size);
}

type TimeUnit = "year" | "month" | "week" | "day" | "hour" | "minute" | "second";

/** "3 min", "6 days" / "3 мин", "6 дн.": the one short unit style of every duration and relative time (KIN-186). */
function unit(n: number, u: TimeUnit, lng: string): string {
  return new Intl.NumberFormat(lng, { style: "unit", unit: u, unitDisplay: "short" }).format(n);
}

/**
 * Duration in the UI language, e.g. "1 hr 5 min" / "1 ч 5 мин"; under a minute in seconds ("42 sec"), from a day on
 * in days and hours ("1 day 6 hr").
 */
export function formatDuration(ms: number, lng: string): string {
  const total = Math.max(0, Math.round(ms / 1000));
  const d = Math.floor(total / 86_400);
  const h = Math.floor((total % 86_400) / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pair = (a: number, ua: TimeUnit, b: number, ub: TimeUnit) =>
    b > 0 ? `${unit(a, ua, lng)} ${unit(b, ub, lng)}` : unit(a, ua, lng);
  if (d > 0) return pair(d, "day", h, "hour");
  if (h > 0) return pair(h, "hour", m, "minute");
  if (m > 0) return pair(m, "minute", s, "second");
  return unit(s, "second", lng);
}

// A month counts 30 days, so a year counts 12 of them (KIN-195): 360 days read "1 yr ago", never "12 mo ago".
const RELATIVE_UNITS: [TimeUnit, number][] = [
  ["year", 12 * 30 * 86_400],
  ["month", 30 * 86_400],
  ["week", 7 * 86_400],
  ["day", 86_400],
  ["hour", 3600],
  ["minute", 60],
];

/** How long ago (or ahead) a number of seconds is, in the largest whole unit: "3 min ago", "in 2 days", "just now". */
export function formatSecondsAgo(sec: number, t: TFunction, lng: string): string {
  for (const [u, size] of RELATIVE_UNITS) {
    if (Math.abs(sec) >= size) {
      const duration = unit(Math.trunc(Math.abs(sec) / size), u, lng);
      return sec >= 0 ? t("ui.timeAgo", { duration }) : t("ui.timeIn", { duration });
    }
  }
  return t("ui.timeNow");
}

/**
 * How long ago (or ahead) a moment is, in the largest whole unit of the UI language and the units of formatDuration:
 * "3 min ago", "in 2 days" / "3 мин назад"; under a minute "just now". The absolute time belongs in a tooltip
 * (RelativeTime).
 */
export function formatRelative(iso: string, t: TFunction, lng: string, now: Date = new Date()): string {
  return formatSecondsAgo((now.getTime() - new Date(iso).getTime()) / 1000, t, lng);
}

const RECENT_SEC = 7 * 86_400;

/**
 * KIN-165: a moment as lists and details show it — relative within a week ("3 hr ago", "in 2 days"), the absolute
 * date and time beyond (RelativeTime puts the absolute time in the tooltip either way).
 */
export function formatWhen(iso: string, t: TFunction, lng: string, now: Date = new Date()): string {
  const sec = Math.abs(new Date(iso).getTime() - now.getTime()) / 1000;
  return sec < RECENT_SEC ? formatRelative(iso, t, lng, now) : formatDateTime(iso, lng);
}
