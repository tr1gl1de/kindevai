import { refused } from "./stale";

/** The server has refused this read (403, 404 and the like): nothing read before may stay. */
export const isRefused = (q: { isError: boolean; error: unknown }) => q.isError && refused(q.error);

/**
 * KIN-600: what was open over a refused read closes, and does not open again by itself when the read answers once more.
 * Call during render; `close` sets this component's own state.
 */
export function closeWhenRefused(q: { isError: boolean; error: unknown }, open: boolean, close: () => void) {
  if (open && isRefused(q)) close();
}
