import { notifyManager } from "@tanstack/react-query";

const queued = new Set<ReturnType<typeof setTimeout>>();

/** React Query's own way to tell the page about new data (a timer of 0 ms), with the timers kept in view (KIN-312). */
export function trackNotifications() {
  notifyManager.setScheduler((notify) => {
    const timer = setTimeout(() => {
      queued.delete(timer);
      notify();
    }, 0);
    queued.add(timer);
  });
}

/**
 * Once the page is unmounted nobody waits for what is still queued, but React (its development build) would reach for the
 * window, which is gone when the test file has ended. Returns how many there were.
 */
export function dropNotifications(): number {
  const left = queued.size;
  for (const timer of queued) clearTimeout(timer);
  queued.clear();
  return left;
}
