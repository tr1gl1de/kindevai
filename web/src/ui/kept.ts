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

/**
 * KIN-574: a read under a new key (a search, a filter) that fails has no data, react-query's placeholder included. What
 * was last shown of the same scope stays, to be marked as possibly out of date (useShownData); a refusal forgets it.
 */
export function useKept<R extends Read>(q: R, scope: string): R {
  const [kept, setKept] = useState<{ scope: string; data: R["data"]; since?: number }>();
  const lost = q.isError && q.data === undefined && kept?.scope === scope;
  let next = kept;
  if (q.isError && refused(q.error)) next = undefined;
  else if (q.data !== undefined && !q.isPlaceholderData && (kept?.data !== q.data || kept.scope !== scope || kept.since)) next = { scope, data: q.data };
  // One failure as far as the notice goes, however often it is polled.
  else if (lost && !kept.since) next = { ...kept, since: q.errorUpdatedAt };
  if (next !== kept) setKept(next);
  return lost && next ? { ...q, data: next.data, dataUpdatedAt: next.since ?? q.errorUpdatedAt } : q;
}
