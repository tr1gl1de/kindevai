import type { Schedule, ScheduleWindow, Weekday } from "../../api/types";
import { dateFormat } from "../../ui/intl";

// KIN-220: the rules of the schedule editor, mirroring protocol.Schedule.Validate (KIN-216).

export const WEEKDAYS: readonly Weekday[] = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
export const MAX_WINDOWS = 7;
const CLOCK = /^(?:[01][0-9]|2[0-3]):[0-5][0-9]$/;
const TIMEZONE = /^[A-Za-z][A-Za-z0-9_+-]*(?:\/[A-Za-z0-9_+-]+){0,2}$/;

/** A window whose stop is before its start runs past midnight and belongs to the day it starts. */
export const crossesMidnight = (w: ScheduleWindow) => CLOCK.test(w.start) && CLOCK.test(w.stop) && w.stop < w.start;

/** An IANA zone the browser knows (the server embeds the same tz database). */
export function validTimezone(tz: string): boolean {
  if (!tz || tz.length > 64 || tz === "Local" || !TIMEZONE.test(tz)) return false;
  try {
    return Intl.DateTimeFormat("en", { timeZone: tz }).resolvedOptions().timeZone !== "";
  } catch {
    return false;
  }
}

/** The zones to suggest; empty where the browser cannot list them (the field still takes any valid name). */
export function timezones(): string[] {
  const intl = Intl as unknown as { supportedValuesOf?: (k: string) => string[] };
  try {
    return intl.supportedValuesOf?.("timeZone") ?? [];
  } catch {
    return [];
  }
}

/** The browser's own zone, the default of a new schedule. */
export function browserTimezone(): string {
  const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return validTimezone(tz) ? tz : "UTC";
}

export const newWindow = (): ScheduleWindow => ({ days: ["mon", "tue", "wed", "thu", "fri"], start: "08:00", stop: "20:00" });

const minutes = (hhmm: string) => Number(hhmm.slice(0, 2)) * 60 + Number(hhmm.slice(3));

/** Whether runners may run at this moment: the agent's Schedule.Allows, on the zone's wall clock. */
export function scheduleOpen(s: Schedule, at: Date): boolean {
  const parts = dateFormat("en-US", { timeZone: s.timezone.trim(), hourCycle: "h23", weekday: "short", hour: "2-digit", minute: "2-digit" }).formatToParts(at);
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find((x) => x.type === type)!.value;
  const day = part("weekday").toLowerCase() as Weekday;
  const before = WEEKDAYS[(WEEKDAYS.indexOf(day) + 6) % 7]!;
  const now = minutes(`${part("hour")}:${part("minute")}`);
  return s.windows.some((w) => {
    const [from, to] = [minutes(w.start), minutes(w.stop)];
    if (from < to) return w.days.includes(day) && now >= from && now < to;
    return (w.days.includes(day) && now >= from) || (w.days.includes(before) && now < to);
  });
}

export interface ScheduleIssue {
  level: "error" | "warning";
  code: "timezone" | "tooMany" | "never" | "days" | "time" | "sameTime";
  /** The window's index; null for the whole schedule. */
  window: number | null;
}

export function scheduleIssues(s: Schedule): ScheduleIssue[] {
  const out: ScheduleIssue[] = [];
  if (!validTimezone(s.timezone.trim())) out.push({ level: "error", code: "timezone", window: null });
  if (s.windows.length > MAX_WINDOWS) out.push({ level: "error", code: "tooMany", window: null });
  s.windows.forEach((w, i) => {
    if (w.days.length === 0) out.push({ level: "error", code: "days", window: i });
    else if (!CLOCK.test(w.start) || !CLOCK.test(w.stop)) out.push({ level: "error", code: "time", window: i });
    else if (w.start === w.stop) out.push({ level: "error", code: "sameTime", window: i });
  });
  if (s.windows.length === 0) out.push({ level: "warning", code: "never", window: null });
  return out;
}

/** Days in week order (the API refuses duplicates). */
export const sortDays = (days: Weekday[]): Weekday[] => WEEKDAYS.filter((d) => days.includes(d));
