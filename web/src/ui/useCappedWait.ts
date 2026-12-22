import { useEffect, useState } from "react";

/** The longest a screen holds its parts back for a first read before it draws what it has. */
export const FIRST_READ_WAIT_MS = 1500;

/** True while `waiting`, but not for longer than FIRST_READ_WAIT_MS: one slow or hanging read must not hide the rest. */
export function useCappedWait(waiting: boolean): boolean {
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!waiting) return;
    const timer = window.setTimeout(() => setLate(true), FIRST_READ_WAIT_MS);
    return () => window.clearTimeout(timer);
  }, [waiting]);
  return waiting && !late;
}
