import { useCallback, useRef } from "react";

/**
 * Saves one at a time (KIN-408): a setting saved on every slider move must never have two requests in flight, where a
 * late answer to the first would undo the second. `enqueue(job)` runs the job at once when nothing is saving;
 * otherwise it waits, and only the newest waiting job runs when the current one settles. A job reads what to send when
 * it runs (the latest values), so a job that was replaced loses nothing. A job handles its own errors.
 */
export function useSaveQueue(): (job: () => Promise<void>) => void {
  const running = useRef(false);
  const next = useRef<(() => Promise<void>) | null>(null);
  return useCallback((job: () => Promise<void>) => {
    next.current = job;
    if (running.current) return;
    running.current = true;
    void (async () => {
      try {
        while (next.current) {
          const run = next.current;
          next.current = null;
          await run().catch(() => undefined); // a job reports its own failure
        }
      } finally {
        running.current = false;
      }
    })();
  }, []);
}
