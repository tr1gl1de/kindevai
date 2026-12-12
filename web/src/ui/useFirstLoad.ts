import { useState } from "react";

interface Query {
  isLoading: boolean;
  failureCount: number;
}

/** Whether a query's first answer is still on its way. One that failed no longer holds the page: its block says so. */
export const firstLoad = (q: Query) => q.isLoading && q.failureCount === 0;

/**
 * True until every query has its first answer, then false for good (KIN-271): blocks of unknown height that stand one
 * under another show together, so none moves while the page loads, and a query that starts later does not hide them. Name
 * the query the others depend on as well.
 */
export function useFirstLoad(...queries: Query[]): boolean {
  const [done, setDone] = useState(false);
  const loading = !done && queries.some(firstLoad);
  if (!done && !loading) setDone(true);
  return loading;
}
