import { useState } from "react";
import { refused } from "./stale";

interface Read {
  isError: boolean;
  isPlaceholderData: boolean;
  data: unknown;
  error: unknown;
  errorUpdatedAt: number;
  dataUpdatedAt: number;
}

interface Last<T> {
  scope: string;
  data: T;
  /** The search or filter that failed and has not answered since. */
  failed?: { key: string; error: unknown; at: number };
}

/**
 * KIN-574: a read under a new key (a search, a filter) that fails has no data, react-query's placeholder included. What
 * was last shown of the same scope stays, to be marked as possibly out of date (useShownData), until that key answers:
 * while it is asked again it stays failed, so the notice stays put, and each new key that fails is a new failure. A
 * refusal forgets it.
 *
 * With `says`, the screen tells itself that the filter is not applied (`notApplied`, KIN-600), and keeps telling it
 * while the next key loads.
 */
export function useLastShown<R extends Read>(q: R, scope: string, key: string, says = false): R & { notApplied?: boolean } {
  const [last, setLast] = useState<Last<R["data"]>>();
  const real = q.data !== undefined && !q.isPlaceholderData;
  let next = last;
  if (q.isError && refused(q.error)) next = undefined;
  else if (real && (last?.data !== q.data || last?.scope !== scope || last.failed)) next = { scope, data: q.data };
  else if (!real && q.isError && last?.scope === scope && last.failed?.key !== key) next = { ...last, failed: { key, error: q.error, at: q.errorUpdatedAt } };
  if (next !== last) setLast(next);
  const failed = next?.scope === scope ? next.failed : undefined;
  const nextLoads = says && !q.isError;
  if (real || !failed || (failed.key !== key && !nextLoads)) return q;
  return { ...q, data: next!.data, error: failed.error, isError: true, isPending: false, isSuccess: false, isPlaceholderData: false, dataUpdatedAt: failed.at, notApplied: says };
}
