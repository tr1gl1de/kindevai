import { useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import { formatDateTime, formatTime, formatWhen } from "./format";

/** Relative times move on once a minute; one shared timer for every <RelativeTime> on the page. */
const TICK_MS = 60_000;
const listeners = new Set<() => void>();
let minute = Math.floor(Date.now() / TICK_MS);
let timer: ReturnType<typeof setInterval> | undefined;

function subscribe(fn: () => void) {
  listeners.add(fn);
  timer ??= setInterval(() => {
    minute = Math.floor(Date.now() / TICK_MS);
    listeners.forEach((l) => l());
  }, TICK_MS);
  return () => {
    listeners.delete(fn);
    if (listeners.size === 0 && timer !== undefined) {
      clearInterval(timer);
      timer = undefined;
    }
  };
}

/**
 * A moment as "3 min ago" in the UI language (KIN-159), in a <time> whose title and datetime carry the absolute
 * time; it refreshes once a minute. Beyond a week it shows the absolute date and time (KIN-165). `timeOnly` shows the
 * clock time alone, for items under a header that already names the day (KIN-186).
 */
export function RelativeTime({ iso, className, timeOnly }: { iso: string; className?: string; timeOnly?: boolean }) {
  const { t, i18n } = useTranslation();
  useSyncExternalStore(subscribe, () => minute);
  const absolute = formatDateTime(iso, i18n.language);
  return (
    <time dateTime={iso} title={absolute} className={className}>
      {timeOnly ? formatTime(iso, i18n.language) : formatWhen(iso, t, i18n.language)}
    </time>
  );
}
