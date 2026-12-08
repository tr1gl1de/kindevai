/** Date and time in the UI language, e.g. "24 Nov 2026, 15:00" / "24 нояб. 2026 г., 15:00". */
export function formatDateTime(iso: string, lng: string): string {
  return new Intl.DateTimeFormat(lng, { dateStyle: "medium", timeStyle: "short" }).format(new Date(iso));
}

/** Bytes in decimal units of the UI language, e.g. "4 GB" / "4 ГБ" (small sizes in kB or bytes, never "0 MB"; bytes pluralised: "1 byte", "169 bytes"). */
export function formatBytes(bytes: number, lng: string): string {
  const units = [
    ["terabyte", 1e12],
    ["gigabyte", 1e9],
    ["megabyte", 1e6],
    ["kilobyte", 1e3],
    ["byte", 1],
  ] as const;
  const [unit, size] = units.find(([, s]) => bytes >= s) ?? units[4];
  // Bytes in full words, so they are pluralised by the language's rules ("1 byte" / "169 bytes", "2 байта"; KIN-184).
  const unitDisplay = unit === "byte" ? "long" : "short";
  return new Intl.NumberFormat(lng, { style: "unit", unit, unitDisplay, maximumFractionDigits: 1 }).format(bytes / size);
}

/** Duration in the UI language, e.g. "1 hr 5 min" / "1 ч 5 мин"; under a minute in seconds ("42 sec"). */
export function formatDuration(ms: number, lng: string): string {
  const total = Math.max(0, Math.round(ms / 1000));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const unit = (n: number, u: "hour" | "minute" | "second") =>
    new Intl.NumberFormat(lng, { style: "unit", unit: u, unitDisplay: "short" }).format(n);
  if (h > 0) return m > 0 ? `${unit(h, "hour")} ${unit(m, "minute")}` : unit(h, "hour");
  if (m > 0) return s > 0 ? `${unit(m, "minute")} ${unit(s, "second")}` : unit(m, "minute");
  return unit(s, "second");
}

const RELATIVE_UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
  ["year", 365 * 86_400],
  ["month", 30 * 86_400],
  ["week", 7 * 86_400],
  ["day", 86_400],
  ["hour", 3600],
  ["minute", 60],
];

/**
 * How long ago (or ahead) a moment is, in the largest whole unit of the UI language: "3 min. ago", "yesterday",
 * "2 wk. ago" / "3 мин. назад"; under a minute "now". The absolute time belongs in a tooltip (RelativeTime).
 */
export function formatRelative(iso: string, lng: string, now: Date = new Date()): string {
  const sec = (new Date(iso).getTime() - now.getTime()) / 1000;
  const rtf = new Intl.RelativeTimeFormat(lng, { numeric: "auto", style: "short" });
  for (const [unit, size] of RELATIVE_UNITS) {
    if (Math.abs(sec) >= size) return rtf.format(Math.trunc(sec / size), unit);
  }
  return rtf.format(0, "second");
}

const RECENT_SEC = 7 * 86_400;

/**
 * KIN-165: a moment as lists and details show it — relative within a week ("3 hr. ago", "in 2 days"), the absolute
 * date and time beyond (RelativeTime puts the absolute time in the tooltip either way).
 */
export function formatWhen(iso: string, lng: string, now: Date = new Date()): string {
  const sec = Math.abs(new Date(iso).getTime() - now.getTime()) / 1000;
  return sec < RECENT_SEC ? formatRelative(iso, lng, now) : formatDateTime(iso, lng);
}
